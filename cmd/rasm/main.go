package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"charm.land/fang/v2"
	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/cache"
	"github.com/laecet/rasm/v2/internal/ui"
	"github.com/laecet/rasm/v2/skills"
)

func main() {
	forgetGitRepository()
	cache.SetBuild(version, commit)
	// The scratch directory goes however the process ends. A live view
	// handles Ctrl+C itself; a signal ends it or a prompt first (docs/design.md).
	ui.BeforeExit = removeScratch
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
	go func() {
		for s := range sig {
			if s == os.Interrupt && ui.Live() {
				continue
			}
			// Ending a prompt makes the command return too: whichever
			// goroutine exits first, it is with the signal's code.
			code := 143
			if s == os.Interrupt {
				code = 130
			}
			ending.Store(int32(code))
			exitMu.Lock()
			ui.StopLive()
			ui.StopPrompting()
			removeScratch()
			os.Exit(code)
		}
	}()
	// fang: styled help and errors, --version, completions and manpages.
	err := fang.Execute(context.Background(), root(),
		fang.WithVersion(buildVersion()), fang.WithCommit(commit), fang.WithColorSchemeFunc(ui.FangColorScheme),
		fang.WithErrorHandler(func(w io.Writer, styles fang.Styles, err error) {
			// A failed --check is already in the command's summary; only the
			// exit code needs to say it again.
			var cf checkFailed
			if errors.As(err, &cf) {
				return
			}
			if errors.Is(err, ui.ErrInterrupted) {
				if ending.Load() == 0 {
					fmt.Fprintln(w, styles.ErrorText.UnsetTransform().Render(err.Error()))
				}
				return
			}
			// fang's default title-cases the message, which mangles paths
			// and cluster names; print it as it is.
			if f, ok := w.(*os.File); ok && !ui.Interactive(f) {
				fmt.Fprintln(w, "error:", err)
				return
			}
			fmt.Fprintln(w, styles.ErrorHeader.String())
			fmt.Fprintln(w, styles.ErrorText.UnsetTransform().Render(err.Error()))
			fmt.Fprintln(w)
		}))
	exitMu.Lock()
	removeScratch()
	if code := ending.Load(); code != 0 {
		os.Exit(int(code))
	}
	if errors.Is(err, ui.ErrInterrupted) {
		os.Exit(130) // as the signal would have
	}
	if err != nil {
		os.Exit(1)
	}
}

// exitMu is held by whichever goroutine ends the process, the signal
// handler or main; ending is the exit code a signal chose, 0 for none.
var (
	exitMu sync.Mutex
	ending atomic.Int32
)

// buildVersion is the release version, or what module build info knows.
func buildVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

func root() *cobra.Command {
	c := &cobra.Command{
		Use:   "rasm",
		Short: "Render a cluster fleet from CUE to committed Kubernetes manifests",
		Long: `rasm renders a fleet of Kubernetes clusters from CUE to committed YAML.

Run it from the root of a CUE module that declares ` + "`clusters`" + ` and
` + "`components`" + `; each cluster's components land under ./deploy/ for Argo CD to
sync. What the output contains is declared in CUE; flags choose what to render
and how to run.`,
		Example: `  rasm init                         # start a fleet here
  rasm render                       # the whole fleet, from the module root
  rasm render --cluster prod-1      # one cluster
  rasm render --check --diff        # CI: is deploy/ up to date?
  rasm impact --from main           # what this branch changes, on which clusters
  rasm watch                        # re-render as the CUE changes
  rasm show --cluster prod-1 --instance argocd   # manifests to stdout
  rasm list --json                  # clusters and instances
  rasm explain deploy/.../Deployment.apps.yaml   # where a file comes from
  rasm vendor crds                  # make the charts' kinds declarable under Resources`,
		// main prints the error once; a usage dump after a CUE error buries it.
		SilenceUsage:               true,
		SilenceErrors:              true,
		Args:                       unknownCommand,
		SuggestionsMinimumDistance: 2, // cobra's default, which SuggestionsFor does not apply
		RunE: func(cmd *cobra.Command, _ []string) error {
			if skill, _ := cmd.Flags().GetBool("skill"); skill {
				_, err := io.WriteString(cmd.OutOrStdout(), skills.Rasm)
				return err
			}
			return cmd.Help()
		},
	}
	c.Flags().Bool("skill", false, "print the agent skill (SKILL.md) for this release")
	c.AddCommand(initCmd())
	c.AddCommand(renderCmd())
	c.AddCommand(impactCmd())
	c.AddCommand(watchCmd())
	c.AddCommand(showCmd())
	c.AddCommand(listCmd())
	c.AddCommand(explainCmd())
	c.AddCommand(vendorCmd())
	c.AddCommand(cacheCmd())
	c.AddCommand(versionCmd())
	return c
}

