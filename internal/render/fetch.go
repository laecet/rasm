package render

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/laecet/rasm/v2/internal/atomicfile"
	"github.com/laecet/rasm/v2/internal/model"
)

func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:16]
}

// maxChartArchive bounds a downloaded chart archive; real ones are a few
// megabytes at most, and a URL that never ends must not fill the disk.
const maxChartArchive = 1 << 30

// fetchURL downloads a chart archive. The write is atomic, so an interrupted
// download never leaves a truncated archive that a later run would load.
func (r *Renderer) fetchURL(c *model.Chart) (string, error) {
	dir, err := r.chartDir()
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", c.URL, err)
	}
	dest := filepath.Join(dir, "url-"+shortHash(c.URL)+".tgz")
	if _, err := os.Stat(dest); err == nil {
		return dest, nil
	}

	cl := &http.Client{Timeout: 5 * time.Minute}
	resp, err := cl.Get(c.URL)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", c.URL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch %s: HTTP %d", c.URL, resp.StatusCode)
	}
	if err := atomicfile.Copy(dest, resp.Body, 0o644, maxChartArchive); err != nil {
		return "", fmt.Errorf("fetch %s: %w", c.URL, err)
	}
	return dest, nil
}

// fetchGit shallow-clones a repository at a ref (init and fetch, so a commit
// SHA works as well as a tag or branch) and returns the chart subdirectory.
func (r *Renderer) fetchGit(c *model.Chart) (string, error) {
	g := c.Git
	dir, err := r.chartDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(dir, "git-"+shortHash(g.URL+"\x00"+g.Ref))
	sub := func() string {
		if g.Path == "" {
			return root
		}
		return filepath.Join(root, filepath.FromSlash(g.Path))
	}
	if _, err := os.Stat(root); err == nil {
		if _, err := os.Stat(sub()); err != nil {
			return "", fmt.Errorf("chart %s: path %q not found in %s@%s", c.Name, g.Path, g.URL, g.Ref)
		}
		return sub(), nil
	}

	// Clone into a temp dir and rename, so an interrupted clone cannot leave a
	// partial tree that a later run mistakes for a complete one.
	tmp, err := os.MkdirTemp(dir, ".clone-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)

	steps := [][]string{
		{"init", "--quiet"},
		{"remote", "add", "origin", g.URL},
		{"fetch", "--quiet", "--depth", "1", "origin", g.Ref},
		{"checkout", "--quiet", "--detach", "FETCH_HEAD"},
	}
	for _, args := range steps {
		cmd := exec.Command("git", args...)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("chart %s: git %s in %s@%s: %w: %s",
				c.Name, args[0], g.URL, g.Ref, err, out)
		}
	}
	if err := os.RemoveAll(filepath.Join(tmp, ".git")); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, root); err != nil {
		// A concurrent process may have won the race; its tree is equivalent.
		if _, statErr := os.Stat(root); statErr != nil {
			return "", err
		}
	}
	if _, err := os.Stat(sub()); err != nil {
		return "", fmt.Errorf("chart %s: path %q not found in %s@%s", c.Name, g.Path, g.URL, g.Ref)
	}
	return sub(), nil
}
