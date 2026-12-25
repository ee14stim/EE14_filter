package ee14filter

import (
	"bufio"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Default DSP and normalization parameters.
//
// Pipeline assumes interleaved stereo float32le PCM decoded/encoded via ffmpeg:
//   - Decode: -ac 2 -ar <sr> -f f32le pipe:1  (nominal range [-1.0, 1.0])
//   - Encode: -f f32le -ar <sr> -ac 2 -i pipe:0 -c:a libmp3lame -b:a 192k
const (
	SampleRateDefault = 44100
	HighpassDefault   = 500.0
	LowpassDefault    = 20000.0

	WindowMSDefault   = 30.0  // Short analysis window (20-50 ms)
	SilenceDBDefault  = -40.0 // Dead-air gate threshold in dBFS
	PercentileDefault = 95.0  // Active-window high-band percentile (p95)
	TargetHighDefault = 0.35  // Fixed linear linked-RMS target (~-9.12 dBFS)
	MaxGainDBDefault  = 18.0  // Maximum positive makeup gain cap (dB)
	MinGainDBDefault  = -36.0 // Safety floor for extreme attenuation (dB)
	CompRatioDefault  = 5.0   // Top-slice compression ratio (4:1-6:1)
	AttackMSDefault   = 10.0  // Envelope smoother attack time (ms)
	ReleaseMSDefault  = 150.0 // Envelope smoother release time (ms)
	FadeMSDefault     = 5.0   // Start/end boundary fade duration (ms)
	CeilingDefault    = 0.82  // Final linked hard peak ceiling (~-1.72 dBFS)
)

type Options struct {
	Input       string
	Output      string
	SampleRate  int
	Highpass    float64
	Lowpass     float64
	Pulse       float64
	HasPulse    bool
	Depth       float64
	WindowMS    float64
	SilenceDB   float64
	Percentile  float64
	TargetHigh  float64
	MaxGainDB   float64
	CompRatio   float64
	AttackMS    float64
	ReleaseMS   float64
	FadeMS      float64
	Ceiling     float64
	MeasureOnly bool
	NoProgress  bool
}

type biquad struct {
	b0, b1, b2 float64
	a1, a2     float64
	z1, z2     float64
}

type filterPair struct {
	Highpass [2]biquad
	Lowpass  [2]biquad
}

type windowAccumulator struct {
	windowFrames int
	sumSq        float64
	count        int
	rms          []float64
	lastFrames   int
}

func newWindowAccumulator(windowFrames int) *windowAccumulator {
	if windowFrames < 1 {
		windowFrames = 1
	}
	return &windowAccumulator{windowFrames: windowFrames}
}

func (a *windowAccumulator) addFrame(l, r float64) {
	a.sumSq += l*l + r*r
	a.count++
	if a.count == a.windowFrames {
		a.rms = append(a.rms, math.Sqrt(a.sumSq/float64(2*a.count)))
		a.lastFrames = a.count
		a.sumSq = 0
		a.count = 0
	}
}

func (a *windowAccumulator) finalize() ([]float64, int) {
	if a.count > 0 {
		a.rms = append(a.rms, math.Sqrt(a.sumSq/float64(2*a.count)))
		a.lastFrames = a.count
		a.sumSq = 0
		a.count = 0
	}
	return a.rms, a.lastFrames
}

type measurements struct {
	windowRMS   []float64
	lastFrames  int
	filteredMax float64
	inputMax    float64
	frames      uint64
}

// GainPlan holds the linked stereo makeup gain and per-window smoothed
// top-slice compression envelope for a single file.
type GainPlan struct {
	WindowFrames      int
	TotalWindows      int
	ActiveWindows     int
	InputPercentile   float64
	BaseGain          float64
	AppliedGainDB     float64
	RawGainDB         float64
	GainClamped       bool
	Silent            bool
	CompressedWindows int
	RawCompGains      []float64
	SmoothedCompGains []float64
}

// ApplyStats summarizes output levels measured after processing and limiting.
type ApplyStats struct {
	PreCeilingPeak float64
	FinalPeak      float64
	LimitedFrames  uint64
	OutputP        float64
}

func dbToLinear(db float64) float64 {
	return math.Pow(10, db/20.0)
}

func linearToDB(x float64) float64 {
	if x <= 1e-12 {
		return -240.0
	}
	return 20.0 * math.Log10(x)
}

func formatDB(x float64) string {
	if x <= 1e-12 {
		return "-inf dBFS"
	}
	return fmt.Sprintf("%.2f dBFS", 20.0*math.Log10(x))
}

func percentileLabel(p float64) string {
	if p == math.Trunc(p) {
		return fmt.Sprintf("p%.0f", p)
	}
	return fmt.Sprintf("p%.1f", p)
}

// WindowFrames converts a window duration in milliseconds to sample frames.
func WindowFrames(sampleRate int, windowMS float64) int {
	n := int(math.Round(float64(sampleRate) * windowMS / 1000.0))
	if n < 1 {
		return 1
	}
	return n
}

func ButterworthSection(cutoff, rate, q float64, highpass bool) biquad {
	k := math.Tan(math.Pi * cutoff / rate)
	norm := 1 / (1 + k/q + k*k)
	var b0, b1, b2 float64
	if highpass {
		b0, b1, b2 = norm, -2*norm, norm
	} else {
		b0, b1, b2 = k*k*norm, 2*k*k*norm, k*k*norm
	}
	return biquad{
		b0: b0, b1: b1, b2: b2,
		a1: 2 * (k*k - 1) * norm,
		a2: (1 - k/q + k*k) * norm,
	}
}

func newFilterPair(lowHz, highHz float64, rate int) filterPair {
	qs := [2]float64{0.541196100146197, 1.306562964876377}
	var f filterPair
	for i, q := range qs {
		f.Highpass[i] = ButterworthSection(lowHz, float64(rate), q, true)
		f.Lowpass[i] = ButterworthSection(highHz, float64(rate), q, false)
	}
	return f
}

func (b *biquad) Process(x float64) float64 {
	y := b.b0*x + b.z1
	b.z1 = b.b1*x - b.a1*y + b.z2
	b.z2 = b.b2*x - b.a2*y
	return y
}

func (f *filterPair) process(x float64) float64 {
	for i := range f.Highpass {
		x = f.Highpass[i].Process(x)
	}
	for i := range f.Lowpass {
		x = f.Lowpass[i].Process(x)
	}
	return x
}

// ComputeLinkedWindowRMS slices interleaved stereo float32 PCM ([L0, R0, ...])
// into non-overlapping windows and returns the linked stereo RMS per window
// along with the frame count of the final window.
func ComputeLinkedWindowRMS(interleavedStereo []float32, windowFrames int) ([]float64, int) {
	acc := newWindowAccumulator(windowFrames)
	n := len(interleavedStereo) - len(interleavedStereo)%2
	for i := 0; i < n; i += 2 {
		acc.addFrame(float64(interleavedStereo[i]), float64(interleavedStereo[i+1]))
	}
	return acc.finalize()
}

// ActiveWindows returns window RMS values at or above silenceDB, ignoring a
// short trailing partial window (< half a window) when full windows exist.
func ActiveWindows(windowRMS []float64, lastFrames, windowFrames int, silenceDB float64) []float64 {
	thresh := dbToLinear(silenceDB)
	limit := len(windowRMS)
	if limit > 1 && lastFrames > 0 && lastFrames < windowFrames/2 {
		limit--
	}
	active := make([]float64, 0, limit)
	for i := 0; i < limit; i++ {
		if windowRMS[i] >= thresh {
			active = append(active, windowRMS[i])
		}
	}
	return active
}

// Percentile returns the linear-interpolated percentile p in [0, 100].
func Percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	if p <= 0 {
		p = 0
	} else if p >= 100 {
		p = 100
	}
	sorted := make([]float64, len(values))
	copy(sorted, values)
	sort.Float64s(sorted)
	idx := (p / 100.0) * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	frac := idx - float64(lo)
	return sorted[lo] + (sorted[hi]-sorted[lo])*frac
}

