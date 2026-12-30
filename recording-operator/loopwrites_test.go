package main

// Teaching a loop while the API server refuses what the page writes, or doesn't answer.

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// beginsToTeach presses L and plays the count-in. before is the loop that is there already.
func beginsToTeach(t *testing.T, before ...string) (r *room, run string) {
	r = newLoopRoom(t)
	if len(before) > 0 {
		r.api.edit(recordersKind, practiceKey, func(r object) {
			r["spec"].(object)["clock"].(object)["loop"] = object{"bars": asAny(before)}
		})
		wait(100 * time.Millisecond)
	}
	r.types("l")
	wait(100 * time.Millisecond)
	run = r.clock(t).StartAt
	r.clockSays(clockLineOf("running", run, 0))
	wait(2 * second)
	return r, run
}

func asAny(names []string) []any {
	var out []any
	for _, name := range names {
		out = append(out, name)
	}
	return out
}

func (r *room) playsBar(run string, bar int, name string) {
	r.clockSays(clockLineOf("running", run, bar))
	r.holds(name)
	wait(2 * second)
}

func (r *room) writesSoFar() int {
	r.network.mu.Lock()
	defer r.network.mu.Unlock()
	return len(r.network.writes)
}

// Every bar that somebody played is in the loop, also when the writes of the last ones failed.
func TestAWriteThatFailsLosesNoBar(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ fails, works func(r *room) }{
		"no answer": {func(r *room) { r.network.holdWrites(true) }, func(r *room) { r.network.holdWrites(false) }},
		"refused":   {func(r *room) { r.network.refuse(recordersKind) }, func(r *room) { r.network.refuse("") }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r, run := beginsToTeach(t)
				for bar, name := range []string{"Am", "F", "C", "G"} {
					if bar == 2 {
						c.fails(r)
					}
					r.playsBar(run, bar+1, name)
				}
				r.playsBar(run, 5, "")
				if page := r.picture(t).Page; loopLine(page.Loop) != ">Am|+F|C|G" {
					t.Errorf("while the writes fail, the page has %q", loopLine(page.Loop))
				}
				if says, want := r.picture(t).Message, "The loop isn't saved yet, and the screen tries again. "; !strings.HasPrefix(says, want) || strings.Contains(says, "Try again") {
					t.Errorf("while the writes fail, the page says %q, want %q and the reason", says, want)
				}
				c.works(r)
				wait(20 * second)
				got := r.clock(t).Loop
				if got == nil || strings.Join(got.Bars, "|") != "Am|F|C|G" || got.Learn != nil || got.Begins == nil || *got.Begins != (recording.LoopBegin{StartAt: run, Bar: 1}) {
					t.Errorf("the loop is %+v, want Am, F, C, and G from bar 1", got)
				}
				if says := r.picture(t).Message; says != "" {
					t.Errorf("the loop is saved, and the page says %q", says)
				}
			})
		})
	}
}

func TestARefusedLoopIsWrittenAgainAfterGrowingPauses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r, run := beginsToTeach(t)
		r.playsBar(run, 1, "Am")
		r.network.refuse(recordersKind)
		before := r.writesSoFar()
		for bar := 2; bar < 32; bar++ {
			r.playsBar(run, bar, "F")
		}
		if tries := r.writesSoFar() - before; tries < 3 || tries > 10 {
			t.Errorf("in a minute, the page wrote %d times", tries)
		}
	})
}

// Whoever wants out is out at once, and the Recorder follows when it can.
func TestSomebodyGivesUpWhileTheWritesAreRefused(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"esc", "j"} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r, run := beginsToTeach(t, "C", "G")
				r.network.refuse(recordersKind)
				r.playsBar(run, 1, "Am")
				r.types(key)
				for range 3 {
					wait(second)
					if loop := r.picture(t).Page.Loop; loop == nil || loop.Taught || len(loop.Bars) != 2 {
						t.Fatalf("after %s, the page has %q, want the old loop", key, loopLine(loop))
					}
				}
				r.network.refuse("")
				wait(40 * second)
				if got := r.clock(t).Loop; got == nil || got.Learn != nil || strings.Join(got.Bars, "|") != "C|G" {
					t.Errorf("the loop is %+v, want C and G", got)
				}
			})
		})
	}
}

