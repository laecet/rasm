package render

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"

	"github.com/laecet/rasm/v2/internal/model"
)

// chartRepo serves one chart, demo 0.1.0, described as marker.
func chartRepo(t *testing.T, marker string) string {
	t.Helper()
	dir := t.TempDir()
	ch := &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: "v2", Name: "demo", Version: "0.1.0", Description: marker},
	}
	tgz, err := chartutil.Save(ch, dir)
	if err != nil {
		t.Fatal(err)
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			fmt.Fprintf(w, "apiVersion: v1\nentries:\n  demo:\n  - name: demo\n    version: 0.1.0\n    apiVersion: v2\n    urls: [%s/demo-0.1.0.tgz]\n", srv.URL)
		case "/demo-0.1.0.tgz":
			http.ServeFile(w, r, tgz)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestPullsOfOneNameAndVersionFromTwoReposStayApart(t *testing.T) {
	t.Setenv("HELM_REPOSITORY_CACHE", t.TempDir())
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(t.TempDir(), "repositories.yaml"))
	repos := map[string]string{"a": chartRepo(t, "from-a"), "b": chartRepo(t, "from-b")}
	r := New(nil, t.TempDir(), t.TempDir(), nil, true)

	var wg sync.WaitGroup
	got := map[string]string{}
	var mu sync.Mutex
	for name, url := range repos {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := r.pull(&model.Chart{Name: "demo", Version: "0.1.0", Repo: url})
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			got[name] = p
			mu.Unlock()
		}()
	}
	wg.Wait()
	for name, p := range got {
		ch, err := loader.Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if m := ch.Metadata.Description; m != "from-"+name {
			t.Errorf("repo %s pulled %v", name, m)
		}
	}
	entries, _ := os.ReadDir(r.ChartDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".pull-") {
			t.Errorf("temporary directory %s left behind", e.Name())
		}
	}
}
