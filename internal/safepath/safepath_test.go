package safepath

import "testing"

func TestIsName(t *testing.T) {
	for s, want := range map[string]bool{"app": true, "a..b": true, ".hidden": true, "": false, ".": false, "..": false, "a/b": false, `a\b`: false} {
		if IsName(s) != want {
			t.Errorf("IsName(%q) = %v", s, !want)
		}
	}
}

func TestHasParent(t *testing.T) {
	for p, want := range map[string]bool{"charts/app": false, "charts/a..b": false, "..": true, "charts/../x": true, "a/..": true, "": false} {
		if HasParent(p) != want {
			t.Errorf("HasParent(%q) = %v", p, !want)
		}
	}
}
