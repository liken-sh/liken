package main

import (
	"runtime/debug"
	"slices"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

var perDatabase = []string{"namespace", "database"}

func with(label string) []string { return append(slices.Clone(perDatabase), label) }

// metrics has the counters. scrape.go reads the gauges of the copies when a
// scrape asks.
type metrics struct {
	registry *prometheus.Registry
	agent    *nodeAgent
	space    *space

	links, queue            *prometheus.GaugeVec
	sentBytes, receivedByte *prometheus.CounterVec
	refused, dropped        *prometheus.CounterVec
	leaf                    prometheus.Gauge

	rowCount, alerts, lost *prometheus.CounterVec
	found, blocked         *prometheus.CounterVec
	checks                 *prometheus.CounterVec
	durableTime, lockTime  *prometheus.HistogramVec
}

func newMetrics() *metrics {
	m := &metrics{registry: newRegistry()}
	gauge := func(name, help string, labels ...string) *prometheus.GaugeVec {
		v := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help}, labels)
		m.registry.MustRegister(v)
		return v
	}
	counter := func(name, help string, labels ...string) *prometheus.CounterVec {
		v := prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help}, labels)
		m.registry.MustRegister(v)
		return v
	}
	seconds := func(name, help string, first float64, count int) *prometheus.HistogramVec {
		v := prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: name, Help: help,
			Buckets: prometheus.ExponentialBuckets(first, 2, count)}, perDatabase)
		m.registry.MustRegister(v)
		return v
	}
	m.links = gauge("sqlite_peer_link_up", "Whether this agent has a link to the agent of the node.", "peer")
	m.queue = gauge("sqlite_peer_queue_bytes", "Bytes that wait for the link to the node.", "peer")
	m.sentBytes = counter("sqlite_peer_sent_bytes_total", "Bytes sent to the node.", "peer")
	m.receivedByte = counter("sqlite_peer_received_bytes_total", "Bytes received from the node.", "peer")
	m.refused = counter("sqlite_peer_refused_total", "Peers, endpoints, and credentials that the agent refused. The reason is HandshakeFailed, InvalidEndpoint, InvalidFrame, "+
		"InvalidGreeting, InvalidIdentity, LeafExpired, NoCredentials, NotMember, OtherProtocol, ProjectionFailed, ReadTimeout, SocketFailed, or TooManyHandshakes.", "reason")
	m.dropped = counter("sqlite_messages_dropped_total", "Messages that the agent dropped. A later comparison sends their rows again. "+
		"The reason is Invalid, NoCopy, NoDatabaseCopy, OtherProtocol, Overflow, or QueueFull.", "reason")
	m.leaf = gauge("sqlite_certificate_expiry_seconds", "When the certificate of this agent expires.").WithLabelValues()
	m.rowCount = counter("sqlite_rows_total", "Rows exchanged with other nodes.", with("direction")...)
	m.alerts = counter("sqlite_alerts_total", "Findings that a person has to know about. The kind is Damaged, DamagedLostRecord, Doubtful, Future, SameStamp, Site, Stray, TooLarge, Unchecked, or WentBack.", with("kind")...)
	m.lost = counter("sqlite_lost_edits_total", "Lost edits recorded in this copy since the agent started. "+
		"The reason is LostToLaterEdit, LostDamaged, or LostSameStamp.", with("reason")...)
	m.found = counter("sqlite_damaged_rows_found_total", "Rows of this copy that were found damaged since the agent started. A row that another node has comes back from there.", perDatabase...)
	m.blocked = counter("sqlite_checkpoints_blocked_total", "Checkpoints that an open read transaction held up.", perDatabase...)
	m.checks = counter("sqlite_index_checks_total", "Checks of one table and its indexes, about one a day for each table. "+
		"The result is CopyClosed, Damaged, Failed, LogTooLarge, or Passed. After LogTooLarge, the table waits for its next turn.", with("result")...)
	m.durableTime = seconds("sqlite_commit_to_durable_seconds", "Time from a commit to the answer that enough durable copies have it.", 0.001, 16)
	m.lockTime = seconds("sqlite_merge_lock_seconds", "Time that a transaction of the agent held the write lock.", 0.0001, 18)
	m.registry.MustRegister(scrape{m})
	return m
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "dev"
}

