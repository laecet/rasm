package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type (
	phaseMsg string
	stageMsg struct {
		label      string
		perCluster map[string][]string
		nouns      [2]string
	}
	workMsg   struct{ cluster, instance string }
	doneMsg   struct{ cluster, instance string }
	printMsg  string
	finishMsg string
	tickMsg   time.Time
)

type instState int

const (
	pending instState = iota
	running
	finished
)

type instRow struct {
	name       string
	state      instState
	start, end time.Time
}

// dur is how long the instance has taken so far, or zero when unknown.
func (i instRow) dur(now time.Time) time.Duration {
	switch {
	case i.start.IsZero():
		return 0
	case i.state == running:
		return now.Sub(i.start)
	default:
		return i.end.Sub(i.start)
	}
}

type clusterRow struct {
	name  string
	insts []instRow
	index map[string]int
	done  int
}

// miniWidth is the per-cluster bar width.
const miniWidth = 8

// Detail levels the arrow keys move between.
const (
	levelClusters  = iota // one line per cluster with what it is rendering
	levelInstances        // every instance of the selected cluster
)

// keyMap is what the keys do; the legend under the view is drawn from it.
type keyMap struct {
	open, back, up, down, quit key.Binding
}

func newKeyMap() keyMap {
	return keyMap{
		open: key.NewBinding(key.WithKeys("right", "l", "enter"), key.WithHelp("→", "open")),
		back: key.NewBinding(key.WithKeys("left", "h", "esc"), key.WithHelp("←", "back")),
		up:   key.NewBinding(key.WithKeys("up", "k")),
		down: key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↑↓", "move")),
		quit: key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "stop")),
	}
}

type model struct {
	styles     Styles
	start      time.Time
	stageStart time.Time
	spin       spinner.Model
	bar        progress.Model
	mini       progress.Model
	phase      string
	label      string
	total      int
	done       int
	clusters   []clusterRow
	index      map[string]int
	width      int
	height     int
	keys       bool // stdin is a terminal: the arrow keys work
	keymap     keyMap
	help       help.Model
	nouns      [2]string
	level      int
	cursor     int // selected cluster in the detail levels
	quiting    bool
}

func newModel(st Styles, start time.Time) model {
	colors := progress.WithColors(barTrail, barLight)
	h := help.New()
	h.ShortSeparator = " · "
	h.Styles.ShortKey, h.Styles.ShortDesc, h.Styles.ShortSeparator, h.Styles.Ellipsis = st.Dim, st.Dim, st.Dim, st.Dim
	bar := progress.New(progress.WithWidth(32), progress.WithoutPercentage(), colors)
	mini := progress.New(progress.WithWidth(miniWidth), progress.WithoutPercentage(), colors)
	bar.EmptyColor, mini.EmptyColor = barTrack, barTrack
	return model{
		styles: st,
		start:  start,
		keymap: newKeyMap(),
		help:   h,
		spin:   spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(st.Key)),
		bar:    bar,
		mini:   mini,
		width:  80,
		height: 24,
	}
}

func (m model) Init() tea.Cmd { return tea.Batch(m.spin.Tick, tick()) }

func tick() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// Spinner, label, count, elapsed and ETA need about 50 columns.
		m.bar.SetWidth(max(10, min(40, m.width-52)))
		m.help.SetWidth(max(1, m.width-3))
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, m.keymap.quit):
			return m, tea.Interrupt
		case key.Matches(msg, m.keymap.open):
			m.level = min(levelInstances, m.level+1)
		case key.Matches(msg, m.keymap.back):
			m.level = max(levelClusters, m.level-1)
		case key.Matches(msg, m.keymap.up):
			m.cursor = max(0, m.cursor-1)
		case key.Matches(msg, m.keymap.down):
			m.cursor = min(max(0, len(m.clusters)-1), m.cursor+1)
		}
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	case tickMsg:
		return m, tick() // refresh the elapsed times
	case phaseMsg:
		m.phase = string(msg)
	case stageMsg:
		m.label = msg.label
		m.nouns = msg.nouns
		m.phase = ""
		m.done = 0
		m.total = 0
		m.stageStart = time.Now()
		m.clusters = nil
		m.index = map[string]int{}
		names := make([]string, 0, len(msg.perCluster))
		for n := range msg.perCluster {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			row := clusterRow{name: n, index: map[string]int{}}
			for _, in := range msg.perCluster[n] {
				row.index[in] = len(row.insts)
				row.insts = append(row.insts, instRow{name: in})
			}
			m.index[n] = len(m.clusters)
			m.clusters = append(m.clusters, row)
			m.total += len(row.insts)
		}
		m.cursor = min(m.cursor, max(0, len(m.clusters)-1))
	case workMsg:
		if in := m.inst(msg.cluster, msg.instance); in != nil && in.state == pending {
			in.state = running
			in.start = time.Now()
		}
	case doneMsg:
		m.done++
		if ci, ok := m.index[msg.cluster]; ok {
			m.clusters[ci].done++
			if in := m.inst(msg.cluster, msg.instance); in != nil {
				in.state = finished
				in.end = time.Now()
			}
		}
	case printMsg:
		return m, tea.Println(string(msg))
	case finishMsg:
		// Println persists above the view; the view itself is cleared on exit.
		m.quiting = true
		if msg == "" {
			return m, tea.Quit
		}
		return m, tea.Sequence(tea.Println(string(msg)), tea.Quit)
	}
	return m, nil
}

