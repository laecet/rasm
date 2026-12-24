package model

import (
	"strings"
	"testing"

	"cuelang.org/go/cue/cuecontext"
)

// A field with a message of its own is explained, in a package and inline; a
// field of the same name deeper down is not.
func TestExplainOnlyTheComponentsOwnFields(t *testing.T) {
	const def = "#C: {name?: string, checkOutput: *\"warn\" | \"error\" | \"off\", charts?: [...close({name?: string})]}\n"
	for src, want := range map[string]string{
		def + `Component: #C & {resources: []}`:               "Component.resources: not a field of a component; declare",
		def + `components: a: #C & {manifestLayout: "split"}`: "components.a.manifestLayout: not a field",
		def + `Component: #C & {checkOutput: "eror"}`:         `Component.checkOutput: must be "warn", "error" or "off"`,
		def + `Component: #C & {charts: [{resources: []}]}`:   "",
		def + `Component: #C & {other: 1}`:                    "",
	} {
		err := cuecontext.New().CompileString(src).Validate()
		if err == nil {
			t.Fatalf("no error for %s", src)
		}
		got := explain(err)
		if want == "" {
			if got != err {
				t.Errorf("explained: %v", got)
			}
		} else if !strings.HasPrefix(got.Error(), want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
