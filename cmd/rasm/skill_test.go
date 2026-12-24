package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/laecet/rasm/v2/skills"
)

// --skill prints the embedded skill as is; a mistyped command stays an error
// that suggests the command meant.
func TestSkillFlagAndUnknownCommand(t *testing.T) {
	var out bytes.Buffer
	c := root()
	c.SetOut(&out)
	c.SetArgs([]string{"--skill"})
	if err := c.Execute(); err != nil {
		t.Fatal(err)
	}
	if out.String() != skills.Rasm || !strings.HasPrefix(skills.Rasm, "---\nname: rasm\n") {
		t.Fatalf("--skill printed %d bytes, not the embedded skill", out.Len())
	}

	c = root()
	c.SetOut(&bytes.Buffer{})
	c.SetArgs([]string{"rendr"})
	err := c.Execute()
	if err == nil || !strings.Contains(err.Error(), `unknown command "rendr"`) || !strings.Contains(err.Error(), "render") {
		t.Fatalf("a mistyped command: %v", err)
	}
}
