package simulate

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
)

// Seeds are the histories to run.
type Seeds struct {
	From, Count uint64
	Steps       int
	Workers     int
	Without     string // a reason of the oracle that does not count
}

// Found is the result of a search. Seed and Failure are those of the lowest
// seed that failed, so the result does not depend on the workers.
type Found struct {
	Histories uint64         `json:"histories"`
	Seed      uint64         `json:"seed"`
	Failure   string         `json:"failure"`
	Stats     map[string]int `json:"stats"`
}

// Search runs the histories until one fails.
func Search(s Seeds, newDisk func() (Disk, error)) Found {
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		next  = s.From
		found = Found{Stats: map[string]int{}}
	)
	take := func() (uint64, bool) {
		mu.Lock()
		defer mu.Unlock()
		if next >= s.From+s.Count || found.Failure != "" {
			return 0, false
		}
		next++
		return next - 1, true
	}
	for range max(1, s.Workers) {
		wg.Go(func() {
			for {
				seed, ok := take()
				if !ok {
					return
				}
				w := RunWithout(s.Without, Generate(seed, s.Steps), newDisk, nil)
				mu.Lock()
				found.Histories++
				for name, n := range w.Stats {
					found.Stats[name] += n
				}
				if w.Failure != "" && (found.Failure == "" || seed < found.Seed) {
					found.Seed, found.Failure = seed, w.Failure
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return found
}

// Save writes a history as JSON, one step on each line.
func Save(path string, history []Step) error {
	var b strings.Builder
	for i, s := range history {
		line, err := json.Marshal(s)
		if err != nil {
			return fmt.Errorf("writing the history %s: %w", path, err)
		}
		b.WriteString([]string{"[\n  ", ",\n  "}[min(i, 1)])
		b.Write(line)
	}
	if len(history) == 0 {
		b.WriteString("[")
	}
	b.WriteString("\n]\n")
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// Load reads a history that Save wrote.
func Load(path string) ([]Step, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var history []Step
	if err := json.Unmarshal(b, &history); err != nil {
		return nil, fmt.Errorf("reading the history %s: %w", path, err)
	}
	return history, nil
}
