package store

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// pair is some copies on real files, with their agents and a program each. All
// messages go through their encoding.
type pair struct {
	t     *testing.T
	now   int64
	names []string
	n     map[string]*side
	sent  []replica.Send
	from  []string
	bad   map[string]int // the errors of Decode
	// failed has the agents that stopped, each with its error.
	failed map[string]error
	count  int
}

type side struct {
	dir      string
	store    *Store
	program  *sqlite3.Conn
	copy     *replica.Copy
	life     uint64
	alerts   map[replica.AlertKind]int
	answers  []replica.Answer
	compared []replica.Compared
}

var digits = regexp.MustCompile(`[0-9]+`)

const pairSchema = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT NOT NULL DEFAULT '');`

func newPair(t *testing.T, names ...string) *pair {
	p := &pair{t: t, now: 1_800_000_000_000, names: names, n: map[string]*side{}, bad: map[string]int{}, failed: map[string]error{}}
	for _, name := range names {
		p.n[name] = &side{dir: t.TempDir(), alerts: map[replica.AlertKind]int{}}
		p.start(name, "boot")
	}
	p.link()
	return p
}

func (p *pair) must(err error) {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p *pair) start(name, boot string) {
	p.t.Helper()
	p.must(p.open(name, boot))
}

// restart ends the agent and the program, and starts them on the same file.
func (p *pair) restart(name, boot string) error {
	p.t.Helper()
	p.stop(name)
	return p.again(name, boot)
}

// stop ends the agent and the program.
func (p *pair) stop(name string) {
	p.t.Helper()
	s := p.n[name]
	s.program.Close()
	p.must(s.store.Close())
}

// again starts them.
func (p *pair) again(name, boot string) error {
	p.t.Helper()
	delete(p.failed, name)
	if err := p.open(name, boot); err != nil {
		return err
	}
	p.link()
	return nil
}

func (p *pair) close() {
	for _, s := range p.n {
		s.program.Close()
		s.store.Close()
	}
}

func (p *pair) open(name, boot string) error {
	p.t.Helper()
	s := p.n[name]
	store, err := Open(p.t.Context(), Options{Dir: s.dir, Schema: readSchema(p.t, pairSchema), BootID: boot})
	if err != nil {
		return err
	}
	s.store = store
	s.program, err = openProgram(s.dir + "/" + FileName)
	p.must(err)
	p.must(s.program.CreateFunction("julianday", 1, sqlite3.INNOCUOUS, func(ctx sqlite3.Context, _ ...sqlite3.Value) {
		ctx.ResultFloat(2440587.5 + float64(p.now)/86400000)
	}))
	program := s.program
	p.t.Cleanup(func() { program.Close(); store.Close() })
	p.agent(name)
	return p.failed[name]
}

// agent starts the logic again on the open store.
func (p *pair) agent(name string) {
	p.t.Helper()
	s := p.n[name]
	s.life++
	var err error
	s.copy, err = replica.Open(s.store, s.life<<32+uint64(name[0]), replica.Config{Copies: 2, Durable: true, NewSite: NewSite})
	if err != nil {
		p.failed[name] = err
		return
	}
	var peers []replica.Peer
	for _, o := range p.names {
		if o != name {
			peers = append(peers, replica.Peer{Name: o, Durable: true})
		}
	}
	p.take(name)(s.copy.SetPeers(p.now, peers))
}

func (p *pair) take(name string) func(replica.Output, error) {
	return func(out replica.Output, err error) {
		p.t.Helper()
		if err != nil {
			p.failed[name] = err
			return
		}
		s := p.n[name]
		for _, m := range out.Sends {
			p.sent, p.from = append(p.sent, m), append(p.from, name)
		}
		for _, a := range out.Alerts {
			s.alerts[a.Kind]++
		}
		s.answers = append(s.answers, out.Answers...)
		s.compared = append(s.compared, out.Compared...)
	}
}

func (p *pair) link() {
	for _, a := range p.names {
		for _, b := range p.names {
			if a != b {
				p.take(a)(p.n[a].copy.Connected(p.now, b))
			}
		}
	}
	p.deliver()
}

func (p *pair) deliver() {
	p.t.Helper()
	for i := 0; len(p.sent) > 0; i++ {
		if i > 5000 {
			p.t.Fatal("the copies still send messages after 5,000 of them")
		}
		m, from := p.sent[0], p.from[0]
		p.sent, p.from = p.sent[1:], p.from[1:]
		p.count++
		if p.failed[m.Peer] != nil {
			continue
		}
		got, err := replica.Decode(m.Message.Encode())
		if err != nil {
			// A real link would close here and open again.
			p.bad[err.Error()]++
			continue
		}
		p.take(m.Peer)(p.n[m.Peer].copy.Receive(p.now, from, got))
	}
}

// round lets the time pass, checks every row, and compares every pair.
func (p *pair) round() {
	p.t.Helper()
	for range 2 {
		p.now += 40_000
		for _, name := range p.names {
			p.take(name)(p.n[name].copy.Tick(p.now))
		}
		p.deliver()
	}
	for _, name := range p.names {
		out, _, err := p.n[name].copy.Scrub(p.now, 1000)
		p.take(name)(out, err)
		p.deliver()
	}
	for _, a := range p.names {
		for _, b := range p.names {
			if a != b {
				p.take(a)(p.n[a].copy.Compare(p.now, b))
			}
		}
	}
	p.deliver()
}

func (p *pair) exec(name, sql string, args ...any) {
	p.t.Helper()
	if err := do(p.n[name].program, sql, args...); err != nil {
		p.t.Fatalf("%s: %v", sql, err)
	}
	p.now++
	p.take(name)(p.n[name].copy.Wake(p.now))
}

// damage writes with the triggers off, as a fault below SQLite would.
func (p *pair) damage(name, sql string, args ...any) {
	p.t.Helper()
	c := p.n[name].program
	_, err := c.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, false)
	p.must(err)
	err = do(c, sql, args...)
	if err != nil {
		p.t.Fatalf("%s: %v", sql, err)
	}
	_, err = c.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, true)
	p.must(err)
}

func (p *pair) rows(name string) string {
	return p.text(name, `SELECT k || '=' || a || ' ' FROM t ORDER BY k`)
}

// text joins the rows of a query. A damaged file can refuse it, and then the
// text is the error.
func (p *pair) text(name, sql string) (all string) {
	if err := orOutOfMemory(func() error {
		return each(p.n[name].program, func(r *sqlite3.Stmt) error { all += r.ColumnText(0); return nil }, sql)
	}); err != nil {
		return err.Error()
	}
	return all
}

// orOutOfMemory gives an error where the driver panics.
func orOutOfMemory(f func() error) (err error) {
	defer func() {
		if ranOut(recover()) {
			err = ErrMemory
		}
	}()
	return f()
}

// settled says what is wrong when the copies should agree.
func (p *pair) settled() string {
	first := p.names[0]
	for _, name := range p.names {
		if err := p.failed[name]; err != nil {
			return fmt.Sprintf("the agent of %s stopped: %v", name, err)
		}
		if len(p.bad) > 0 {
			return fmt.Sprintf("a peer could not read %v", p.bad)
		}
		if a, b := p.rows(first), p.rows(name); a != b {
			return fmt.Sprintf("%s has the rows %s and %s has %s", first, a, name, b)
		}
		if p.n[first].copy.Root() != p.n[name].copy.Root() {
			return "the fingerprints differ:\n" + p.versions(first) + "and\n" + p.versions(name)
		}
		if safe, err := p.n[name].copy.SafeToRemove(false); err != nil || !safe {
			u, _ := p.n[name].copy.Unsent()
			return fmt.Sprintf("%s does not say that it can be removed (%v, unsent %+v)", name, err, u)
		}
	}
	return ""
}

// versions is what the agent knows of each row, for the text of a failure.
func (p *pair) versions(name string) string {
	return p.text(name, `SELECT concat_ws(' ', quote(k), liken_at, liken_site, liken_n, liken_dead, hex(liken_sum), liken_seq) || char(10) FROM liken_sync_t ORDER BY k`)
}
