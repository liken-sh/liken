package chordear

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/chordnet"
)

// lowSong is a piano that plays below middle C, with a bass and drums, from a phone that is quiet.
// Each chord lasts two seconds.
func lowSong(seconds int, roots ...int) []float32 {
	b := newBand(5)
	b.cents = 0
	hands, bass, drums := make([]float64, seconds*earRate), make([]float64, seconds*earRate), make([]float64, seconds*earRate)
	for at := 0; at < seconds; at += 2 {
		chord := roots[at/2%len(roots)]
		for _, strike := range []float64{0, 0.75, 1.5} {
			for _, step := range []int{0, 4 - chord/12, 7} {
				class := (chord + step) % 12
				note := 48 + float64(class)
				if class < 4 {
					note += 12
				}
				add(hands, b.partials(note, earRate, piano, 2.5, 0), int((float64(at)+strike)*earRate), 0.4)
			}
		}
		for eighth := range 8 {
			add(bass, b.pluck(float64(deep(chord%12)), earRate/4, 0.997, 0.4), at*earRate+eighth*earRate/4, 1)
		}
	}
	b.drums(drums, 0.5)
	sound := b.mix(hands, bass, make([]float64, len(hands)), drums)
	var power float64
	for _, value := range sound {
		power += float64(value * value)
	}
	scale := float32(0.005 / math.Sqrt(power/float64(len(sound))))
	for i := range sound {
		sound[i] *= scale
	}
	return sound
}

// shown is what a person reads each tenth of a second.
func shown(t *testing.T, sound []float32, net Net, late time.Duration) (names []string) {
	t.Helper()
	ear := listens(t, earRate)
	if net != nil {
		ear = listensWith(t, earRate, net)
	}
	for ; len(sound) >= earRate/10; sound = sound[earRate/10:] {
		ear.Hear(sound[:earRate/10])
		s := ear.state(late)
		name := "nothing"
		if s.Sounds {
			name = fmt.Sprint(s.Now.Chord.Name(), " ", s.Now.Sure)
		}
		names = append(names, name)
	}
	return names
}

func ownNet(t *testing.T) Net {
	t.Helper()
	model, err := chordnet.Own()
	if err != nil {
		t.Fatal(err)
	}
	return chordnet.New(model)
}

// waysToHear are the ways in which a person hears a song: at once, and after the splitter.
var waysToHear = map[string]struct {
	net  func(*testing.T) Net
	late time.Duration
	sure int // percent of the time, at least. A new chord isn't sure at once.
}{
	"at once":                {func(*testing.T) Net { return nil }, 0, 60},
	"later":                  {func(*testing.T) Net { return nil }, splitterLate, 95},
	"later, with our net":    {ownNet, splitterLate, 95},
	"much later, with a net": {ownNet, 7900 * time.Millisecond, 95},
}

// Chords below middle C are the most usual ones on a piano. Someone who plays along to them can
// never be left without a name.
func TestLowChordsHaveANameAllTheTime(t *testing.T) {
	t.Parallel()
	for name, way := range waysToHear {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			names := shown(t, lowSong(40, inG, inD, inE+minor, inC), way.net(t), way.late)
			for i, name := range names[120:] {
				if name == "nothing" {
					t.Fatalf("after %.1f s there's no chord", float64(i+121)/10)
				}
			}
			sure := map[string]int{}
			for _, name := range names[120:] {
				sure[name]++
			}
			if right := sure["G true"] + sure["D true"] + sure["Em true"] + sure["C true"]; right*100 < way.sure*len(names[120:]) {
				t.Errorf("it shows %v, want G, D, Em, and C, and sure of them", sure)
			}
		})
	}
}

// A phone at half of its volume plays the same song.
func TestTheLevelOfThePhoneChangesNoName(t *testing.T) {
	if testing.Short() {
		t.Skip("only numbers, which the race detector makes slow")
	}
	t.Parallel()
	sound := lowSong(30, inG, inD, inE+minor, inC)
	for name, way := range waysToHear {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want := shown(t, sound, way.net(t), way.late)
			for _, level := range []float64{20, 10, -6, -12, -20} {
				t.Run(fmt.Sprintf("%+.0fdB", level), func(t *testing.T) {
					t.Parallel()
					quieter := make([]float32, len(sound))
					for i, value := range sound {
						quieter[i] = value * float32(math.Pow(10, level/20))
					}
					var others int
					for i, name := range shown(t, quieter, way.net(t), way.late) {
						if name != want[i] {
							others++
						}
					}
					if others*50 > len(want) {
						t.Errorf("%d of %d tenths of a second show something else", others, len(want))
					}
				})
			}
		})
	}
}