// unknownCommand keeps `rasm <typo>` an error with suggestions, as cobra
// gives it for a root that does not run.
func unknownCommand(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())
	if s := cmd.SuggestionsFor(args[0]); len(s) > 0 {
		msg += "\n\nDid you mean this?"
		for _, name := range s {
			msg += "\n\t" + name
		}
	}
	return errors.New(msg)
}

// Set by the release build (-X main.version=...); empty for `go install`
// and local builds, which fall back to module build info.
var version, commit, date string

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the rasm version",
		RunE: func(cmd *cobra.Command, args []string) error {
			if version != "" {
				fmt.Printf("rasm v%s (%s, %s)\n", version, commit, date)
				return nil
			}
			v, rev := "unknown", ""
			if bi, ok := debug.ReadBuildInfo(); ok {
				v = bi.Main.Version
				for _, s := range bi.Settings {
					if s.Key == "vcs.revision" && len(s.Value) >= 12 {
						rev = s.Value[:12]
					}
				}
			}
			if rev != "" {
				v += " (" + rev + ")"
			}
			fmt.Println("rasm", v)
			return nil
		},
	}
}

// userCacheDir is os.UserCacheDir; tests point it elsewhere.
var userCacheDir = os.UserCacheDir

// cacheRoot is rasm's directory under the user's cache directory, if any.
// Without one nothing is cached on disk: a shared temp path is not trusted.
func cacheRoot() (string, bool) {
	d, err := userCacheDir()
	if err != nil || !filepath.IsAbs(d) {
		return "", false
	}
	return filepath.Join(d, "rasm"), true
}

// mustCacheRoot is cacheRoot for the cache commands, which have nothing to
// act on without one.
func mustCacheRoot() (string, error) {
	d, ok := cacheRoot()
	if !ok {
		return "", errors.New("no user cache directory (is $HOME set?): rasm caches nothing")
	}
	return d, nil
}

// scratch is a private directory for this process, removed by removeScratch:
// where charts are downloaded to when there is no cache to keep them in.
var scratch = sync.OnceValues(func() (string, error) { return os.MkdirTemp("", "rasm-*") })

var scratchUsed atomic.Bool

func scratchDir() (string, error) {
	scratchUsed.Store(true)
	return scratch()
}

func removeScratch() {
	if scratchUsed.Load() {
		if d, err := scratch(); err == nil {
			os.RemoveAll(d)
		}
	}
}

// cacheMaxAge is how long a cached evaluation or render may go unused
// before the daily sweep removes it.
const cacheMaxAge = 30 * 24 * time.Hour

func cacheCmd() *cobra.Command {
	c := &cobra.Command{Use: "cache", Short: "Inspect or clear the on-disk caches"}
	c.AddCommand(&cobra.Command{
		Use:   "path",
		Short: "Print the cache directory",
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := mustCacheRoot()
			if err != nil {
				return err
			}
			fmt.Println(root)
			return nil
		},
	})
	var olderThan time.Duration
	prune := &cobra.Command{
		Use:   "prune",
		Short: "Delete cached evaluations and renders not used recently",
		Long: `Deletes the cached evaluations and renders not used for --older-than.
Every command that loads the fleet already does this once a day for entries
unused for 30 days; chart downloads are kept.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := mustCacheRoot()
			if err != nil {
				return err
			}
			var n int
			var size int64
			for _, s := range []string{"eval", "renders"} {
				removed, freed, err := cache.Sweep(filepath.Join(root, s), olderThan)
				if err != nil {
					return err
				}
				n, size = n+removed, size+freed
			}
			fmt.Printf("removed %d entries, %.1f MB\n", n, float64(size)/(1<<20))
			return nil
		},
	}
	prune.Flags().DurationVar(&olderThan, "older-than", cacheMaxAge, "remove entries unused for this long")
	c.AddCommand(prune)
	c.AddCommand(&cobra.Command{
		Use:   "clear",
		Short: "Delete all cached evaluations, renders and chart downloads",
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := mustCacheRoot()
			if err != nil {
				return err
			}
			if err := os.RemoveAll(root); err != nil {
				return err
			}
			fmt.Println("cleared", root)
			return nil
		},
	})
	return c
}