// These five are the observer of the peer links.
func (m *metrics) Link(node string, up bool) {
	value := 0.0
	if up {
		value = 1
	}
	m.links.WithLabelValues(node).Set(value)
}

func (m *metrics) Bytes(node string, sent, received int) {
	m.sentBytes.WithLabelValues(node).Add(float64(sent))
	m.receivedByte.WithLabelValues(node).Add(float64(received))
}
func (m *metrics) Queue(node string, bytes int) { m.queue.WithLabelValues(node).Set(float64(bytes)) }
func (m *metrics) Refused(reason string)        { m.refused.WithLabelValues(reason).Inc() }
func (m *metrics) LeafExpires(at time.Time)     { m.leaf.Set(float64(at.Unix())) }

func (m *metrics) drop(reason string) { m.dropped.WithLabelValues(reason).Inc() }

// labels names the copy in every series. The Database keeps its name for
// life.
func (d *database) labels(more ...string) []string {
	n := d.names.Load()
	if n == nil {
		n = &names{name: d.uid.String()} // Its Database was never seen.
	}
	return append([]string{n.namespace, n.name}, more...)
}

func (m *metrics) rows(d *database, direction string, n int) {
	if n > 0 {
		m.rowCount.WithLabelValues(d.labels(direction)...).Add(float64(n))
	}
}

func (m *metrics) alert(d *database, kind string) {
	m.alerts.WithLabelValues(d.labels(kind)...).Inc()
}

func (m *metrics) spoiled(d *database) { m.found.WithLabelValues(d.labels()...).Inc() }

func (m *metrics) checked(d *database, result string) {
	m.checks.WithLabelValues(d.labels(result)...).Inc()
}

func (m *metrics) durable(d *database, took time.Duration) {
	m.durableTime.WithLabelValues(d.labels()...).Observe(took.Seconds())
}

func (m *metrics) held(d *database, took time.Duration) {
	m.lockTime.WithLabelValues(d.labels()...).Observe(took.Seconds())
}

func (m *metrics) lostEdits(d *database, byReason map[string]int) {
	for reason, n := range byReason {
		m.lost.WithLabelValues(d.labels(reason)...).Add(float64(n))
	}
}

// count moves the counts of the store into the counters.
func (m *metrics) count(d *database, g *gate) {
	m.blocked.WithLabelValues(d.labels()...).Add(float64(g.blocked))
	g.blocked = 0
}

// forget removes the series of a copy that is gone.
func (m *metrics) forget(d *database) {
	l := d.labels()
	match := prometheus.Labels{"namespace": l[0], "database": l[1]}
	for _, v := range []*prometheus.CounterVec{m.rowCount, m.alerts, m.lost, m.found, m.blocked, m.checks} {
		v.DeletePartialMatch(match)
	}
	m.durableTime.DeletePartialMatch(match)
	m.lockTime.DeletePartialMatch(match)
}

// scrape gives the gauges. It reads what the copies show and never waits for
// one.
type scrape struct{ m *metrics }

type description struct {
	*prometheus.Desc
}

func describe(name, help string, labels ...string) description {
	return description{prometheus.NewDesc(name, help, labels, nil)}
}

