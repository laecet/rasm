// Package scripts tests the release scripts.
package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func formula(t *testing.T, checksums string) (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "checksums.txt")
	if err := os.WriteFile(path, []byte(checksums), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "homebrew-formula.sh", "v1.2.3", path).Output()
	return string(out), err
}

// Every platform's archive is paired with its own checksum.
func TestFormulaPairsEachArchiveWithItsChecksum(t *testing.T) {
	sums := map[string]string{
		"darwin_arm64": strings.Repeat("a", 64),
		"linux_amd64":  strings.Repeat("b", 64),
		"linux_arm64":  strings.Repeat("c", 64),
	}
	var checksums string
	for platform, sum := range sums {
		checksums += sum + "  rasm_" + platform + ".tar.gz\n"
	}
	got, err := formula(t, checksums)
	if err != nil {
		t.Fatal(err)
	}
	for platform, sum := range sums {
		want := "url \"https://github.com/laecet/rasm/releases/download/v1.2.3/rasm_" + platform + ".tar.gz\"\n      sha256 \"" + sum + "\"\n"
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "version \"1.2.3\"\n") {
		t.Errorf("wrong version in:\n%s", got)
	}
}

// A release that lacks an archive yields no formula, not a broken one.
func TestFormulaFailsWithoutAChecksum(t *testing.T) {
	got, err := formula(t, strings.Repeat("a", 64)+"  rasm_darwin_arm64.tar.gz\n")
	if err == nil || got != "" {
		t.Errorf("want an error and no output, got %v and:\n%s", err, got)
	}
}
