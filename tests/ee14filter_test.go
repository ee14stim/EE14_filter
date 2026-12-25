package main_test

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	ee14filter "mp4_to_estim_mp3/ee14filter"
)

func TestProgressBarLine(t *testing.T) {
	got := ee14filter.ProgressBarLine("Filter", 50, 200, ee14filter.ProgressBarWidth)
	want := "\rFilter [#######-----------------------]  25%"
	if got != want {
		t.Fatalf("ProgressBarLine() = %q, want %q", got, want)
	}

	// done beyond total is clamped to 100%.
	got = ee14filter.ProgressBarLine("Apply ", 300, 200, ee14filter.ProgressBarWidth)
	want = "\rApply  [##############################] 100%"
	if got != want {
		t.Fatalf("ProgressBarLine() = %q, want %q", got, want)
	}

	// Unknown total renders a plain marker without a percentage.
	got = ee14filter.ProgressBarLine("Filter", 0, 0, 4)
	if got != "\rFilter [====]" {
		t.Fatalf("ProgressBarLine() with total 0 = %q", got)
	}
}

func TestFilterSuffix(t *testing.T) {
	if got, want := ee14filter.FilterSuffix(500, 20000), "500-20k"; got != want {
		t.Fatalf("FilterSuffix() = %q, want %q", got, want)
	}
	if got, want := ee14filter.FreqLabel(7500), "7.5k"; got != want {
		t.Fatalf("FreqLabel() = %q, want %q", got, want)
	}
}

func TestValidateInput(t *testing.T) {
	if err := ee14filter.ValidateInput("track.MP3"); err != nil {
		t.Fatalf("ValidateInput() rejected uppercase extension: %v", err)
	}
	if err := ee14filter.ValidateInput("video.mp4"); err == nil {
		t.Fatal("ValidateInput() accepted a non-MP3 file")
	}
}

func TestSoftLimit(t *testing.T) {
	const ceiling = 0.82
	if got := ee14filter.SoftLimit(ceiling, ceiling); got != ceiling {
		t.Fatalf("SoftLimit() changed a signal at the ceiling: %v", got)
	}
	if got := ee14filter.SoftLimit(2, ceiling); got <= ceiling || got >= 1 {
		t.Fatalf("SoftLimit() = %v, want a value between ceiling and 1", got)
	}
	if got := ee14filter.SoftLimit(-2, ceiling); got >= -ceiling || got <= -1 {
		t.Fatalf("SoftLimit() = %v, want a value between -1 and -ceiling", got)
	}
	if got := ee14filter.SoftLimit(2, 1); got != 1 {
		t.Fatalf("SoftLimit() with ceiling 1 = %v, want 1", got)
	}
}

func TestFindExistingOutputNested(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "1 Great", "track_500-20k.mp3")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ee14filter.FindExistingOutput(root, filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("FindExistingOutput() = %q, want %q", got, path)
	}
}

