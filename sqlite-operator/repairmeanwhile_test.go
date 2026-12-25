package main

import (
	"slices"
	"testing"
	"time"
)

// meanwhile is what others can do while the agent repairs a file. The step of the
// repair waits for it a moment, and then both go on.
var meanwhile = map[string]func(*machine){
	"a write": func(m *machine) {
		// The program has the file open since before the repair.
		if _, err := m.program.trySet(writtenMeanwhile, 1); err == nil {
			m.committed.Store(true)
		}
	},
	"a mount": func(m *machine) { m.mount(0) },
	"a deleted DatabaseCopy": func(m *machine) {
		if object, exists := m.api.copies(m.w.t)[m.name]; exists {
			m.api.remove("databasecopies", object.Name)
		}
	},
	"a Database that goes and comes back": func(m *machine) {
		m.api.remove("databases", "progress")
		time.Sleep(50 * time.Millisecond)
		m.api.put("databases", aDatabase(firstSchema))
		// A node that is not durable gets its copy back when a pod needs it.
		for end := time.Now().Add(within); m.mount(0) != nil && time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
		}
	},
	"a new schema":            func(m *machine) { m.api.put("databases", aDatabase(nextSchema)) },
	"a node that is durable":  func(m *machine) { m.api.put("nodes", aNode(m.name, true)) },
	"an API server that ends": func(m *machine) { m.api.setAway(true); time.Sleep(100 * time.Millisecond); m.api.setAway(false) },
}

const writtenMeanwhile = "written-meanwhile"

// happens starts one of them.
func (m *machine) happens(name string) (wait func()) {
	done := make(chan struct{})
	m.others.Go(func() {
		defer close(done)
		meanwhile[name](m)
	})
	return func() {
		select {
		case <-done:
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// everyMeanwhile has each of them at the first use of each kind.
func (b *badDisk) everyMeanwhile() (all []diskFault) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var names []string
	for name := range meanwhile {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, u := range b.order {
		for _, name := range names {
			all = append(all, diskFault{name, u, 1})
		}
	}
	return all
}

// TestWhatHappensDuringARepair plays each of them at each step.
func TestWhatHappensDuringARepair(t *testing.T) {
	images := brokenCopies(t)
	for i, damage := range damages {
		t.Run(damage.name, func(t *testing.T) {
			m, disk := repairWorld(t, images[i].dir, damage.short)
			m.playsTheFaults(t)
			m.keepsTheEdits(t, nil, images[i].rows, damage.lacks)
			want := m.ids()
			m.stop()
			for n, f := range disk.everyMeanwhile() {
				if !playsNow(n, i) {
					continue
				}
				t.Run(f.String(), func(t *testing.T) {
					t.Parallel()
					m, disk := repairWorld(t, images[i].dir, damage.short, f)
					disk.happens = m.happens
					m.program = m.open()
					m.program.number("SELECT count(*) FROM plays")
					reached := m.playsTheFaults(t)
					m.others.Wait()
					m.keepsTheEdits(t, want, images[i].rows, damage.lacks)
					eventually(t, "the copy has its object", func() bool { _, exists := m.api.copies(t)[m.name]; return exists })
					if !reached {
						t.Skip("this repair did not have that step: how often the agent saves its notes differs from run to run")
					}
				})
			}
		})
	}
}