// TopSliceGain computes the linked compression gain multiplier (<= 1.0) for a
// window whose scaled RMS exceeds targetHigh.
func TopSliceGain(scaledRMS, targetHigh, ratio float64) float64 {
	if scaledRMS <= targetHigh || targetHigh <= 0 || ratio <= 1 {
		return 1.0
	}
	return math.Pow(scaledRMS/targetHigh, (1.0/ratio)-1.0)
}

// BuildGainPlan computes a linked stereo makeup gain clamped by MaxGainDB and
// a smoothed per-window top-slice compression envelope.
func BuildGainPlan(windowRMS []float64, lastFrames, windowFrames, sampleRate int, opts Options) GainPlan {
	plan := GainPlan{
		WindowFrames:      windowFrames,
		TotalWindows:      len(windowRMS),
		BaseGain:          1.0,
		RawCompGains:      make([]float64, len(windowRMS)),
		SmoothedCompGains: make([]float64, len(windowRMS)),
	}
	for i := range plan.RawCompGains {
		plan.RawCompGains[i] = 1.0
		plan.SmoothedCompGains[i] = 1.0
	}

	active := ActiveWindows(windowRMS, lastFrames, windowFrames, opts.SilenceDB)
	plan.ActiveWindows = len(active)
	if len(active) == 0 {
		plan.Silent = true
		return plan
	}

	inputP := Percentile(active, opts.Percentile)
	plan.InputPercentile = inputP
	if inputP <= 0 {
		plan.Silent = true
		return plan
	}

	rawGainDB := linearToDB(opts.TargetHigh / inputP)
	plan.RawGainDB = rawGainDB
	gainDB := rawGainDB
	if gainDB > opts.MaxGainDB {
		gainDB = opts.MaxGainDB
		plan.GainClamped = true
	}
	if gainDB < MinGainDBDefault {
		gainDB = MinGainDBDefault
		plan.GainClamped = true
	}
	plan.AppliedGainDB = gainDB
	plan.BaseGain = dbToLinear(gainDB)

	for i, rms := range windowRMS {
		cg := TopSliceGain(rms*plan.BaseGain, opts.TargetHigh, opts.CompRatio)
		plan.RawCompGains[i] = cg
		if cg < 1.0 {
			plan.CompressedWindows++
		}
	}

	// Smooth gain changes across windows with asymmetric attack/release.
	// In the gain domain (values <= 1.0), attack triggers when gain drops
	// (more reduction needed) and release triggers when gain recovers toward 1.0.
	winRate := float64(sampleRate) / float64(windowFrames)
	attackCoeff := math.Exp(-1.0 / (math.Max(opts.AttackMS/1000.0, 1e-4) * winRate))
	releaseCoeff := math.Exp(-1.0 / (math.Max(opts.ReleaseMS/1000.0, 1e-4) * winRate))

	env := plan.RawCompGains[0]
	for i, target := range plan.RawCompGains {
		coeff := releaseCoeff
		if target < env {
			coeff = attackCoeff
		}
		env = coeff*env + (1.0-coeff)*target
		if env > 1.0 {
			env = 1.0
		}
		plan.SmoothedCompGains[i] = env
	}

	return plan
}

