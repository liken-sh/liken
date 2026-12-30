package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// shown says in one line what the page has: the rows of the layers with their
// digits, > before the selected one, and the place.
func (e *evening) shown() string {
	page, _ := e.p.draw(e.f)
	var rows []string
	for _, row := range page.Rows {
		text := strings.TrimSpace(row.Cap + " " + row.Name)
		if row.Lit {
			text = ">" + text
		}
		if row.Deleted {
			text += " deleted"
		}
		rows = append(rows, text)
	}
	return strings.Join(rows, ", ")
}

func TestTheRowOfADeletedLayer(t *testing.T) {
	t.Parallel()
	const deleted = "C click, 1 guitar, >bass deleted, 3 vocal, new layer"
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"until the next key", func(*evening) {}, deleted},
		{"after a while", func(e *evening) { e.wait(time.Minute) }, deleted},
		{"back again", func(e *evening) { e.key("delete") }, "C click, 1 guitar, >2 bass, 3 vocal, new layer"},
		{"and deleted once more", func(e *evening) { e.key("delete", "delete") }, deleted},
		{"with the help", func(e *evening) { e.key("/", "/") }, deleted},
		{"back from the help", func(e *evening) { e.key("/", "delete") }, "C click, 1 guitar, >2 bass, 3 vocal, new layer"},
		{"an arrow up", func(e *evening) { e.key("up") }, "C click, >1 guitar, 2 vocal, new layer"},
		{"an arrow down", func(e *evening) { e.key("down") }, "C click, 1 guitar, >2 vocal, new layer"},
		{"another key", func(e *evening) { e.key("right") }, "C click, 1 guitar, >2 vocal, new layer"},
		{"the next one too", func(e *evening) { e.key("right", "delete", "right") }, "C click, >1 guitar, new layer"},
		{"every one of them", func(e *evening) { e.key("right", "delete", "right", "delete", "down") }, ">C click, new layer"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar", "bass", "vocal"))
			e.key("up", "delete")
			c.do(e)
			if got := e.shown(); got != c.want {
				t.Errorf("the page has\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// The other rows still show the numbers from before, so a digit means those.
func TestADigitAfterADeletedLayer(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar", "bass", "vocal"))
	e.key("up", "delete", "2")
	if layers := e.song().Spec.Layers; layers[1].Muted || layers[2].Muted {
		t.Errorf("the digit of the deleted layer mutes something: %+v", layers)
	}
	e.key("delete", "delete", "3")
	if layers := e.song().Spec.Layers; layers[1].Muted || !layers[2].Muted {
		t.Errorf("the layers are %+v, want the third one muted", layers)
	}
}

// deletedOne is a song whose longest layer, bass, is deleted. It is in solo.
func deletedOne() recording.Song {
	song := withChorus("guitar", "bass")
	song.Spec.Takes[0].Frames = new(int64(30 * songRate))
	song.Spec.Layers[1].Deleted, song.Spec.Layers[1].Soloed = true, true
	return song
}

func deletedAll() recording.Song {
	song := withChorus("guitar")
	song.Spec.Click.BeatsPerMinute, song.Spec.Layers[0].Deleted = 120, true
	return song
}

func TestADeletedLayerDoesNotCount(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		song recording.Song
		got  func(e *evening) any
		want any
	}{
		{"its sound", deletedOne(), func(e *evening) any { return len(e.load.Layers) }, 1},
		{"its solo", deletedOne(), func(e *evening) any { return e.mix.Layers["l1"] > 0 }, true},
		{"its length", deletedOne(), func(e *evening) any { return e.p.song.view().Length() }, int64(30 * songRate)},
		{"its row", deletedOne(), func(e *evening) any { return e.shown() }, "C click, >1 guitar, new layer"},
		{"its name", deletedOne(), func(e *evening) any { return layerName(e.p.song.view(), "bass", "") }, "bass"},
		{"its id", deletedOne(), func(e *evening) any {
			e.key("space")
			e.until(0)
			return e.p.song.run.layer
		}, "l3"},
		{"no layer", deletedAll(), func(e *evening) any { return e.shown() }, ">C click, new layer"},
		{"no layer and its end", deletedAll(), func(e *evening) any { return e.p.song.view().Length() }, int64(0)},
		{"no layer in the list", deletedAll(), func(e *evening) any {
			e.key("esc", "enter")
			page, _ := e.p.draw(e.f)
			return page.Rows[1].Note
		}, "no layers"},
		{"no layer and its name", deletedAll(), func(e *evening) any {
			page, _ := e.p.draw(e.f)
			return page.Header.Fact
		}, "Harbor Lights, 21 December"},
		{"no layer and its tempo", deletedAll(), func(e *evening) any {
			page, _ := e.p.draw(e.f)
			return strings.Join(page.Rows[0].Print, ", ")
		}, "120 bpm, 4/4"},
		{"no layer and the tempo of the next one", deletedAll(), func(e *evening) any {
			e.key("space")
			e.until(0)
			e.plays(5*time.Second, "bass")
			e.key("space")
			e.wait(time.Second)
			return e.song().Spec.Grid.BeatsPerMinute
		}, 120.},
		{"the file of a session", deletedOne(), func(e *evening) any {
			held := songInSession(e.p.song.view(), "earlier-uid")
			return len(held.Takes)
		}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.got(opened(t, c.song)); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestThePlaceAfterADeletedLayer(t *testing.T) {
	t.Parallel()
	song := withChorus("guitar", "bass")
	song.Spec.Takes[0].Frames = new(int64(30 * songRate))
	e := opened(t, song)
	e.key("shift+right", "shift+right", "delete")
	if got := float64(e.p.song.place) / songRate; got != 30 {
		t.Errorf("the next take begins at %v, want the end of the guitar", got)
	}
	e.key("delete")
	if got := float64(e.p.song.place) / songRate; got != 47.4 {
		t.Errorf("the next take begins at %v, want where it was", got)
	}
}

// kubectl changes the Song while its page is open.
func (e *evening) kubectl(edit songEdit) {
	next := copyOf(e.f.songs[0])
	edit(&next.Spec)
	next.Metadata.Generation++
	e.f.songs = []recording.Song{*next}
	e.step()
}

func TestKubectlDeletesALayerAndBringsItBack(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar", "bass", "vocal"))
	e.kubectl(deleteLayer("l3", true))
	if got, want := e.shown(), "C click, 1 guitar, >2 bass, new layer"; got != want {
		t.Errorf("the page has %s, want %s", got, want)
	}
	e.key("delete")
	e.kubectl(deleteLayer("l2", false))
	if got, want := e.shown(), "C click, 1 guitar, >2 bass, new layer"; got != want {
		t.Errorf("the page has %s, want %s", got, want)
	}
	e.kubectl(deleteLayer("l3", false))
	if got, want := e.shown(), "C click, 1 guitar, >2 bass, 3 vocal, new layer"; got != want {
		t.Errorf("the page has %s, want %s", got, want)
	}
}

// kubectl deletes the layer in the middle of its next take, or of its first one.
func TestATakeBringsItsLayerBack(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, key, input, layer string
	}{
		{"a new take", "backspace", "guitar", "l1"},
		{"a new layer", "space", "bass", "l2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar"))
			e.key(c.key)
			e.until(0)
			e.loud[c.input] = -20
			e.wait(3 * time.Second)
			e.kubectl(deleteLayer(c.layer, true))
			e.wait(2 * time.Second)
			if e.p.song.run == nil {
				t.Fatal("the take ended")
			}
			e.key("space")
			e.wait(time.Second)
			song := e.song()
			layer := layerIn(&song, c.layer)
			if layer.Deleted || song.Take(layer.Take).Frames == nil || layer.Take == "t1" {
				t.Errorf("the layer is %+v, want it back with the new take", layer)
			}
		})
	}
}

// The API server doesn't take the change, so the layer is there again.
func TestADeletionThatDidNotGoThrough(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar", "bass"))
	e.refusing = true
	e.key("delete")
	e.wait(time.Second)
	if got, want := e.shown(), "C click, 1 guitar, >2 bass, new layer"; got != want || e.p.complaint == "" {
		t.Errorf("the page has %s and says %q, want %s and why", got, e.p.complaint, want)
	}
}

// The API server doesn't bring the layer back. Its row stays selected, because
// somebody who tries again would otherwise delete the next layer.
func TestALayerThatDidNotComeBack(t *testing.T) {
	t.Parallel()
	const deleted = "C click, 1 guitar, >bass deleted, 3 vocal, new layer"
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"until the next key", func(*evening) {}, deleted},
		{"another try", func(e *evening) { e.key("delete") }, "C click, 1 guitar, >2 bass, 3 vocal, new layer"},
		{"a try that fails too", func(e *evening) {
			e.refusing = true
			e.key("delete")
			e.wait(6 * time.Second)
		}, deleted},
		{"another key", func(e *evening) { e.key("right") }, "C click, 1 guitar, >2 vocal, new layer"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar", "bass", "vocal"))
			e.key("up", "delete")
			e.wait(time.Second)
			e.refusing = true
			e.key("delete")
			e.wait(6 * time.Second)
			if e.p.complaint == "" {
				t.Error("the page doesn't say that it failed")
			}
			e.refusing = false
			c.do(e)
			e.wait(time.Second)
			if got := e.shown(); got != c.want {
				t.Errorf("the page has\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// What somebody does while the API server hasn't answered yet.
func TestAKeyBeforeALayerDidNotComeBack(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"on the same layer", func(e *evening) { e.key("right") }, "C click, 1 guitar, >bass deleted, 3 vocal, new layer"},
		{"on another layer", func(e *evening) { e.key("up") }, "C click, >1 guitar, 2 vocal, new layer"},
		{"another layer deleted", func(e *evening) { e.key("up", "delete") }, "C click, >guitar deleted, 2 vocal, new layer"},
		{"the same layer deleted", func(e *evening) { e.key("delete") }, "C click, 1 guitar, >bass deleted, 3 vocal, new layer"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar", "bass", "vocal"))
			e.key("up", "delete")
			e.wait(time.Second)
			e.refusing, e.holding = true, true
			e.key("delete")
			c.do(e)
			e.holding = false
			for _, late := range e.held {
				e.carry(e.p.answer(e.f, e.land(late)))
			}
			e.wait(time.Second)
			if got := e.shown(); got != c.want {
				t.Errorf("the page has\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// The layer came back, so a later deletion with kubectl is an ordinary one.
func TestKubectlDeletesALayerThatCameBack(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar", "bass", "vocal"))
	e.key("up", "delete", "delete")
	e.wait(time.Second)
	e.kubectl(deleteLayer("l2", true))
	if got, want := e.shown(), "C click, 1 guitar, >2 vocal, new layer"; got != want {
		t.Errorf("the page has %s, want %s", got, want)
	}
}

func TestADeletedLayerComesBackTheSame(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		r.takeOf(t, "space", 4*second, "vocal")
		r.key("s")
		r.goOn(second)
		before := marshaled(t, r.songs(t)[0].Spec)
		r.key("delete")
		r.goOn(second)
		if layer := r.songs(t)[0].Spec.Layers[1]; !layer.Deleted || len(r.recorders.player.song.Layers) != 1 {
			t.Errorf("the layer is %+v and the player has %+v, want it gone", layer, r.recorders.player.song.Layers)
		}
		r.key("esc", "esc")
		r.goOn(2 * second)
		r.endControl()
		r.startControl(t)
		r.goOn(2 * second)
		r.api.edit(songsKind, namespace+"/"+r.songs(t)[0].Metadata.Name, func(o object) {
			o["spec"].(object)["layers"].([]any)[1].(object)["deleted"] = false
		})
		r.key("enter", "enter")
		r.goOn(second)
		if after := marshaled(t, r.songs(t)[0].Spec); after != before {
			t.Errorf("the song is\n%s\nwant\n%s", after, before)
		}
		if got := len(r.recorders.player.song.Layers); got != 2 {
			t.Errorf("the player has %d layers, want 2", got)
		}
		r.expectNothingLost(t)
	})
}

// The only layer goes while somebody listens to it.
func TestTheLastLayerGoesWhileItPlays(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar"))
	e.key("c", "enter")
	e.until(5)
	e.key("delete")
	e.wait(time.Minute)
	if got, want := e.shown(), "C click, >guitar deleted, new layer"; got != want {
		t.Errorf("the page has %s, want %s", got, want)
	}
	e.key("delete")
	e.wait(time.Second)
	if got := len(e.load.Layers); got != 1 {
		t.Errorf("the player has %d layers, want 1", got)
	}
}

// The API server still has no answer about the take when somebody names its layer
// and deletes it.
func TestALayerIsNamedAndDeletedBeforeItsTakeIsWritten(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar"))
	e.key("space")
	e.until(0)
	e.plays(3*time.Second, "bass")
	e.holding = true
	e.key("space")
	e.wait(time.Second)
	e.key("n")
	e.types("low")
	e.key("enter", "delete")
	e.holding = false
	for _, late := range e.held {
		e.carry(e.p.answer(e.f, e.land(late)))
	}
	e.wait(time.Second)
	song := e.song()
	if layer := song.Spec.Layers[1]; layer.Name != "low" || !layer.Deleted || song.Take(layer.Take) == nil {
		t.Errorf("the layer is %+v, want it deleted with its name and its take", layer)
	}
}

// A song keeps its grid when its last layer goes, and one that never had a grid is
// free again.
func TestASongWithoutAGridHasBarsOnceItsLayersAreDeleted(t *testing.T) {
	t.Parallel()
	// Its layers were played without a click, so it has a click and no grid.
	song := withChorus("guitar")
	song.Spec.Grid = nil
	e := opened(t, song)
	if _, has := e.p.song.view().Bars(); has {
		t.Fatal("a layer without a tempo has bars")
	}
	e.key("delete")
	e.wait(time.Second)
	if _, has := e.p.song.view().Bars(); !has {
		t.Error("a song whose layers are all deleted has no bars")
	}
	e.key("down", "enter")
	if e.p.song.run == nil {
		t.Error("the click of a song without layers can't be heard")
	}
}
