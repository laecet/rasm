package ui

import (
	"fmt"
	"io"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// Segment is one phase of a run, for Phases.
type Segment struct {
	Label string
	Dur   time.Duration
}

// Phases formats where the time went: a proportional bar per phase on a
// terminal, a plain list otherwise.
func Phases(w io.Writer, segs []Segment) string {
	var total time.Duration
	for _, s := range segs {
		total += s.Dur
	}
	parts := make([]string, 0, len(segs))
	if !Interactive(w) || total == 0 {
		for _, s := range segs {
			parts = append(parts, fmt.Sprintf("%s %s", s.Label, s.Dur.Round(time.Millisecond)))
		}
		return strings.Join(parts, ", ")
	}
	st := NewStyles()
	const width = 24
	for _, s := range segs {
		n := int(float64(width) * float64(s.Dur) / float64(total))
		cells := strings.Repeat("▰", max(1, n))
		parts = append(parts, fmt.Sprintf("%s %s %s", s.Label, st.Key.Render(cells), st.Dim.Render(s.Dur.Round(time.Millisecond).String())))
	}
	return strings.Join(parts, "  ")
}

// Row is one line of the Summary; Notes are indented beneath it.
type Row struct {
	Key, Value string
	Notes      []string
}

// Summary prints the end-of-render figures: styled on a terminal, as the
// plain `key: value` lines scripts have been reading otherwise.
func Summary(w io.Writer, rows []Row) {
	st := NewStyles()
	width := 0
	for _, r := range rows {
		width = max(width, len(r.Key))
	}
	tty := Interactive(w)
	for _, r := range rows {
		if tty {
			lipgloss.Fprintf(w, "%s %s\n", st.Key.Render(fmt.Sprintf("%-*s", width, r.Key)), st.Value.Render(r.Value))
		} else {
			fmt.Fprintf(w, "%-*s %s\n", width+1, r.Key+":", r.Value)
		}
		for _, n := range r.Notes {
			if tty {
				lipgloss.Fprintf(w, "%s %s\n", strings.Repeat(" ", width), st.Dim.Render(n))
			} else {
				fmt.Fprintf(w, "%s %s\n", strings.Repeat(" ", width+1), n)
			}
		}
	}
}

// Diff prints a unified diff: hunks and headers colored on a terminal,
// verbatim otherwise.
func Diff(w io.Writer, unified string) {
	if !Interactive(w) {
		io.WriteString(w, unified)
		return
	}
	st := NewStyles()
	add := lipgloss.NewStyle().Foreground(ember)
	del := lipgloss.NewStyle().Foreground(derezzed)
	for _, line := range strings.SplitAfter(unified, "\n") {
		if line == "" {
			continue
		}
		body := strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "+++ "), strings.HasPrefix(line, "--- "):
			lipgloss.Fprintln(w, st.Title.Render(body))
		case strings.HasPrefix(line, "@@"):
			lipgloss.Fprintln(w, st.Key.Render(body))
		case strings.HasPrefix(line, "+"):
			lipgloss.Fprintln(w, add.Render(body))
		case strings.HasPrefix(line, "-"):
			lipgloss.Fprintln(w, del.Render(body))
		default:
			lipgloss.Fprintln(w, body)
		}
	}
}