// WindowGainAt returns the interpolated linked compression gain at a given
// frame index using 1-window lookahead so gain begins ramping down smoothly
// before a loud window starts.
func (p *GainPlan) WindowGainAt(frame uint64) float64 {
	if len(p.SmoothedCompGains) == 0 || p.WindowFrames <= 0 {
		return 1.0
	}
	w := int(frame / uint64(p.WindowFrames))
	if w >= len(p.SmoothedCompGains) {
		return p.SmoothedCompGains[len(p.SmoothedCompGains)-1]
	}
	start := p.SmoothedCompGains[w]
	end := start
	if w+1 < len(p.SmoothedCompGains) {
		end = p.SmoothedCompGains[w+1]
	}
	frac := float64(frame%uint64(p.WindowFrames)) / float64(p.WindowFrames)
	return start + (end-start)*frac
}

// BoundaryFadeGain returns a raised-cosine fade-in/fade-out multiplier in [0, 1].
func BoundaryFadeGain(frame, totalFrames uint64, fadeFrames uint64) float64 {
	if fadeFrames == 0 || totalFrames == 0 {
		return 1.0
	}
	if 2*fadeFrames > totalFrames {
		fadeFrames = totalFrames / 2
	}
	if fadeFrames == 0 {
		return 1.0
	}
	if frame < fadeFrames {
		return 0.5 * (1.0 - math.Cos(math.Pi*float64(frame)/float64(fadeFrames)))
	}
	rem := totalFrames - 1 - frame
	if rem < fadeFrames {
		return 0.5 * (1.0 - math.Cos(math.Pi*float64(rem)/float64(fadeFrames)))
	}
	return 1.0
}

// HardLimitStereo applies a linked stereo hard peak ceiling so neither channel
// exceeds ceiling while keeping L/R balance and phase strictly unchanged.
func HardLimitStereo(l, r, ceiling float64) (float64, float64, bool) {
	if ceiling <= 0 {
		return 0, 0, l != 0 || r != 0
	}
	if ceiling > 1 {
		ceiling = 1
	}
	m := math.Max(math.Abs(l), math.Abs(r))
	if m > ceiling {
		s := ceiling / m
		return l * s, r * s, true
	}
	return l, r, false
}

// SoftLimit applies a tanh soft knee above ceiling (retained for compatibility).
func SoftLimit(x, ceiling float64) float64 {
	if ceiling >= 1 {
		return math.Max(-1, math.Min(1, x))
	}
	abs := math.Abs(x)
	if abs > ceiling {
		abs = ceiling + (1-ceiling)*math.Tanh((abs-ceiling)/(1-ceiling))
		x = math.Copysign(abs, x)
	}
	return math.Max(-1, math.Min(1, x))
}

func safeCeiling32(ceiling float64) float32 {
	if ceiling <= 0 {
		return 0
	}
	if ceiling > 1 {
		return 1
	}
	c32 := float32(ceiling)
	if float64(c32) > ceiling {
		c32 = math.Nextafter32(c32, 0)
	}
	return c32
}

