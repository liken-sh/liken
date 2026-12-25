package replica_test

import (
	"fmt"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// BenchmarkLosses merges a message of rows that all lose, while programs wait. The
// row that is here saw nothing of them, and each one was built on more edits of
// this copy than its history can name.
func BenchmarkLosses(b *testing.B) {
	for _, waits := range []int{0, 1, 100, 10_000} {
		for _, rows := range []int{1, 1000} {
			b.Run(fmt.Sprintf("%d rows, %d waits", rows, waits), func(b *testing.B) {
				t := &testing.T{}
				l := newLab(t, "a", "b", "c")
				for id := range rows {
					l.write("a", int64(id), value(1))
				}
				l.wake("a")
				st := l.state("a")
				l.cut("a", "b", "c")
				for i := range waits {
					l.take("a")(l.nodes["a"].copy.Wait(l.now, uint64(i+1), st.Site, 0, st.Seq))
				}
				l.take("a")(l.nodes["a"].copy.Connected(l.now, "b"))
				l.take("b")(l.nodes["b"].copy.Connected(l.now, "a"))
				var hello replica.Message
				for _, s := range l.sent {
					if s.from == "b" && s.to == "a" && is[replica.Hello](s) {
						hello = s.Message
					}
				}
				l.take("a")(l.nodes["a"].copy.Receive(l.now, "b", hello))
				n := int64(0)
				for b.Loop() {
					n++
					push := replica.Push{Chunk: uint64(n)}
					for id := range rows {
						v := replica.Version{Stamp: replica.Stamp{At: n, Site: 77, N: n + 100}, From: n + 100}
						for i := range int64(replica.MaxPast) {
							v.Past = append(v.Past, replica.Run{Site: []int64{77, st.Site}[i%2], From: 10 + i, Through: 10 + i})
						}
						push.Rows = append(push.Rows, replica.Row{Key: play(int64(id)), Version: v})
					}
					m := hello
					m.Body = push
					out, err := l.nodes["a"].copy.Receive(l.now, "b", m)
					if err != nil || len(out.Sends) == 0 {
						b.Fatalf("%d: %+v, %v", n, out, err)
					}
				}
			})
		}
	}
}
