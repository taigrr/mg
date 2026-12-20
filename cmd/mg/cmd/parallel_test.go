package cmd

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/taigrr/mg/parse"
)

func TestRunPool(t *testing.T) {
	for _, test := range []struct {
		name      string
		workers   int
		repoCount int
	}{
		{name: "empty", workers: 3},
		{name: "serial", workers: 1, repoCount: 6},
		{name: "parallel", workers: 3, repoCount: 12},
		{name: "excess workers", workers: 8, repoCount: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			// jobs is shared by the commands, so these cases must stay serial.
			previousJobs := jobs
			jobs = test.workers
			defer func() { jobs = previousJobs }()

			repos := make([]parse.Repo, test.repoCount)
			want := make([]string, test.repoCount)
			for index := range repos {
				repos[index] = parse.Repo{Path: fmt.Sprintf("repo-%d", index), Remote: fmt.Sprintf("remote-%d", index)}
				want[index] = repos[index].Path + ":" + repos[index].Remote
			}
			original := append([]parse.Repo{}, repos...)

			started := make(chan struct{}, test.repoCount)
			release := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			defer unblock()
			var mutex sync.Mutex
			calls := make(map[string]int)
			active, peak := 0, 0
			finished := make(chan []string, 1)
			go func() {
				finished <- runPool(repos, func(repo parse.Repo) string {
					mutex.Lock()
					calls[repo.Path]++
					active++
					peak = max(peak, active)
					mutex.Unlock()
					started <- struct{}{}
					<-release
					mutex.Lock()
					active--
					mutex.Unlock()
					return repo.Path + ":" + repo.Remote
				})
			}()

			// Hold callbacks until every available worker is occupied. This
			// proves actual parallelism without relying on elapsed-time guesses.
			deadline := time.NewTimer(5 * time.Second)
			defer deadline.Stop()
			for range min(test.workers, test.repoCount) {
				select {
				case <-started:
				case <-deadline.C:
					t.Fatal("pool did not fill its available workers")
				}
			}
			unblock()
			var got []string
			select {
			case got = <-finished:
			case <-deadline.C:
				t.Fatal("pool did not finish")
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("results = %v, want %v in input order", got, want)
			}
			if !reflect.DeepEqual(repos, original) {
				t.Error("pool modified input repositories")
			}
			mutex.Lock()
			defer mutex.Unlock()
			if peak != min(test.workers, test.repoCount) || active != 0 {
				t.Errorf("peak/remaining callbacks = %d/%d, want %d/0", peak, active, min(test.workers, test.repoCount))
			}
			for _, repo := range repos {
				if calls[repo.Path] != 1 {
					t.Errorf("callback for %s called %d times, want once", repo.Path, calls[repo.Path])
				}
			}
			if len(calls) != len(repos) {
				t.Errorf("callbacks visited %d repositories, want %d", len(calls), len(repos))
			}
		})
	}
}
