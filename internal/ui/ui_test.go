package ui

import (
	"bytes"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

var escapes = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\a]*\a|\r`)

func strip(b []byte) string { return escapes.ReplaceAllString(string(b), "") }

// syncBuffer lets the program's writer and the test share a buffer.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestPlainModeIsOneLinePerPhase(t *testing.T) {
	var out bytes.Buffer
	r := Start(&out, false)
	r.Phase("Evaluating the fleet")
	r.Stage("rendering", map[string][]string{"a": {"x", "y", "z"}})
	r.Done("a", "x")
	r.Warn("chart x tracks a branch")
	r.Finish("✓ 1 clusters · 3 instances · 1s")
	got := strip(out.Bytes())
	want := "• Evaluating the fleet\n• rendering 3 instances on 1 clusters\nwarning: chart x tracks a branch\n✓ 1 clusters · 3 instances · 1s\n"
	if got != want {
		t.Errorf("plain output:\n%q\nwant\n%q", got, want)
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Errorf("plain output to a buffer must carry no escape codes: %q", out.String())
	}
}

func TestLiveViewDrawsProgressAndKeepsTheClosingLine(t *testing.T) {
	var out syncBuffer
	r := &Reporter{w: &out, styles: NewStyles(), start: time.Now()}
	m := newModel(r.styles, r.start)
	r.prog = tea.NewProgram(m, tea.WithOutput(&out), tea.WithInput(nil), tea.WithWindowSize(100, 24))
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		if _, err := r.prog.Run(); err != nil {
			t.Errorf("program: %v", err)
		}
	}()

	r.Phase("Evaluating the fleet")
	time.Sleep(150 * time.Millisecond)
	r.Stage("rendering", map[string][]string{"aws-eu-dev": {"podinfo", "cilium"}, "aws-eu-prod": {"podinfo", "cilium"}})
	r.Working("aws-eu-dev", "podinfo")
	time.Sleep(150 * time.Millisecond)
	r.Done("aws-eu-dev", "podinfo")
	r.Done("aws-eu-dev", "cilium")
	r.Info("  ✂ removed deploy/x.yaml")
	r.Warn("something to know")
	time.Sleep(150 * time.Millisecond)
	r.Finish("✓ done")

	// The renderer diffs cells, so counters may not be contiguous in the
	// capture; what the frames contain is asserted on the model directly.
	got := strip([]byte(out.String()))
	for _, want := range []string{"Evaluating the fleet", "rendering", "aws-eu-dev", "aws-eu-prod", "podinfo", "✂ removed deploy/x.yaml", "something to know", "✓ done"} {
		if !strings.Contains(got, want) {
			t.Errorf("live output lacks %q:\n%s", want, got)
		}
	}
	// The closing line must survive the view being cleared on exit: it is the
	// last thing written.
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "✓ done" {
		t.Errorf("last line = %q; want the closing line", last)
	}
}

func TestArrowKeysOpenAClusterIntoItsInstances(t *testing.T) {
	var mm tea.Model = newModel(NewStyles(), time.Now())
	m := mm.(model)
	m.keys = true
	mm = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	mm, _ = mm.Update(stageMsg{label: "rendering", perCluster: map[string][]string{
		"aws-eu-dev": {"argocd", "cilium", "keda"}, "aws-eu-prod": {"argocd", "cilium"}}})
	mm, _ = mm.Update(workMsg{"aws-eu-dev", "cilium"})
	mm, _ = mm.Update(doneMsg{"aws-eu-dev", "argocd"})

	view := func() string { return strip([]byte(mm.View().Content)) }
	v := view()
	for _, want := range []string{"▸ aws-eu-dev", "aws-eu-prod", "1/3", "cilium", "→ components · ↑↓ cluster · ctrl+c stop"} {
		if !strings.Contains(v, want) {
			t.Errorf("cluster level lacks %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "keda") {
		t.Errorf("cluster level lists only what is rendering:\n%s", v)
	}
	mm, _ = mm.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	v = view()
	for _, want := range []string{"▸ aws-eu-dev", "1/3 · 1 running", "✓ argocd", "cilium", "· keda", "← clusters · ↑↓ cluster · ctrl+c stop"} {
		if !strings.Contains(v, want) {
			t.Errorf("instance level lacks %q:\n%s", want, v)
		}
	}
	mm, _ = mm.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if v = view(); !strings.Contains(v, "▸ aws-eu-prod") || !strings.Contains(v, "0/2") {
		t.Errorf("down should select the next cluster:\n%s", v)
	}
	mm, _ = mm.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	mm, _ = mm.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if v = view(); !strings.Contains(v, "→ components") || strings.Contains(v, "keda") {
		t.Errorf("left should be back at the cluster list, and stay there:\n%s", v)
	}
	if _, cmd := mm.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}); cmd == nil {
		t.Error("ctrl+c must produce a command (the interrupt)")
	}
}

func TestStageOfNamesWhatItCounts(t *testing.T) {
	var out bytes.Buffer
	r := Start(&out, false)
	r.StageOf("vendoring", map[string][]string{"charts": {"cilium", "keda"}, "crds of cilium": {"a.yaml"}}, "sources", "groups")
	if got, want := strip(out.Bytes()), "• vendoring 3 sources in 2 groups\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTableIsTabSeparatedOffATerminal(t *testing.T) {
	var buf bytes.Buffer
	Table(&buf, []string{"KIND", "SOURCE"}, [][]string{{"Certificate", "chart cert-manager"}, {"Order", "chart cert-manager"}})
	want := "KIND         SOURCE\nCertificate  chart cert-manager\nOrder        chart cert-manager\n"
	if buf.String() != want {
		t.Errorf("got\n%q\nwant\n%q", buf.String(), want)
	}
}
