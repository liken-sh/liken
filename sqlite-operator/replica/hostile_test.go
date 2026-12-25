package replica_test

import (
	"math/rand/v2"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// Each answer has the right form and does not fit the question.
func TestACopyGivesUpOnAPeerWhoseAnswersMakeNoSense(t *testing.T) {
	for name, change := range map[string]func(replica.Body) replica.Body{
		"no branch": func(b replica.Body) replica.Body {
			if m, ok := b.(replica.TellLeaves); ok {
				return replica.TellLeaves{Request: m.Request}
			}
			return b
		},
		"another branch": func(b replica.Body) replica.Body {
			if m, ok := b.(replica.TellLeaves); ok {
				m.Branches[0].Branch++
			}
			return b
		},
		"no leaf": func(b replica.Body) replica.Body {
			if m, ok := b.(replica.TellVersions); ok {
				return replica.TellVersions{Request: m.Request}
			}
			return b
		},
		"another leaf": func(b replica.Body) replica.Body {
			if m, ok := b.(replica.TellVersions); ok {
				m.Leaves[0].Leaf++
			}
			return b
		},
		"more rows of a leaf that has none": func(b replica.Body) replica.Body {
			if m, ok := b.(replica.TellVersions); ok {
				m.Leaves = m.Leaves[:1]
				m.Leaves[0].More, m.Leaves[0].Listed = true, nil
				return m
			}
			return b
		},
		"an answer for no key": func(b replica.Body) replica.Body {
			if m, ok := b.(replica.TellRows); ok {
				return replica.TellRows{Request: m.Request}
			}
			return b
		},
		"an answer for more keys than were asked": func(b replica.Body) replica.Body {
			if m, ok := b.(replica.TellRows); ok {
				m.Answered = 1000
				return m
			}
			return b
		},
		"lost records of another day": func(b replica.Body) replica.Body {
			if m, ok := b.(replica.TellLost); ok {
				m.Day++
				return m
			}
			return b
		},
		"a lost record twice": func(b replica.Body) replica.Body {
			if m, ok := b.(replica.TellLost); ok {
				m.Records = append(m.Records, m.Records[0])
				return m
			}
			return b
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.write("b", 1, value(1))
			l.now++
			l.write("c", 1, value(2)) // so that b and c have a lost record
			l.take("b")(l.nodes["b"].copy.Disconnected(l.now, "a"))
			l.take("c")(l.nodes["c"].copy.Disconnected(l.now, "a"))
			l.wake("b")
			l.wake("c")
			l.deliver()
			l.nodes["a"].compared = nil

			l.compare("a", "b")
			hostile := func() {
				for len(l.sent) > 0 {
					l.sent[0].Body = change(l.sent[0].Body)
					l.deliverOne()
				}
			}
			hostile()
			if got := l.nodes["a"].compared; len(got) != 0 {
				t.Fatalf("got the comparisons %+v, want none", got)
			}

			l.tick(5_000)
			l.deliver()
			l.want(1, 2, "a")
			if got := l.nodes["a"].compared; len(got) == 0 || !got[0].Complete {
				t.Errorf("got the comparisons %+v after true answers, want a complete one", got)
			}
		})
	}
}

// A byte that changes on the way can make a message that decodes. TLS finds
// that on a real link, but no such message may stop a copy, and the copies
// still have to agree afterwards.
func TestDamagedMessagesDoNoLastingHarm(t *testing.T) {
	for seed := range uint64(300) {
		random := rand.New(rand.NewPCG(seed, 0))
		l := newLab(t, "a", "b")
		for range 60 {
			l.now++
			name := l.names[random.IntN(2)]
			l.write(name, random.Int64N(5), value(random.Int64()))
			l.wake(name)
			for len(l.sent) > 0 && random.IntN(4) > 0 {
				l.damageOne(random)
			}
			if random.IntN(5) == 0 {
				l.tick(31_000)
			}
		}
		for range 4 {
			l.tick(31_000)
			l.connectAll()
			l.deliver()
		}
		if a, b := l.nodes["a"].copy.Root(), l.nodes["b"].copy.Root(); a != b {
			t.Fatalf("seed %d: the copies differ: %x and %x", seed, a, b)
		}
	}
}

// damageOne delivers a message after one byte of it changed, or drops the
// link when it does not decode.
func (l *lab) damageOne(random *rand.Rand) {
	s := l.sent[0]
	l.sent = l.sent[1:]
	b := s.Encode()
	if random.IntN(3) == 0 {
		b[random.IntN(len(b))] ^= 1 << random.IntN(8)
	}
	m, err := replica.Decode(b)
	if err != nil {
		l.take(s.to)(l.nodes[s.to].copy.Connected(l.now, s.from))
		return
	}
	out, err := l.nodes[s.to].copy.Receive(l.now, s.from, m)
	if err == replica.ErrProtocol {
		return
	}
	l.take(s.to)(out, err)
}