// ApplyPlanToStereoPCM processes interleaved stereo float32 PCM in place of
// streaming to disk, useful for deterministic unit testing and library callers.
func ApplyPlanToStereoPCM(in []float32, totalFrames uint64, plan GainPlan, opts Options) ([]float32, ApplyStats) {
	out := make([]float32, len(in)-len(in)%2)
	fadeFrames := uint64(math.Round(float64(opts.SampleRate) * opts.FadeMS / 1000.0))
	c32 := safeCeiling32(opts.Ceiling)
	ceiling := float64(c32)
	acc := newWindowAccumulator(plan.WindowFrames)
	var stats ApplyStats

	frames := uint64(len(out) / 2)
	if totalFrames > 0 && totalFrames < frames {
		frames = totalFrames
	}
	for i := uint64(0); i < frames; i++ {
		l := float64(in[i*2])
		r := float64(in[i*2+1])
		l, r, limited, prePeak := processStereoFrame(i, frames, fadeFrames, l, r, &plan, opts, ceiling)
		if prePeak > stats.PreCeilingPeak {
			stats.PreCeilingPeak = prePeak
		}
		if limited {
			stats.LimitedFrames++
		}
		l32 := float32(l)
		r32 := float32(r)
		stats.FinalPeak = math.Max(stats.FinalPeak, math.Max(math.Abs(float64(l32)), math.Abs(float64(r32))))
		out[i*2] = l32
		out[i*2+1] = r32
		acc.addFrame(float64(l32), float64(r32))
	}
	outWin, outLast := acc.finalize()
	outActive := ActiveWindows(outWin, outLast, plan.WindowFrames, opts.SilenceDB)
	stats.OutputP = Percentile(outActive, opts.Percentile)
	return out, stats
}

func processStereoFrame(frame, totalFrames, fadeFrames uint64, l, r float64, plan *GainPlan, opts Options, ceiling float64) (float64, float64, bool, float64) {
	g := plan.BaseGain * plan.WindowGainAt(frame)
	if opts.HasPulse {
		lfo := 0.5 * (1 + math.Sin(2*math.Pi*opts.Pulse*float64(frame)/float64(opts.SampleRate)))
		g *= (1 - opts.Depth) + opts.Depth*lfo
	}
	g *= BoundaryFadeGain(frame, totalFrames, fadeFrames)

	l *= g
	r *= g
	prePeak := math.Max(math.Abs(l), math.Abs(r))
	l, r, limited := HardLimitStereo(l, r, ceiling)
	return l, r, limited, prePeak
}

func ffmpegPath() (string, error) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", fmt.Errorf("ffmpeg was not found on PATH: %w", err)
	}
	return path, nil
}

var durationRE = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)

// probeDuration returns the media duration in seconds by parsing ffmpeg's
// banner output (ffmpeg exits non-zero when invoked without an output file,
// but the banner on stderr still contains the Duration line).
func probeDuration(ffmpeg, input string) (float64, error) {
	out, _ := exec.Command(ffmpeg, "-hide_banner", "-i", input).CombinedOutput()
	m := durationRE.FindSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("could not determine duration of %s", input)
	}
	h, _ := strconv.ParseFloat(string(m[1]), 64)
	min, _ := strconv.ParseFloat(string(m[2]), 64)
	s, _ := strconv.ParseFloat(string(m[3]), 64)
	return h*3600 + min*60 + s, nil
}

func decodeToFile(ffmpeg, input, output string, opts Options, save bool, progress *progressBar) (measurements, error) {
	cmd := exec.Command(ffmpeg, "-v", "error", "-i", input, "-map", "0:a?", "-vn",
		"-ac", "2", "-ar", strconv.Itoa(opts.SampleRate), "-f", "f32le", "pipe:1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return measurements{}, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return measurements{}, fmt.Errorf("starting ffmpeg: %w", err)
	}

	var out *bufio.Writer
	var file *os.File
	if save {
		file, err = os.Create(output)
		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return measurements{}, err
		}
		defer file.Close()
		out = bufio.NewWriterSize(file, 1<<20)
	}

	// Identical Butterworth bandpass sections on L and R preserve stereo
	// balance and inter-channel phase relationships.
	filters := [2]filterPair{
		newFilterPair(opts.Highpass, opts.Lowpass, opts.SampleRate),
		newFilterPair(opts.Highpass, opts.Lowpass, opts.SampleRate),
	}
	acc := newWindowAccumulator(WindowFrames(opts.SampleRate, opts.WindowMS))
	var stats measurements
	buf := make([]byte, 1<<20)
	for {
		n, readErr := io.ReadFull(stdout, buf)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return stats, fmt.Errorf("reading decoded audio: %w", readErr)
		}
		n -= n % 8
		for i := 0; i < n; i += 8 {
			xl := float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[i : i+4])))
			xr := float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[i+4 : i+8])))
			stats.inputMax = math.Max(stats.inputMax, math.Max(math.Abs(xl), math.Abs(xr)))

			yl := filters[0].process(xl)
			yr := filters[1].process(xr)
			stats.filteredMax = math.Max(stats.filteredMax, math.Max(math.Abs(yl), math.Abs(yr)))
			acc.addFrame(yl, yr)

			if save {
				var encoded [8]byte
				binary.LittleEndian.PutUint32(encoded[0:4], math.Float32bits(float32(yl)))
				binary.LittleEndian.PutUint32(encoded[4:8], math.Float32bits(float32(yr)))
				if _, err := out.Write(encoded[:]); err != nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
					return stats, fmt.Errorf("writing filtered audio: %w", err)
				}
			}
			stats.frames++
		}
		progress.set(stats.frames)
		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			break
		}
	}
	if save {
		if err := out.Flush(); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return stats, fmt.Errorf("flushing filtered audio: %w", err)
		}
	}
	if err := cmd.Wait(); err != nil {
		return stats, fmt.Errorf("ffmpeg decode failed: %w", err)
	}
	if stats.frames == 0 {
		return stats, fmt.Errorf("no audio stream found in %s", input)
	}
	stats.windowRMS, stats.lastFrames = acc.finalize()
	return stats, nil
}