var (
	unsentEdits    = describe("sqlite_unsent_edits", "Edits of this node that no other node confirmed.", perDatabase...)
	oldestUnsent   = describe("sqlite_oldest_unsent_edit_timestamp_seconds", "When the oldest unsent edit was made. Absent when there is none.", perDatabase...)
	lostRecords    = describe("sqlite_lost_records", "Lost edits that this copy keeps for 30 days, with the records that nobody can read.", perDatabase...)
	waitingRows    = describe("sqlite_rows_waiting_for_schema", "Rows of other nodes that need a schema that this copy does not have.", perDatabase...)
	damagedRows    = describe("sqlite_damaged_rows", "Rows that were damaged or that no trigger saw, and that no edit and no node replaced yet. Their contents can be wrong.", perDatabase...)
	copyDamaged    = describe("sqlite_copy_damaged", "Whether SQLite cannot read the file and it could not be made again.", perDatabase...)
	diskFailed     = describe("sqlite_disk_failed", "Whether SQLite could not read or write a file of the copy in the last 25 hours.", perDatabase...)
	copyReady      = describe("sqlite_copy_ready", "Whether the copy has what a durable copy with all the data had.", perDatabase...)
	peerAdded      = describe("sqlite_peer_known_timestamp_seconds", "When this agent first knew of the copy on the peer, in its present life.", with("peer")...)
	comparedAt     = describe("sqlite_comparison_timestamp_seconds", "When the last comparison with the peer finished that left out no row.", with("peer")...)
	differingRows  = describe("sqlite_comparison_differing_rows", "Rows that differed in the last comparison with the peer.", with("peer")...)
	catchUpWaiting = describe("sqlite_catch_up_waiting", "Durable copies that a request to catch up has waited for longer than 10 seconds.", with("peer")...)
	fileBytes      = describe("sqlite_file_bytes", "Size of the database file.", perDatabase...)
	logBytes       = describe("sqlite_log_bytes", "Size of the write-ahead log.", perDatabase...)
	freeBytes      = describe("sqlite_disk_free_bytes", "Free space on the disk of the copies.")
	reserveBytes   = describe("sqlite_disk_reserve_bytes", "Space that the agent keeps for a full disk.")
	strandedCopies = describe("sqlite_copies_without_database", "How many copies stay on the node because a pod has them, while their Database is gone.")
	reserveGone    = describe("sqlite_disk_reserve_released", "Whether the disk was full and the agent gave up its reserve.")
)

func (s scrape) Describe(chan<- *prometheus.Desc) {} // The peers are known only at a scrape.

func (s scrape) Collect(out chan<- prometheus.Metric) {
	a := s.m.agent
	if a == nil {
		return
	}
	put := func(d description, value float64, labels ...string) {
		out <- prometheus.MustNewConstMetric(d.Desc, prometheus.GaugeValue, value, labels...)
	}
	flag := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	if free, err := s.m.space.free(s.m.space.dir); err == nil {
		put(freeBytes, float64(free))
	}
	put(reserveBytes, float64(s.m.space.reserve.Size))
	put(reserveGone, flag(s.m.space.full()))
	a.mu.Lock()
	var all []*database
	stranded := 0
	for _, d := range a.databases {
		all = append(all, d)
		if d.gone {
			stranded++
		}
	}
	a.mu.Unlock()
	put(strandedCopies, float64(stranded))
	for _, d := range all {
		state, l := d.board.read(), d.labels()
		put(copyReady, flag(state.ready), l...)
		put(copyDamaged, flag(state.damaged != ""), l...)
		put(diskFailed, flag(state.disk.lasts(a.cfg.Pace, time.Now())), l...)
		put(waitingRows, float64(state.unknown), l...)
		if files, err := store.Look(d.dir()); err == nil {
			put(fileBytes, float64(files.Database), l...)
			put(logBytes, float64(files.Log), l...)
		}
		for _, peer := range state.catching {
			put(catchUpWaiting, 1, append(slices.Clone(l), peer)...)
		}
		if !state.measured {
			continue
		}
		put(unsentEdits, float64(state.unsent.Count), l...)
		if state.unsent.Oldest != 0 {
			put(oldestUnsent, float64(state.unsent.Oldest)/1000, l...)
		}
		put(lostRecords, float64(state.lost), l...)
		doubtful := int64(0)
		for _, rows := range state.doubtful {
			doubtful += rows
		}
		put(damagedRows, float64(doubtful), l...)
		for peer, since := range state.known {
			labels := append(slices.Clone(l), peer)
			put(peerAdded, float64(since.Unix()), labels...)
			if c, ok := state.compared[peer]; ok {
				put(differingRows, float64(c.rows), labels...)
			}
			if at := state.complete[peer]; !at.IsZero() {
				put(comparedAt, float64(at.Unix()), labels...)
			}
		}
	}
}