// inst finds an instance row, or nil. Rows live in slices the model owns,
// so the pointer is good until the next stage.
func (m *model) inst(cluster, instance string) *instRow {
	ci, ok := m.index[cluster]
	if !ok {
		return nil
	}
	ii, ok := m.clusters[ci].index[instance]
	if !ok {
		return nil
	}
	return &m.clusters[ci].insts[ii]
}

func (m model) View() tea.View {
	if m.quiting {
		return tea.NewView("")
	}
	st := m.styles
	now := time.Now()
	elapsed := st.Dim.Render(now.Sub(m.start).Round(100 * time.Millisecond).String())
	var lines []string
	switch {
	case m.total == 0:
		lines = append(lines, fmt.Sprintf("%s %s %s", m.spin.View(), m.phase, elapsed))
	default:
		pct := float64(m.done) / float64(m.total)
		lines = append(lines, fmt.Sprintf("%s %s %s %s %s%s", m.spin.View(), m.label, m.bar.ViewAs(pct),
			st.Title.Render(fmt.Sprintf("%d/%d", m.done, m.total)), elapsed, m.eta(now)))
	}
	hint := m.hint()
	budget := m.height - 2 - len(lines)
	if hint != "" {
		budget--
	}
	switch {
	case m.total == 0 || len(m.clusters) == 0:
	case m.level == levelInstances:
		lines = append(lines, m.instanceList(now, budget)...)
	default:
		lines = append(lines, m.clusterList(now, budget)...)
	}
	if hint != "" {
		lines = append(lines, hint)
	}
	// A line wider than the terminal wraps, and a wrapped line throws off
	// the in-place redraw; so does a view taller than the terminal.
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, max(1, m.width-1), "…")
	}
	if m.height > 2 && len(lines) > m.height-2 {
		lines = lines[:m.height-2]
	}
	// No trailing newline: the renderer counts lines to redraw in place.
	return tea.NewView(strings.Join(lines, "\n"))
}

// hint is the key legend, when keys work and there is something to open.
func (m model) hint() string {
	if !m.keys || len(m.clusters) < 2 {
		return ""
	}
	items, group := "components", "cluster"
	// A stage without group names has one group, and so no legend.
	if m.nouns[0] != "" && m.nouns[0] != "instances" && m.nouns[1] != "" {
		items, group = m.nouns[0], strings.TrimSuffix(m.nouns[1], "s")
	}
	k := m.keymap
	k.down.SetHelp("↑↓", group)
	var legend []key.Binding
	if m.level == levelInstances {
		k.back.SetHelp("←", group+"s")
		legend = []key.Binding{k.back, k.down, k.quit}
	} else {
		k.open.SetHelp("→", items)
		legend = []key.Binding{k.open, k.down, k.quit}
	}
	return "  " + m.help.ShortHelpView(legend)
}

// eta estimates the remainder of the stage once enough has happened for the
// rate to mean something: a second in and a tenth of the way through.
func (m model) eta(now time.Time) string {
	since := now.Sub(m.stageStart)
	if m.done == 0 || m.done >= m.total || since < time.Second || m.done*10 < m.total {
		return ""
	}
	perItem := since / time.Duration(m.done)
	left := perItem * time.Duration(m.total-m.done)
	return m.styles.Dim.Render(fmt.Sprintf(" · ~%s left", left.Round(time.Second)))
}