func applyAndEncode(ffmpeg, filteredPath, output string, totalFrames uint64, plan *GainPlan, opts Options, progress *progressBar) (ApplyStats, error) {
	var stats ApplyStats
	in, err := os.Open(filteredPath)
	if err != nil {
		return stats, err
	}
	defer in.Close()

	cmd := exec.Command(ffmpeg, "-y", "-v", "error", "-f", "f32le", "-ar", strconv.Itoa(opts.SampleRate),
		"-ac", "2", "-i", "pipe:0", "-c:a", "libmp3lame", "-b:a", "192k", output)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return stats, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return stats, fmt.Errorf("starting ffmpeg encoder: %w", err)
	}

	fadeFrames := uint64(math.Round(float64(opts.SampleRate) * opts.FadeMS / 1000.0))
	c32 := safeCeiling32(opts.Ceiling)
	ceiling := float64(c32)
	acc := newWindowAccumulator(plan.WindowFrames)

	r := bufio.NewReaderSize(in, 1<<20)
	buf := make([]byte, 1<<20)
	var frame uint64
	for {
		n, readErr := io.ReadFull(r, buf)
		n -= n % 8
		for i := 0; i < n; i += 8 {
			l := float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[i : i+4])))
			rSample := float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[i+4 : i+8])))

			l, rSample, limited, prePeak := processStereoFrame(frame, totalFrames, fadeFrames, l, rSample, plan, opts, ceiling)
			if prePeak > stats.PreCeilingPeak {
				stats.PreCeilingPeak = prePeak
			}
			if limited {
				stats.LimitedFrames++
			}
			l32 := float32(l)
			r32 := float32(rSample)
			stats.FinalPeak = math.Max(stats.FinalPeak, math.Max(math.Abs(float64(l32)), math.Abs(float64(r32))))
			acc.addFrame(float64(l32), float64(r32))

			binary.LittleEndian.PutUint32(buf[i:i+4], math.Float32bits(l32))
			binary.LittleEndian.PutUint32(buf[i+4:i+8], math.Float32bits(r32))
			frame++
		}
		if n > 0 {
			if _, err := stdin.Write(buf[:n]); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				_ = os.Remove(output)
				return stats, fmt.Errorf("writing audio to ffmpeg: %w", err)
			}
		}
		progress.set(frame)
		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			break
		}
		if readErr != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			_ = os.Remove(output)
			return stats, readErr
		}
	}
	if err := stdin.Close(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = os.Remove(output)
		return stats, fmt.Errorf("closing ffmpeg input: %w", err)
	}
	if err := cmd.Wait(); err != nil {
		_ = os.Remove(output)
		return stats, fmt.Errorf("ffmpeg encode failed: %w", err)
	}
	outWin, outLast := acc.finalize()
	outActive := ActiveWindows(outWin, outLast, plan.WindowFrames, opts.SilenceDB)
	stats.OutputP = Percentile(outActive, opts.Percentile)
	return stats, nil
}

func FreqLabel(hz float64) string {
	if hz >= 1000 {
		k := hz / 1000
		if k == math.Trunc(k) {
			return fmt.Sprintf("%.0fk", k)
		}
		return strconv.FormatFloat(k, 'g', -1, 64) + "k"
	}
	return strconv.Itoa(int(hz))
}

func FilterSuffix(highpassHz, lowpassHz float64) string {
	return FreqLabel(highpassHz) + "-" + FreqLabel(lowpassHz)
}

func ValidateInput(path string) error {
	str := strings.ToLower(filepath.Ext(path))
	if str != ".mp3" && str != ".wav" {
		return fmt.Errorf("only MP3 or WAV input files are supported: %s", path)
	}
	return nil
}

