package main

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/resourceslice"
)

// The kinds that only a program needs. The operator's ClusterRole can be older
// than its pod, and a person can take a permission away.
var programKinds = []struct {
	name        string
	collections []string
}{
	{"the MidiClocks", []string{clocksPath}},
	{"the Sequencers", []string{sequencersIn}},
	{"what a program is made of", []string{podsIn, claimsPath, resourceslice.Path}},
	{"the Synthesizers", []string{synthesizersPath}},
	{"all of them", []string{clocksPath, sequencersIn, podsIn, claimsPath, resourceslice.Path, synthesizersPath}},
}

func (w *world) forbidAll(collections []string, forbidden bool) {
	for _, collection := range collections {
		w.api.forbid(collection, forbidden)
	}
}

// endWatches closes every connection, so each watch starts again.
func (w *world) endWatches() {
	w.api.server.SetDown(true)
	w.api.server.SetDown(false)
}

func waitFor(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func TestAConnectionIsMadeWithoutThePermissionToReadThePrograms(t *testing.T) {
	for _, c := range programKinds {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.forbidAll(c.collections, true)
				w.declare("keys-to-synth", keysSelector, synthSelector)
				w.startMatcher(t)
				w.startNode(t, stage, w.router)
				waitFor(10 * time.Second)
				w.expectConnected(t, keysToSynth)
				w.expectCondition(t, "keys-to-synth", conditions.True, reasonPortsConnected)
			})
		})
	}
}

// A role can have the verb list and not the verb watch.
func TestAConnectionIsMadeWithoutThePermissionToWatchTheClocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.unwatched[clocksPath] = true
		w.declare("keys-to-synth", keysSelector, synthSelector)
		w.startMatcher(t)
		w.startNode(t, stage, w.router)
		waitFor(10 * time.Second)
		w.expectConnected(t, keysToSynth)
	})
}

func TestConnectionsChangeAfterThePermissionToReadTheProgramsIsGone(t *testing.T) {
	for _, c := range programKinds {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := playing(t)
				w.forbidAll(c.collections, true)
				w.endWatches()
				waitFor(2 * time.Minute)
				w.expectConnected(t, keysToSynth)
				w.api.remove(connectionsPath, "keys-to-synth")
				settle()
				w.expectConnected(t)
				w.declare("keys-to-synth", keysSelector, synthSelector)
				settle()
				w.expectConnected(t, keysToSynth)
				w.expectCondition(t, "keys-to-synth", conditions.True, reasonPortsConnected)
			})
		})
	}
}

// Nothing that the operator can't read is gone. The program plays, and its
// ports, its pod, and its claim stay, whether the operator runs on or starts
// again.
func TestAProgramPlaysOnWhileTheOperatorCannotReadIt(t *testing.T) {
	for _, c := range programKinds {
		for _, restart := range []bool{false, true} {
			name := c.name + " while it runs"
			if restart {
				name = c.name + " after a restart"
			}
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newWorld(t)
					w.router.addCables(t, 5, 4)
					w.router.addCables(t, 7, 4)
					w.api.put(clocksPath, "band", midiClock{Metadata: metadata{Name: "band"}})
					w.declareRack(nil)
					w.api.put(sequencersIn, "drums", sequencerObject{
						Metadata: metadata{Name: "drums", Namespace: "studio"},
						Spec:     sequencerSpec{Image: "drums:1", Clock: "band", Plays: plays{Synthesizer: rack, Channel: 10}},
					})
					w.declare("keys-to-synth", keysSelector, synthSelector)
					stopMatcher, stopNode := w.startMatcher(t), w.startNode(t, stage, w.router)
					settle()
					w.runPod(t, "drums")
					w.startEngine(t)
					settle()
					connected, ports, pods, claims, devices := w.router.connected(), w.api.names(portsPath), w.api.names(podsIn), w.api.names(claimsPath), len(w.devices(t))
					status := w.sequencer(t).Status
					w.router.take()

					w.forbidAll(c.collections, true)
					if restart {
						stopNode()
						stopMatcher()
						w.startMatcher(t)
						w.startNode(t, stage, w.router)
					} else {
						w.endWatches()
					}
					waitFor(5 * time.Minute)
					same := func(when string) {
						expectSame(t, when+", the connections", w.router.connected(), connected)
						expectSame(t, when+", the ports", w.api.names(portsPath), ports)
						expectSame(t, when+", the pods", w.api.names(podsIn), pods)
						expectSame(t, when+", the claims", w.api.names(claimsPath), claims)
						if got := w.sequencer(t).Status; !reflect.DeepEqual(got, status) {
							t.Errorf("%s, the status of the Sequencer is %+v, want %+v", when, got, status)
						}
						if got := len(w.devices(t)); got != devices {
							t.Errorf("%s, the slice has %d devices, want %d", when, got, devices)
						}
						for _, did := range w.router.take() {
							if did != "send c9 00 36:0" {
								t.Errorf("%s, the operator did %q, want nothing", when, did)
							}
						}
					}
					same("without the permission")

					w.forbidAll(c.collections, false)
					waitFor(2 * time.Minute)
					same("with the permission")
					w.expectReady(t, conditions.True, reasonCablesConnected)
				})
			})
		}
	}
}

