// Package skills holds the agent skills rasm ships, embedded so the binary
// can print the copy that matches its own release.
package skills

import _ "embed"

// Rasm is skills/rasm/SKILL.md.
//
//go:embed rasm/SKILL.md
var Rasm string