func FindExistingOutput(dir, name string) (string, error) {
	var found string
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && entry.Name() == name {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return found, err
}

func ParseOptions(args []string) (Options, error) {
	var opts Options
	fs := flag.NewFlagSet("ee14filter", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.IntVar(&opts.SampleRate, "sr", SampleRateDefault, "Sample rate Hz")
	fs.Float64Var(&opts.Highpass, "highpass", HighpassDefault, "High-pass Hz")
	fs.Float64Var(&opts.Lowpass, "lowpass", LowpassDefault, "Low-pass Hz")
	fs.Float64Var(&opts.Pulse, "pulse", 0, "Optional pulse rate Hz")
	fs.Float64Var(&opts.Depth, "depth", 0.85, "Pulse depth 0.0-1.0")
	fs.StringVar(&opts.Output, "output", "", "Output .mp3")
	fs.StringVar(&opts.Output, "o", "", "Output .mp3")
	fs.Float64Var(&opts.WindowMS, "window-ms", WindowMSDefault, "Linked RMS analysis window in ms (recommended 20-50)")
	fs.Float64Var(&opts.SilenceDB, "silence-db", SilenceDBDefault, "Dead-air gate threshold in dBFS")
	fs.Float64Var(&opts.Percentile, "percentile", PercentileDefault, "Active-window high-band percentile (0-100)")
	fs.Float64Var(&opts.TargetHigh, "target-high", TargetHighDefault, "Fixed target high-band linked RMS (0-1]")
	fs.Float64Var(&opts.MaxGainDB, "max-gain-db", MaxGainDBDefault, "Maximum positive gain cap in dB")
	fs.Float64Var(&opts.CompRatio, "comp-ratio", CompRatioDefault, "Top-slice compression ratio (>= 1)")
	fs.Float64Var(&opts.AttackMS, "attack-ms", AttackMSDefault, "Gain envelope attack time in ms")
	fs.Float64Var(&opts.ReleaseMS, "release-ms", ReleaseMSDefault, "Gain envelope release time in ms")
	fs.Float64Var(&opts.FadeMS, "fade-ms", FadeMSDefault, "Start/end boundary fade duration in ms")
	fs.Float64Var(&opts.Ceiling, "ceiling", CeilingDefault, "Final hard peak ceiling (0-1]")
	fs.BoolVar(&opts.MeasureOnly, "measure-only", false, "Measure and log levels without writing output")
	fs.BoolVar(&opts.NoProgress, "no-progress", false, "Disable progress output")

	var flags, positional []string
	valueFlags := map[string]bool{
		"-sr": true, "--sr": true,
		"-highpass": true, "--highpass": true,
		"-lowpass": true, "--lowpass": true,
		"-pulse": true, "--pulse": true,
		"-depth": true, "--depth": true,
		"-output": true, "--output": true, "-o": true,
		"-window-ms": true, "--window-ms": true,
		"-silence-db": true, "--silence-db": true,
		"-percentile": true, "--percentile": true,
		"-target-high": true, "--target-high": true,
		"-max-gain-db": true, "--max-gain-db": true,
		"-comp-ratio": true, "--comp-ratio": true,
		"-attack-ms": true, "--attack-ms": true,
		"-release-ms": true, "--release-ms": true,
		"-fade-ms": true, "--fade-ms": true,
		"-ceiling": true, "--ceiling": true,
	}
	boolFlags := map[string]bool{
		"--measure-only": true, "-measure-only": true,
		"--no-progress": true, "-no-progress": true,
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") && valueFlags[arg] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			if boolFlags[arg] && i+1 < len(args) && (args[i+1] == "true" || args[i+1] == "false") {
				i++
				flags = append(flags, args[i])
			}
		} else {
			positional = append(positional, arg)
		}
	}
	if err := fs.Parse(flags); err != nil {
		return opts, err
	}
	if len(positional) > 1 {
		return opts, fmt.Errorf("only one input file may be specified")
	}
	if len(positional) == 1 {
		opts.Input = positional[0]
	}
	opts.HasPulse = opts.Pulse > 0
	if opts.SampleRate <= 0 {
		return opts, fmt.Errorf("--sr must be greater than 0")
	}
	nyquist := float64(opts.SampleRate) / 2
	if opts.Highpass <= 0 || opts.Lowpass <= 0 || opts.Highpass >= opts.Lowpass {
		return opts, fmt.Errorf("--highpass and --lowpass must be greater than 0, with highpass lower than lowpass")
	}
	if opts.Lowpass >= nyquist {
		return opts, fmt.Errorf("--lowpass (%.g Hz) must be below Nyquist (%.g Hz for --sr %d)", opts.Lowpass, nyquist, opts.SampleRate)
	}
	if opts.Highpass >= 0.99*nyquist {
		return opts, fmt.Errorf("--highpass (%.g Hz) must be below Nyquist (%.g Hz for --sr %d)", opts.Highpass, nyquist, opts.SampleRate)
	}
	if opts.WindowMS <= 0 {
		return opts, fmt.Errorf("--window-ms must be greater than 0")
	}
	if opts.SilenceDB >= 0 {
		return opts, fmt.Errorf("--silence-db must be negative (dBFS)")
	}
	if opts.Percentile <= 0 || opts.Percentile > 100 {
		return opts, fmt.Errorf("--percentile must be in (0, 100]")
	}
	if opts.TargetHigh <= 0 || opts.TargetHigh > 1 {
		return opts, fmt.Errorf("--target-high must be in (0, 1]")
	}
	if opts.MaxGainDB < 0 {
		return opts, fmt.Errorf("--max-gain-db must be >= 0")
	}
	if opts.CompRatio < 1 {
		return opts, fmt.Errorf("--comp-ratio must be >= 1")
	}
	if opts.AttackMS <= 0 || opts.ReleaseMS <= 0 {
		return opts, fmt.Errorf("--attack-ms and --release-ms must be greater than 0")
	}
	if opts.FadeMS < 0 {
		return opts, fmt.Errorf("--fade-ms must be >= 0")
	}
	if opts.Depth < 0 || opts.Depth > 1 {
		return opts, fmt.Errorf("--depth must be in [0, 1]")
	}
	if opts.Ceiling <= 0 || opts.Ceiling > 1 {
		return opts, fmt.Errorf("--ceiling must be in (0, 1]")
	}
	return opts, nil
}