// The headers of a streaming list come before its objects.
func TestTheEndOfARefusalStartsAPassWithTheObjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.listTakes = 700 * time.Millisecond
		sequencer := drums()
		sequencer.Status = sequencerStatus{}
		w.api.put(sequencersIn, "drums", sequencer)
		w.api.forbid(synthesizersPath, true)
		w.startNode(t, stage, w.router)
		w.startMatcher(t)
		waitFor(5 * time.Minute)
		w.api.forbid(synthesizersPath, false)
		waitFor(5 * time.Minute)
		if pods := w.api.names(podsIn); !slices.Contains(pods, "drums") {
			t.Errorf("the pods are %q, want the one of the Sequencer", pods)
		}
	})
}

func TestThePortOfAClockThatWasDeletedDuringARefusalGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.listTakes = 700 * time.Millisecond
		stop := w.startNode(t, stage, w.router)
		waitFor(10 * time.Second)
		stop()
		w.api.forbid(clocksPath, true)
		w.startNode(t, stage, w.router)
		waitFor(5 * time.Minute)
		if ports := w.api.names(portsPath); !slices.Contains(ports, bandPort) {
			t.Errorf("the ports are %q, want the one of the clock while nobody can read it", ports)
		}
		w.api.remove(clocksPath, "band")
		w.api.forbid(clocksPath, false)
		waitFor(5 * time.Minute)
		if ports := w.api.names(portsPath); slices.Contains(ports, bandPort) {
			t.Errorf("the ports are %q, want none of the deleted clock", ports)
		}
	})
}

// The status of a clock takes a while to write, and the Synthesizers can be
// read again before the pass comes to the Sequencers.
func TestASequencerStaysReadyWhenItsSynthesizerIsReadDuringAPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		w.runPod(t, "drums")
		w.expectReady(t, conditions.True, reasonCablesConnected)
		w.api.forbid(synthesizersPath, true)
		w.endWatches()
		waitFor(20 * time.Second)
		w.api.statusTakes = 5 * time.Second
		w.api.forbid(synthesizersPath, false)
		for range 60 {
			w.edit(clocksPath, "band", func(object map[string]any) {
				meta(object)["generation"] = meta(object)["generation"].(float64) + 1
			})
			waitFor(3 * time.Second)
			w.expectReady(t, conditions.True, reasonCablesConnected)
		}
	})
}

// The watch logs the refusal. A pass that reads the clocks anyway fails too, and
// repeats every matcherRetry.
func TestAPassReadsNoClocksWithoutThePermission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.forbid(clocksPath, true)
		var lines []string
		stop := w.start(t, func(ctx context.Context, client *apiclient.Client, watcher dynamic.Interface) {
			recorder := events.New(ctx, client, component, events.Options{Instance: "midi-operator-0", Log: io.Discard})
			newMatcher(client, recorder, "midi-operator-0", "studio", func(line string) { lines = append(lines, line) }).run(ctx, watcher)
		})
		waitFor(time.Hour)
		stop()
		if len(lines) != 0 {
			t.Errorf("the hour logged %d lines, want none: %q", len(lines), lines[0])
		}
	})
}

// The clock runs through a restart of the operator, which learns later that it
// ran.
func TestAClockRunsOnWhenItCanBeReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		stop := w.startNode(t, stage, w.router)
		w.follow(t, "click")
		e := w.startEngine(t)
		e.play(2)
		stop()
		w.api.forbid(clocksPath, true)
		w.router.take()
		writes := w.api.writeCount()
		playing := make(chan struct{})
		go func() {
			defer close(playing)
			for range 10000 {
				w.router.ticks <- tickOf(e.at)
				time.Sleep(time.Minute / 120 / ticksPerNote)
			}
		}()
		w.startNode(t, stage, w.router)
		waitFor(20 * time.Second)
		w.api.forbid(clocksPath, false)
		<-playing
		w.expectDone(t)
		if got := w.clock(t); !got.Running || w.api.writeCount() != writes {
			t.Errorf("the status is %+v after %d writes, want a clock that runs and none", got, w.api.writeCount()-writes)
		}
	})
}