// The API server is slow, and somebody presses L, esc, and L in one bar.
func TestSomebodyTeachesAgainBeforeTheRecorderKnows(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r, _ := beginsToTeach(t, "C", "G")
		r.network.holdWrites(true)
		r.types("esc")
		wait(second)
		r.types("l")
		wait(100 * time.Millisecond)
		if loop := r.picture(t).Page.Loop; loop == nil || !loop.Taught {
			t.Errorf("after the second L, the page has %q", loopLine(loop))
		}
		r.network.holdWrites(false)
	})
}

// failsAfterTeaching teaches Am, F, C, and G, and the last write fails.
func failsAfterTeaching(t *testing.T, fails func(r *room)) *room {
	r, run := beginsToTeach(t)
	for bar, name := range []string{"Am", "F", "C"} {
		r.playsBar(run, bar+1, name)
	}
	fails(r)
	r.playsBar(run, 4, "G")
	r.playsBar(run, 5, "")
	return r
}

func refusesLoops(r *room) { r.network.refuse(recordersKind) }

// The page tries to save the loop again, but never presses J again.
func TestAJThatIsRefusedBesideTheLoop(t *testing.T) {
	t.Parallel()
	for name, ready := range map[string]func(t *testing.T) *room{
		"the loop is refused": func(t *testing.T) *room { return failsAfterTeaching(t, refusesLoops) },
		"the loop gets no answer": func(t *testing.T) *room {
			return failsAfterTeaching(t, func(r *room) { r.network.holdWrites(true) })
		},
		"somebody teaches": func(t *testing.T) *room {
			r, run := beginsToTeach(t)
			r.playsBar(run, 1, "Am")
			refusesLoops(r)
			return r
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := ready(t)
				r.types("j")
				wait(20 * second)
				if says, want := r.picture(t).Message, "The clock didn't stop. Press J to try again. That didn't "; !strings.HasPrefix(says, want) {
					t.Errorf("after J, the page says %q, want %q and the reason", says, want)
				}
				r.network.refuse("")
				r.network.holdWrites(false)
				// A request that got no answer has to end first.
				wait(15 * second)
				r.types("j")
				wait(second)
				if clock := r.clock(t); clock.StartAt != "" || r.picture(t).Message != "" {
					t.Errorf("after another J, startAt is %q, and the page says %q", clock.StartAt, r.picture(t).Message)
				}
			})
		})
	}
}

// What somebody does to a loop that isn't saved yet is saved with it.
func TestAChangeOfALoopThatIsntSaved(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		keys []string
		want string
		off  bool
	}{
		"another chord": {[]string{"left", "d", "m", "enter"}, "Am|F|C|Dm", false},
		"off":           {[]string{"shift+l"}, "Am|F|C|G", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := failsAfterTeaching(t, refusesLoops)
				r.types(c.keys...)
				wait(200 * time.Millisecond)
				if loop := r.picture(t).Page.Loop; loop == nil || loop.Off != c.off {
					t.Errorf("before it is saved, the page has %+v", loop)
				}
				r.network.refuse("")
				wait(40 * second)
				if got := r.clock(t).Loop; strings.Join(got.Bars, "|") != c.want || got.Off != c.off || got.Learn != nil {
					t.Errorf("the loop is %+v, want %s", got, c.want)
				}
			})
		})
	}
}

// Whoever writes the bars with kubectl meanwhile did so later than the player.
func TestSomebodyElseWritesTheLoopThatIsntSaved(t *testing.T) {
	t.Parallel()
	for name, write := range map[string]func(loop object) object{
		"the bars": func(loop object) object { loop["bars"] = []any{"Dm", "E7"}; return loop },
		"all of it": func(object) object {
			return object{"bars": []any{"Dm", "E7"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := failsAfterTeaching(t, refusesLoops)
				r.api.edit(recordersKind, practiceKey, func(r object) {
					clock := r["spec"].(object)["clock"].(object)
					clock["loop"] = write(clock["loop"].(object))
				})
				wait(second)
				r.network.refuse("")
				wait(40 * second)
				if got := r.clock(t).Loop; strings.Join(got.Bars, "|") != "Dm|E7" || got.Learn != nil {
					t.Errorf("the loop is %+v, want Dm and E7", got)
				}
			})
		})
	}
}