func logPlanSummary(pLabel string, plan GainPlan, filteredPeak float64, apply *ApplyStats) {
	if plan.Silent {
		fmt.Printf("  [stats] silent/below gate (active: 0/%d windows) | gain: +0.00 dB | compressed: 0 | input peak: %.4f (%s)\n",
			plan.TotalWindows, filteredPeak, formatDB(filteredPeak))
		return
	}
	compPct := 100.0 * float64(plan.CompressedWindows) / float64(plan.ActiveWindows)
	clampedNote := ""
	if plan.GainClamped {
		clampedNote = fmt.Sprintf(" (clamped from %+.2f dB)", plan.RawGainDB)
	}
	if apply == nil {
		fmt.Printf("  [stats] input %s: %.4f (%s) | gain: %+.2f dB%s | active: %d/%d win | compressed: %d (%.1f%%) | filtered peak: %.4f (%s)\n",
			pLabel, plan.InputPercentile, formatDB(plan.InputPercentile),
			plan.AppliedGainDB, clampedNote,
			plan.ActiveWindows, plan.TotalWindows,
			plan.CompressedWindows, compPct,
			filteredPeak, formatDB(filteredPeak))
		return
	}
	fmt.Printf("  [stats] %s: %.4f (%s) -> %.4f (%s) | gain: %+.2f dB%s | active: %d/%d win | compressed: %d (%.1f%%) | ceiling-limited: %d frames | final peak: %.4f (%s)\n",
		pLabel,
		plan.InputPercentile, formatDB(plan.InputPercentile),
		apply.OutputP, formatDB(apply.OutputP),
		plan.AppliedGainDB, clampedNote,
		plan.ActiveWindows, plan.TotalWindows,
		plan.CompressedWindows, compPct,
		apply.LimitedFrames,
		apply.FinalPeak, formatDB(apply.FinalPeak))
}

func processInput(ffmpeg, input, output string, opts Options, tempDir string) error {
	if err := ValidateInput(input); err != nil {
		return err
	}
	pLabel := percentileLabel(opts.Percentile)
	filteredPath := filepath.Join(tempDir, "filtered.f32")

	// Progress bars need the total frame count, derived from the media
	// duration. They are disabled with --no-progress, on non-interactive
	// stdout, or when the duration cannot be determined.
	var totalFrames uint64
	if !opts.NoProgress && stdoutIsTerminal() {
		if d, err := probeDuration(ffmpeg, input); err == nil && d > 0 {
			totalFrames = uint64(math.Round(d * float64(opts.SampleRate)))
		}
	}
	filterProgress := newProgressBar("Filter", totalFrames, !opts.NoProgress)
	applyProgress := newProgressBar("Apply ", totalFrames, !opts.NoProgress)

	stats, err := decodeToFile(ffmpeg, input, filteredPath, opts, !opts.MeasureOnly, filterProgress)
	filterProgress.clear()
	if err != nil {
		return err
	}

	windowFrames := WindowFrames(opts.SampleRate, opts.WindowMS)
	plan := BuildGainPlan(stats.windowRMS, stats.lastFrames, windowFrames, opts.SampleRate, opts)
	if opts.MeasureOnly {
		fmt.Printf("File: %s\n", input)
		logPlanSummary(pLabel, plan, stats.filteredMax, nil)
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return err
	}
	applyStats, err := applyAndEncode(ffmpeg, filteredPath, output, stats.frames, &plan, opts, applyProgress)
	applyProgress.clear()
	if err != nil {
		return err
	}
	if err := os.Remove(filteredPath); err != nil {
		return fmt.Errorf("removing filtered temporary audio: %w", err)
	}
	logPlanSummary(pLabel, plan, stats.filteredMax, &applyStats)
	fmt.Printf("Saved: %s\n", output)
	return nil
}