func TestParseOptionsAllowsInputAfterFlags(t *testing.T) {
	opts, err := ee14filter.ParseOptions([]string{"--pulse", "2.5", "track.mp3", "--depth", "0.5"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Input != "track.mp3" || !opts.HasPulse || opts.Pulse != 2.5 || opts.Depth != 0.5 {
		t.Fatalf("ParseOptions() returned unexpected options: %+v", opts)
	}
}

func TestParseOptionsNewFlagsAndValidation(t *testing.T) {
	opts, err := ee14filter.ParseOptions([]string{
		"--window-ms", "40",
		"--silence-db", "-45",
		"--percentile", "97",
		"--target-high", "0.32",
		"--max-gain-db", "15",
		"--comp-ratio", "6",
		"--attack-ms", "8",
		"--release-ms", "200",
		"--fade-ms", "10",
		"--ceiling", "0.85",
		"in.mp3",
	})
	if err != nil {
		t.Fatalf("ParseOptions() unexpected error: %v", err)
	}
	if opts.WindowMS != 40 || opts.SilenceDB != -45 || opts.Percentile != 97 ||
		opts.TargetHigh != 0.32 || opts.MaxGainDB != 15 || opts.CompRatio != 6 ||
		opts.AttackMS != 8 || opts.ReleaseMS != 200 || opts.FadeMS != 10 || opts.Ceiling != 0.85 {
		t.Fatalf("ParseOptions() parsed unexpected values: %+v", opts)
	}

	invalidCases := [][]string{
		{"--window-ms", "0"},
		{"--silence-db", "0"},
		{"--percentile", "101"},
		{"--target-high", "0"},
		{"--max-gain-db", "-1"},
		{"--comp-ratio", "0.5"},
		{"--attack-ms", "0"},
		{"--release-ms", "-5"},
		{"--fade-ms", "-1"},
		{"--ceiling", "1.1"},
	}
	for _, args := range invalidCases {
		if _, err := ee14filter.ParseOptions(args); err == nil {
			t.Fatalf("ParseOptions(%v) expected error, got nil", args)
		}
	}
}

func TestButterworthSectionIsStable(t *testing.T) {
	b := ee14filter.ButterworthSection(500, 44100, 0.707, true)
	for _, sample := range []float64{1, 0, 0, 0, 0} {
		if got := b.Process(sample); math.IsNaN(got) || math.IsInf(got, 0) {
			t.Fatalf("filter produced a non-finite value: %v", got)
		}
	}
}

func TestWindowedActiveMeasurementIgnoresDeadAirAndShortTail(t *testing.T) {
	const winFrames = 100
	windowRMS := []float64{0.001, 0.005, 0.10, 0.20, 0.30, 0.99}
	active := ee14filter.ActiveWindows(windowRMS, 10, winFrames, -40.0)
	if len(active) != 3 {
		t.Fatalf("ActiveWindows() len = %d, want 3 (got %v)", len(active), active)
	}
	if active[0] != 0.10 || active[1] != 0.20 || active[2] != 0.30 {
		t.Fatalf("ActiveWindows() = %v, want [0.1 0.2 0.3]", active)
	}
}

func TestBuildGainPlanMatchesPercentileAndCompressesTopSlice(t *testing.T) {
	opts, err := ee14filter.ParseOptions([]string{
		"--target-high", "0.35",
		"--percentile", "95",
		"--max-gain-db", "18",
		"--comp-ratio", "5",
		"--window-ms", "30",
	})
	if err != nil {
		t.Fatal(err)
	}
	// 100 active windows: 95 around 0.10, 5 spikes at 0.30 (well above p95).
	wins := make([]float64, 100)
	for i := 0; i < 95; i++ {
		wins[i] = 0.10
	}
	for i := 95; i < 100; i++ {
		wins[i] = 0.30
	}
	plan := ee14filter.BuildGainPlan(wins, 1323, 1323, 44100, opts)
	if plan.Silent {
		t.Fatal("expected non-silent plan")
	}
	if plan.GainClamped {
		t.Fatalf("expected unclamped gain, got raw=%.2f dB applied=%.2f dB", plan.RawGainDB, plan.AppliedGainDB)
	}
	// p95 of [95x0.10, 5x0.30] is slightly above 0.10 (~0.11).
	if got := plan.InputPercentile * plan.BaseGain; math.Abs(got-opts.TargetHigh) > 1e-6 {
		t.Fatalf("scaled p95 = %.6f, want %.6f", got, opts.TargetHigh)
	}
	if plan.CompressedWindows != 5 {
		t.Fatalf("CompressedWindows = %d, want 5", plan.CompressedWindows)
	}
	// Verify 5:1 compression math on the first spike window.
	scaledSpike := 0.30 * plan.BaseGain
	wantCG := math.Pow(scaledSpike/opts.TargetHigh, (1.0/5.0)-1.0)
	if math.Abs(plan.RawCompGains[95]-wantCG) > 1e-9 {
		t.Fatalf("RawCompGains[95] = %.6f, want %.6f", plan.RawCompGains[95], wantCG)
	}
	// Envelope smoothing should drop during spikes (<= 1.0) monotonically.
	if plan.SmoothedCompGains[95] >= 1.0 || plan.SmoothedCompGains[95] < plan.RawCompGains[95]-1e-9 {
		t.Fatalf("SmoothedCompGains[95] = %.6f out of expected range", plan.SmoothedCompGains[95])
	}
}

func TestBuildGainPlanClampsMaxGainAndHandlesSilence(t *testing.T) {
	opts, err := ee14filter.ParseOptions([]string{"--max-gain-db", "12", "--target-high", "0.35"})
	if err != nil {
		t.Fatal(err)
	}

	quiet := []float64{0.02, 0.02, 0.02, 0.02}
	plan := ee14filter.BuildGainPlan(quiet, 1323, 1323, 44100, opts)
	if !plan.GainClamped || math.Abs(plan.AppliedGainDB-12.0) > 1e-9 {
		t.Fatalf("expected gain clamped to +12 dB, got %.4f dB (clamped=%v)", plan.AppliedGainDB, plan.GainClamped)
	}
	if plan.CompressedWindows != 0 {
		t.Fatalf("expected 0 compressed windows when clamped below target, got %d", plan.CompressedWindows)
	}

	silent := []float64{0.0001, 0.0005, 0.002}
	sPlan := ee14filter.BuildGainPlan(silent, 1323, 1323, 44100, opts)
	if !sPlan.Silent || sPlan.AppliedGainDB != 0 || sPlan.BaseGain != 1 {
		t.Fatalf("expected silent plan with 0 dB gain, got %+v", sPlan)
	}
}

func TestQuietAndLoudSignalsConvergeToTightBand(t *testing.T) {
	opts, err := ee14filter.ParseOptions([]string{
		"--target-high", "0.35",
		"--max-gain-db", "20",
		"--ceiling", "0.82",
		"--fade-ms", "2",
		"--window-ms", "20",
	})
	if err != nil {
		t.Fatal(err)
	}
	const sr = 44100
	winFrames := ee14filter.WindowFrames(sr, opts.WindowMS)
	frames := winFrames * 40 // 0.8 s

	makeSignal := func(amp float64) []float32 {
		pcm := make([]float32, frames*2)
		for i := 0; i < frames; i++ {
			s := amp * math.Sin(2*math.Pi*1000*float64(i)/float64(sr))
			// Add a couple of transient spikes near the end to mimic e-stim bursts.
			if i >= winFrames*38 && i < winFrames*39 {
				s *= 2.5
			}
			pcm[i*2] = float32(s)
			pcm[i*2+1] = float32(0.5 * s) // asymmetric stereo pan
		}
		return pcm
	}

	quietIn := makeSignal(0.08)
	loudIn := makeSignal(0.65)

	qWin, qLast := ee14filter.ComputeLinkedWindowRMS(quietIn, winFrames)
	qPlan := ee14filter.BuildGainPlan(qWin, qLast, winFrames, sr, opts)
	qOut, qStats := ee14filter.ApplyPlanToStereoPCM(quietIn, uint64(frames), qPlan, opts)

	lWin, lLast := ee14filter.ComputeLinkedWindowRMS(loudIn, winFrames)
	lPlan := ee14filter.BuildGainPlan(lWin, lLast, winFrames, sr, opts)
	lOut, lStats := ee14filter.ApplyPlanToStereoPCM(loudIn, uint64(frames), lPlan, opts)

	if math.Abs(qStats.OutputP-lStats.OutputP) > 0.02 {
		t.Fatalf("quiet and loud output p95 diverged: quiet=%.4f loud=%.4f", qStats.OutputP, lStats.OutputP)
	}
	if qStats.FinalPeak > opts.Ceiling || lStats.FinalPeak > opts.Ceiling {
		t.Fatalf("final peak exceeded hard ceiling %.4f: quiet=%.4f loud=%.4f", opts.Ceiling, qStats.FinalPeak, lStats.FinalPeak)
	}
	// Verify linked stereo ratio R/L == 0.5 preserved strictly on every non-zero sample.
	for name, out := range map[string][]float32{"quiet": qOut, "loud": lOut} {
		for i := 0; i < frames; i++ {
			l, r := float64(out[i*2]), float64(out[i*2+1])
			if math.Abs(l) < 1e-4 {
				continue
			}
			ratio := r / l
			if math.Abs(ratio-0.5) > 1e-4 {
				t.Fatalf("%s frame %d altered stereo ratio: got %.6f, want 0.5", name, i, ratio)
			}
		}
		// Boundary fade starts and ends at 0.
		if out[0] != 0 || out[1] != 0 || out[(frames-1)*2] != 0 || out[(frames-1)*2+1] != 0 {
			t.Fatalf("%s missing boundary fade to zero", name)
		}
	}
}

func TestHardLimitStereoPreservesBalance(t *testing.T) {
	l, r, limited := ee14filter.HardLimitStereo(1.64, -0.82, 0.82)
	if !limited {
		t.Fatal("expected HardLimitStereo to trigger")
	}
	if math.Abs(l-0.82) > 1e-12 || math.Abs(r-(-0.41)) > 1e-12 {
		t.Fatalf("HardLimitStereo() = (%.6f, %.6f), want (0.820000, -0.410000)", l, r)
	}
}
