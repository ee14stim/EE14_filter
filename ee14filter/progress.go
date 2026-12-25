package ee14filter

import (
	"fmt"
	"os"
	"strings"
)

// ProgressBarWidth is the number of bar cells rendered by ProgressBarLine.
const ProgressBarWidth = 30

// ProgressBarLine renders a fixed-width single-line progress bar such as:
//
//	Filter [########--------------------------]  27%
//
// total == 0 renders a plain "[done]" marker.
func ProgressBarLine(prefix string, done, total uint64, width int) string {
	if width < 1 {
		width = 1
	}
	if total == 0 {
		return fmt.Sprintf("\r%s [%s]", prefix, strings.Repeat("=", width))
	}
	if done > total {
		done = total
	}
	pct := int(float64(done) * 100 / float64(total))
	filled := width * pct / 100
	bar := strings.Repeat("#", filled) + strings.Repeat("-", width-filled)
	return fmt.Sprintf("\r%s [%s] %3d%%", prefix, bar, pct)
}

// progressBar renders a single-line progress bar on stdout, redrawing only
// when the whole-percent value changes. A nil *progressBar is safe to use,
// so callers can disable the bar by passing nil.
type progressBar struct {
	prefix  string
	total   uint64
	width   int
	lastPct int
}

// newProgressBar returns nil when disabled or when the total is unknown.
func newProgressBar(prefix string, total uint64, enabled bool) *progressBar {
	if !enabled || total == 0 {
		return nil
	}
	return &progressBar{
		prefix:  prefix,
		total:   total,
		width:   ProgressBarWidth,
		lastPct: -1,
	}
}

// set redraws the bar for done units out of total.
func (p *progressBar) set(done uint64) {
	if p == nil {
		return
	}
	if done > p.total {
		done = p.total
	}
	pct := int(float64(done) * 100 / float64(p.total))
	if pct == p.lastPct {
		return
	}
	p.lastPct = pct
	fmt.Fprint(os.Stdout, ProgressBarLine(p.prefix, done, p.total, p.width))
}

// clear erases the bar from the current line.
func (p *progressBar) clear() {
	if p == nil {
		return
	}
	// Overwrite prefix + " [" + width + "] " + "%3d%%" plus the leading \r.
	spaces := len(p.prefix) + p.width + 8 + 1
	fmt.Fprint(os.Stdout, "\r"+strings.Repeat(" ", spaces)+"\r")
}

// stdoutIsTerminal reports whether stdout looks like an interactive terminal.
func stdoutIsTerminal() bool {
	info, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}