// The clock falls silent while the operator can't read it. The store has an old
// version of it then, which the matcher can have replaced.
func TestNoStatusIsWrittenForAClockThatCannotBeRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.startNode(t, stage, w.router)
		w.follow(t, "click")
		e := w.startEngine(t)
		e.play(1)
		w.api.forbid(clocksPath, true)
		w.endWatches()
		e.play(4)
		tries := w.api.statusTries(clockPath("band"))
		waitFor(time.Minute)
		if got := w.api.statusTries(clockPath("band")) - tries; got != 0 {
			t.Errorf("the operator tried to write the status %d times, want none", got)
		}
	})
}

// The MidiPort of the drums is gone, so nothing says that they aren't muted.
func TestAProgramIsNotMutedWhenNobodyKnows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.put(sequencersIn, "drums", drums())
		stop := w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice))
		w.expectConnected(t, drumsToSynth)
		stop()
		w.api.forbid(sequencersIn, true)
		w.api.remove(portsPath, drumsPort)
		w.startNode(t, stage, w.router)
		waitFor(time.Minute)
		w.expectConnected(t, drumsToSynth)
	})
}

func TestAContainerThatRestartedBeforeARefusalIsNotSilencedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.put(sequencersIn, "drums", drums())
		stop := w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice))
		w.setRestarts(2)
		stop()
		w.api.forbid(sequencersIn, true)
		w.startNode(t, stage, w.router)
		waitFor(time.Minute)
		w.router.take()
		w.api.forbid(sequencersIn, false)
		waitFor(2 * time.Minute)
		w.expectDone(t, shuffle)
	})
}

// A person mutes or unmutes the drums, and the node's pod starts again before the
// status of the MidiPort is written.
func TestARestartKeepsAMuteThatNoStatusHas(t *testing.T) {
	for muted, want := range map[bool][]string{true: nil, false: {drumsToSynth}} {
		t.Run(fmt.Sprintf("muted: %t", muted), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := band(t)
				sequencer := drums()
				sequencer.Spec.Muted = !muted
				w.api.put(sequencersIn, "drums", sequencer)
				stop := w.startNode(t, stage, w.router)
				w.mustPrepare(t, w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice))
				w.api.forbid(sequencersIn, true)
				w.api.statusTakes = time.Second
				w.setMutedWithin(t, muted)
				w.expectConnected(t, want...)
				stop()
				w.router.take()
				w.startNode(t, stage, w.router)
				waitFor(time.Minute)
				w.expectConnected(t, want...)
			})
		})
	}
}

// The release 2026.12.30-005 wrote no mute to the file of a claim.
func TestAMuteStaysWithTheFileOfAnEarlierRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.put(sequencersIn, "drums", drums())
		stop := w.startNode(t, stage, w.router)
		claim := w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice)
		w.mustPrepare(t, claim)
		w.setMuted(t, true)
		stop()
		holds, err := readHolds(w.router.cdi())
		must(t, err)
		for i := range holds[claim.Uid] {
			holds[claim.Uid][i].Muted = nil
		}
		must(t, writeHolds(w.router.cdi(), claim.Uid, holds[claim.Uid]))
		w.api.forbid(sequencersIn, true)
		w.startNode(t, stage, w.router)
		waitFor(time.Minute)
		w.expectConnected(t)
	})
}

// A role can have the verb list and not the verb watch. The list says that an
// object is gone, and the refusal of a watch doesn't.
func TestThePortOfAProgramGoesWithoutThePermissionToWatch(t *testing.T) {
	for _, c := range []struct{ collection, name, port string }{
		{clocksPath, "band", bandPort}, {sequencersIn, "drums", drumsPort},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := band(t)
				w.api.put(sequencersIn, "drums", drums())
				stop := w.startNode(t, stage, w.router)
				settle()
				stop()
				ports := w.api.names(portsPath)
				w.api.unwatched[c.collection] = true
				w.startNode(t, stage, w.router)
				waitFor(5 * time.Minute)
				expectSame(t, "the ports while the object exists", w.api.names(portsPath), ports)
				w.api.remove(c.collection, c.name)
				waitFor(2 * time.Minute)
				if ports := w.api.names(portsPath); slices.Contains(ports, c.port) {
					t.Errorf("the ports are %q, want none of the deleted %s", ports, c.name)
				}
			})
		})
	}
}
