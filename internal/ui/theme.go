package ui

import (
	"image/color"
	"io"
	"os"

	"charm.land/fang/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// The palette: Tron's red on the grid, softened to rest the eye. Amber stays
// for warnings so they read apart from everything else.
var (
	neon     = lipgloss.Color("#F44F44") // the light: keys, bars, titles
	ember    = lipgloss.Color("#F98D69") // done, selected, added
	grid     = lipgloss.Color("#2A0A0A") // backgrounds
	whiteHot = lipgloss.Color("#FFE8E2") // text on red
	amber    = lipgloss.Color("#FFB000")
	derezzed = lipgloss.Color("#6E6E6E") // removed lines

	// The progress bars: a trail from deep red to neon over a dark red track.
	barTrail = lipgloss.Color("#75211C")
	barLight = neon
	barTrack = lipgloss.Color("#3E1A18")
)

// NewStyles returns the palette.
func NewStyles() Styles {
	return Styles{
		Title: lipgloss.NewStyle().Bold(true),
		Dim:   lipgloss.NewStyle().Faint(true),
		Key:   lipgloss.NewStyle().Foreground(neon),
		Value: lipgloss.NewStyle(),
		OK:    lipgloss.NewStyle().Foreground(ember),
		Warn:  lipgloss.NewStyle().Foreground(amber),
		Err:   lipgloss.NewStyle().Foreground(whiteHot).Background(neon).Bold(true),
	}
}

// FangColorScheme gives help, usage and errors the same palette.
func FangColorScheme(c lipgloss.LightDarkFunc) fang.ColorScheme {
	s := fang.DefaultColorScheme(c)
	s.Title, s.Program, s.Flag = neon, neon, neon
	s.Command, s.QuotedString = ember, ember
	s.Codeblock = c(lipgloss.Color("#FFF0EC"), grid)
	s.ErrorHeader = [2]color.Color{whiteHot, neon}
	return s
}

// promptTheme is huh's Charm theme in the palette.
var promptTheme = huh.ThemeFunc(func(isDark bool) *huh.Styles {
	t := huh.ThemeCharm(isDark)
	f := &t.Focused
	f.Title = f.Title.Foreground(neon)
	f.NoteTitle = f.NoteTitle.Foreground(neon)
	f.Directory = f.Directory.Foreground(neon)
	f.SelectSelector = f.SelectSelector.Foreground(neon)
	f.NextIndicator = f.NextIndicator.Foreground(neon)
	f.PrevIndicator = f.PrevIndicator.Foreground(neon)
	f.MultiSelectSelector = f.MultiSelectSelector.Foreground(neon)
	f.SelectedOption = f.SelectedOption.Foreground(ember)
	f.SelectedPrefix = f.SelectedPrefix.Foreground(ember)
	f.FocusedButton = f.FocusedButton.Foreground(whiteHot).Background(neon)
	f.Next = f.FocusedButton
	f.TextInput.Cursor = f.TextInput.Cursor.Foreground(neon)
	f.TextInput.Prompt = f.TextInput.Prompt.Foreground(neon)
	blurredBase := t.Blurred.Base
	t.Blurred = t.Focused
	t.Blurred.Base, t.Blurred.Card = blurredBase, blurredBase
	t.Blurred.NextIndicator, t.Blurred.PrevIndicator = lipgloss.NewStyle(), lipgloss.NewStyle()
	t.Group.Title = f.Title
	return t
})

// Output is w for styled text: without colors when it is not a terminal or
// NO_COLOR is set.
func Output(w io.Writer) io.Writer { return colorprofile.NewWriter(w, os.Environ()) }
