package model

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"

	"cuelang.org/go/cue"
)

// fromCache fills results from the evaluation cache and returns the indexes
// of the tasks it could not.
func (f *Fleet) fromCache(o Options, tasks []task, results []Instance, progress func(task)) []int {
	var misses []int
	for i, t := range tasks {
		if t.key != "" {
			if s, ok := o.Cache.Get(t.key); ok {
				var inst Instance
				if err := json.Unmarshal([]byte(s), &inst); err == nil && localChartsExist(f.ModuleRoot, inst) {
					restoreCharts(&inst)
					results[i] = inst
					f.Cached++
					progress(t)
					continue
				}
			}
		}
		misses = append(misses, i)
	}

	return misses
}

// evaluateAll evaluates the missed tasks on parallel evaluators, each with
// its own CUE context: worker 0 is this fleet's evaluator, the others
// compile their own copy of the packages.
func (f *Fleet) evaluateAll(o Options, plans []clusterPlan, dirs []string, tasks []task, misses []int, results []Instance, progress func(task)) error {
	var mu sync.Mutex
	workers := o.Workers
	if workers <= 0 {
		workers = min(runtime.NumCPU(), 2)
	}
	workers = max(1, min(workers, len(misses)))

	// What is live while evaluating is mostly the compiled packages, which do
	// not change; the default GOGC lets the heap grow to twice that before a
	// collection. Half the headroom took 1.5 GB off the peak with four
	// evaluators and nothing measurable off the speed. Only here: the same
	// setting made the chart renders that follow 40% slower.
	if os.Getenv("GOGC") == "" {
		defer debug.SetGCPercent(debug.SetGCPercent(50))
	}

	evs := make([]*evaluator, workers)
	evs[0] = f.ev
	var wg sync.WaitGroup
	var firstErr error
	var all []error
	fail := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		all = append(all, err)
		mu.Unlock()
	}
	for w := 1; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			ev, err := newEvaluator(f.ModuleRoot, f.ev.entryRel, o.WithoutResources)
			if err != nil {
				fail(err)
				return
			}
			evs[w] = ev
		}(w)
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	for _, ev := range evs {
		wg.Add(1)
		go func(ev *evaluator) {
			defer wg.Done()
			if err := ev.loadDirs(dirs); err != nil {
				fail(err)
			}
		}(ev)
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}

	queue := make(chan int)
	for _, ev := range evs {
		wg.Add(1)
		go func(ev *evaluator) {
			defer wg.Done()
			for i := range queue {
				mu.Lock()
				stop := firstErr != nil && !o.KeepGoing
				mu.Unlock()
				if stop {
					continue
				}
				t := tasks[i]
				pl := plans[t.plan]
				inst, err := ev.evaluate(pl.key, pl.cl, t.entry)
				if err != nil {
					fail(&InstanceError{Cluster: pl.cl.Name, Instance: pl.entries[t.entry].Instance, Err: explain(err)})
					continue
				}
				if t.key != "" {
					if b, err := json.Marshal(inst); err == nil {
						_ = o.Cache.Put(t.key, string(b))
					}
				}
				mu.Lock()
				results[i] = inst
				f.Evaluated++
				mu.Unlock()
				progress(t)
			}
		}(ev)
	}
	for _, i := range misses {
		queue <- i
	}
	close(queue)
	wg.Wait()
	if firstErr != nil {
		if o.KeepGoing && len(all) > 1 {
			sort.Slice(all, func(i, j int) bool { return all[i].Error() < all[j].Error() })
			return Errors(all)
		}
		return firstErr
	}
	return nil
}

// evaluate instantiates one wave entry of a cluster in this evaluator's own
// context, re-deriving the CUE values from the cluster key and entry index.
func (ev *evaluator) evaluate(key string, cl Cluster, entryIdx int) (Instance, error) {
	cv := ev.clusters.LookupPath(cue.MakePath(cue.Str(key)))
	entries, err := ev.waveEntries(cv, key, cl.Name)
	if err != nil {
		return Instance{}, err
	}
	if entryIdx >= len(entries) {
		return Instance{}, fmt.Errorf("cluster %s: wave entry %d out of range", cl.Name, entryIdx)
	}
	return ev.instantiate(clusterPlan{key: key, cl: cl, cv: cv, entries: entries}, entries[entryIdx])
}

// InstanceError is the failure of one instance.
type InstanceError struct {
	Cluster, Instance string
	Err               error
}

func (e *InstanceError) Error() string {
	return fmt.Sprintf("%s/%s: %v", e.Cluster, e.Instance, e.Err)
}
func (e *InstanceError) Unwrap() error { return e.Err }

// Errors is every failure of a run with KeepGoing set, sorted.
type Errors []error

func (es Errors) Error() string {
	parts := make([]string, len(es))
	for i, e := range es {
		parts[i] = e.Error()
	}
	return fmt.Sprintf("%d instances failed:\n%s", len(es), strings.Join(parts, "\n"))
}

// Unwrap lets errors.Is and errors.As see through to each failure.
func (es Errors) Unwrap() []error { return es }
