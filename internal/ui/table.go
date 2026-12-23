package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"golang.org/x/term"
)

// Table prints rows under headers: a bordered table on a terminal, tab
// separated columns otherwise so scripts can cut them.
func Table(w io.Writer, headers []string, rows [][]string) {
	if !Interactive(w) {
		tw := tabwriter.NewWriter(w, 2, 0, 2, ' ', 0)
		fmt.Fprintln(tw, strings.Join(headers, "\t"))
		for _, r := range rows {
			fmt.Fprintln(tw, strings.Join(r, "\t"))
		}
		tw.Flush()
		return
	}
	st := NewStyles()
	cell := lipgloss.NewStyle().Padding(0, 1)
	t := table.New().Headers(headers...).Rows(rows...).
		Border(lipgloss.RoundedBorder()).BorderStyle(st.Dim).
		BorderColumn(false).BorderRow(false).
		StyleFunc(func(row, _ int) lipgloss.Style {
			if row == table.HeaderRow {
				return cell.Bold(true)
			}
			return cell
		})
	// Wide rows are truncated rather than wrapped around the terminal.
	if f, ok := w.(*os.File); ok {
		if width, _, err := term.GetSize(int(f.Fd())); err == nil && width > 0 && lipgloss.Width(t.String()) > width {
			t = t.Width(width).Wrap(false)
		}
	}
	lipgloss.Fprintln(w, t.String())
}