// clusterList is one line per cluster -- bar, count and the instances it
// is rendering right now -- scrolled to keep the selected one in view.
func (m model) clusterList(now time.Time, budget int) []string {
	// One row would only repeat the bar above it.
	if budget < 1 || len(m.clusters) < 2 {
		return nil
	}
	nameW, countW := 0, 0
	for _, c := range m.clusters {
		nameW = max(nameW, len([]rune(c.name)))
		countW = max(countW, len(fmt.Sprintf("%d/%d", c.done, len(c.insts))))
	}
	nameW = min(nameW, 28)
	st := m.styles
	first := 0
	if len(m.clusters) > budget {
		first = min(max(0, m.cursor-budget/2), len(m.clusters)-budget)
	}
	var out []string
	for i := first; i < len(m.clusters) && i < first+budget; i++ {
		cl := m.clusters[i]
		mark := "  "
		if i == m.cursor {
			mark = st.Key.Render("▸ ")
		}
		var busy []string
		for _, in := range cl.insts {
			if in.state == running {
				busy = append(busy, in.name+showDur(st, in.dur(now)))
			}
		}
		detail := strings.Join(busy, " · ")
		if detail == "" && cl.done == len(cl.insts) {
			detail = st.OK.Render("done")
		}
		out = append(out, strings.TrimRight(fmt.Sprintf("%s%-*s %s %s  %s", mark, nameW, clip(cl.name, nameW), m.miniBar(cl), m.count(cl, countW), detail), " "))
	}
	return out
}

// instanceList shows every instance of the selected cluster with its state
// and timing, in as many columns as fit.
func (m model) instanceList(now time.Time, budget int) []string {
	if budget < 2 || m.cursor >= len(m.clusters) {
		return nil
	}
	st := m.styles
	cl := m.clusters[m.cursor]
	runningN := 0
	for _, in := range cl.insts {
		if in.state == running {
			runningN++
		}
	}
	out := []string{fmt.Sprintf("%s%s %s %s", st.Key.Render("▸ "), st.Title.Render(cl.name), m.miniBar(cl),
		st.Dim.Render(fmt.Sprintf("%d/%d · %d running", cl.done, len(cl.insts), runningN)))}
	type cell struct{ plain, styled string }
	cells := make([]cell, 0, len(cl.insts))
	cellW := 0
	for _, in := range cl.insts {
		mark, text := "·", in.name
		switch in.state {
		case running:
			mark = m.spin.View()
		case finished:
			mark = st.OK.Render("✓")
		}
		d := in.dur(now)
		if d >= minDur {
			text = in.name + " " + d.Round(100*time.Millisecond).String()
		}
		plain := "· " + text
		cellW = max(cellW, len([]rune(plain)))
		styled := mark + " " + in.name + showDur(st, d)
		if in.state == pending {
			styled = st.Dim.Render(plain)
		}
		cells = append(cells, cell{plain, styled})
	}
	cols := max(1, (m.width-4)/(cellW+2))
	rows := (len(cells) + cols - 1) / cols
	maxRows := rows
	if rows > budget-1 {
		maxRows = budget - 2
	}
	for r := 0; r < maxRows; r++ {
		var b strings.Builder
		b.WriteString("    ")
		for c := 0; c < cols; c++ {
			i := r*cols + c
			if i >= len(cells) {
				break
			}
			pad := cellW - len([]rune(cells[i].plain))
			b.WriteString(cells[i].styled + strings.Repeat(" ", pad+2))
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	if rows > maxRows {
		out = append(out, "    "+st.Dim.Render(fmt.Sprintf("… and %d more", len(cells)-maxRows*cols)))
	}
	return out
}

// minDur is the shortest duration worth printing; below it the figure
// would only read 0s.
const minDur = 100 * time.Millisecond

// showDur renders d dimmed with a leading space, or nothing when too short
// to mean anything.
func showDur(st Styles, d time.Duration) string {
	if d < minDur {
		return ""
	}
	return " " + st.Dim.Render(d.Round(100*time.Millisecond).String())
}

func (m model) miniBar(cl clusterRow) string {
	return m.mini.ViewAs(float64(cl.done) / float64(max(1, len(cl.insts))))
}

func (m model) count(cl clusterRow, w int) string {
	s := fmt.Sprintf("%*s", w, fmt.Sprintf("%d/%d", cl.done, len(cl.insts)))
	if cl.done >= len(cl.insts) {
		return m.styles.OK.Render(s)
	}
	return m.styles.Dim.Render(s)
}

// clip shortens s to w runes with an ellipsis.
func clip(s string, w int) string {
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return string(append(r[:w-1], '…'))
}