func Run(args []string) error {
	opts, err := ParseOptions(args)
	if err != nil {
		return err
	}
	projectDir, err := os.Getwd()
	if err != nil {
		return err
	}
	ffmpeg, err := ffmpegPath()
	if err != nil {
		return err
	}
	fmt.Printf("Config: %s target=%.4f (%s) | maxGain=+%.1f dB | comp=%.1f:1 | window=%.0f ms | gate=%.1f dBFS | attack/release=%.0f/%.0f ms | fade=%.1f ms | hardCeiling=%.4f (%s)\n",
		percentileLabel(opts.Percentile), opts.TargetHigh, formatDB(opts.TargetHigh),
		opts.MaxGainDB, opts.CompRatio, opts.WindowMS, opts.SilenceDB,
		opts.AttackMS, opts.ReleaseMS, opts.FadeMS,
		opts.Ceiling, formatDB(opts.Ceiling))

	if opts.MeasureOnly {
		if opts.Input == "" {
			return fmt.Errorf("--measure-only requires a single input file")
		}
		if err := ValidateInput(opts.Input); err != nil {
			return err
		}
	}

	inputs := []string{}
	if opts.Input == "" {
		if opts.Output != "" {
			return fmt.Errorf("--output can only be used when an input file is provided")
		}
		
		// First pass: find all input files
		entries, err := os.ReadDir(filepath.Join(projectDir, "mp3_in"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		
		fmt.Println("Finding files to process...")
		
		allInputs := []string{}
		for _, entry := range entries {
			if !entry.IsDir() {
				str := strings.ToLower(filepath.Ext(entry.Name()))
				if str == ".mp3" || str == ".wav" {
					allInputs = append(allInputs, filepath.Join(projectDir, "mp3_in", entry.Name()))
				}
			}
		}
		sort.Strings(allInputs)
		
		if len(allInputs) == 0 {
			fmt.Printf("No .mp3 or .wav files in %s\n", filepath.Join(projectDir, "mp3_in"))
			return nil
		}
		
		// Second pass: filter to only unprocessed files
		outputDir := filepath.Join(projectDir, "mp3_out")
		if !opts.MeasureOnly {
			if err := os.MkdirAll(outputDir, 0755); err != nil {
				return err
			}
		}
		
		for _, input := range allInputs {
			base := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
			name := base + "_" + FilterSuffix(opts.Highpass, opts.Lowpass) + ".mp3"
			
			if !opts.MeasureOnly {
				existing, err := FindExistingOutput(outputDir, name)
				if err != nil {
					return err
				}
				if existing != "" {
					fmt.Printf("Skipping (already exists): %s\n", existing)
					continue
				}
			}
			inputs = append(inputs, input)
		}
		
		if len(inputs) == 0 {
			fmt.Println("All files already processed.")
			return nil
		}
	} else {
		if err := ValidateInput(opts.Input); err != nil {
			return err
		}
		inputs = append(inputs, opts.Input)
	}

	outputDir := filepath.Join(projectDir, "mp3_out")
	if !opts.MeasureOnly {
		if err := os.MkdirAll(outputDir, 0755); err != nil {
			return err
		}
	}
	for i, input := range inputs {
		base := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
		name := base + "_" + FilterSuffix(opts.Highpass, opts.Lowpass) + ".mp3"
		output := opts.Output
		if !opts.MeasureOnly {
			if output == "" {
				existing, err := FindExistingOutput(outputDir, name)
				if err != nil {
					return err
				}
				if existing != "" {
					fmt.Printf("Skipping (already exists): %s\n", existing)
					continue
				}
				output = filepath.Join(outputDir, name)
			} else if _, err := os.Stat(output); err == nil {
				fmt.Printf("Skipping (already exists): %s\n", output)
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			fmt.Printf("Processing (%d/%d): %s\n", i+1, len(inputs), input)
		}
		tempDir, err := os.MkdirTemp("", "ee14filter-*")
		if err != nil {
			return err
		}
		err = processInput(ffmpeg, input, output, opts, tempDir)
		removeErr := os.RemoveAll(tempDir)
		if err != nil {
			return err
		}
		if removeErr != nil {
			return fmt.Errorf("removing temporary audio data: %w", removeErr)
		}
	}
	return nil
}
