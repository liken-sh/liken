package main

// The catchup role: the container beside each durable copy of a store
// that reads its agent, keeps the verdict, and serves it to the
// kubelet's readinessProbe. It also exports the state as a gauge, so the
// ready states that post no Event, GapsNoPeerHolds and NotQuiet, can
// still be found and alerted on. Nothing it writes or exports changes
// the verdict.

import (
	"context"
	"errors"
	argflag "flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// A verdict older than this answers 503. The probe runs on its own
// period, so a role whose reads stopped must not keep a copy ready on
// the last verdict it took.
const catchupVerdictMaxAge = 15 * time.Second

// The gauge of the copy's state: 1 for the state the copy is in, and 0
// for every other.
const catchupStateMetric = "library_store_copy_state"

// catchupRole holds the verdict and the last state it gave.
type catchupRole struct {
	reader  agentReader
	verdict *catchupVerdict
	log     io.Writer

	mu    sync.Mutex
	state copyState
	// detail is what catchupDetail says of the last reading.
	detail string
	at     time.Time

	registry *prometheus.Registry
	gauge    *prometheus.GaugeVec
}

func newCatchupRole(reader agentReader, limits catchupThresholds, log io.Writer) *catchupRole {
	registry := prometheus.NewRegistry()
	gauge := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: catchupStateMetric,
		Help: "The catch-up state of this durable copy of a store: 1 for its state, 0 for the others.",
	}, []string{"state"})
	registry.MustRegister(gauge)
	return &catchupRole{
		reader:   reader,
		verdict:  newCatchupVerdict(limits),
		log:      log,
		registry: registry,
		gauge:    gauge,
	}
}

// record takes one reading into the verdict, and logs the state when it
// changes.
func (c *catchupRole) record(reading agentReading) {
	state, detail := c.verdict.observe(reading), catchupDetail(reading)
	c.mu.Lock()
	defer c.mu.Unlock()
	if state != c.state {
		fmt.Fprintf(c.log, "library.liken.sh: the copy is %s, %s\n", state, detail)
		for _, each := range copyStates {
			c.gauge.WithLabelValues(string(each)).Set(0)
		}
		c.gauge.WithLabelValues(string(state)).Set(1)
	}
	c.state, c.detail, c.at = state, detail, reading.at
}

// catchupDetail is what the probe's line and the log line say beside the
// state: the versions the copy lacks and the ones it has not applied, or
// why the agent did not answer.
func catchupDetail(reading agentReading) string {
	if reading.err != nil {
		return reading.err.Error()
	}
	detail := strconv.FormatInt(reading.gaps, 10) + " versions missing"
	if reading.unapplied > 0 {
		detail += ", " + strconv.FormatInt(reading.unapplied, 10) + " received and not applied"
	}
	return detail
}

// run reads the agent until ctx ends. Each read is bounded by the
// interval, so an agent that hangs reads as unreachable and does not
// stop the verdict.
func (c *catchupRole) run(ctx context.Context) {
	ticker := time.NewTicker(catchupReadInterval)
	defer ticker.Stop()
	for {
		reading, cancel := context.WithTimeout(ctx, catchupReadInterval)
		c.record(c.reader.read(reading, time.Now()))
		cancel()
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

// answer is the status and the line GET /ready answers with.
func (c *catchupRole) answer(now time.Time) (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || now.Sub(c.at) > catchupVerdictMaxAge {
		return http.StatusServiceUnavailable, "the agent has not been read in the last " + catchupVerdictMaxAge.String()
	}
	line := string(c.state) + ": " + c.detail
	if c.state.ready() {
		return http.StatusOK, line
	}
	return http.StatusServiceUnavailable, line
}

func (c *catchupRole) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+catchupReadyPath, func(w http.ResponseWriter, _ *http.Request) {
		status, line := c.answer(time.Now())
		w.WriteHeader(status)
		_, _ = io.WriteString(w, line+"\n")
	})
	mux.Handle("GET /metrics", promhttp.HandlerFor(c.registry, promhttp.HandlerOpts{}))
	return mux
}

// catchupFlags parses the role's arguments into the agent's addresses
// and the thresholds.
func catchupFlags(args []string) (string, string, catchupThresholds, error) {
	flags := argflag.NewFlagSet(catchupMode, argflag.ContinueOnError)
	flags.SetOutput(io.Discard)
	api := flags.String(catchupAPIFlag[2:], defaultCatalogAPI, "")
	metrics := flags.String(catchupMetricsFlag[2:], agentMetricsURL(catalogMetricsPort), "")
	maxGaps := flags.Int64(catchupMaxGapsFlag[2:], catchupMaxGaps, "")
	maxQueue := flags.Int64(catchupMaxQueueFlag[2:], catchupMaxQueue, "")
	quiet := flags.Float64(catchupQuietChangesFlag[2:], catchupQuietChanges, "")
	noPeer := flags.Duration(catchupNoPeerWaitFlag[2:], catchupNoPeerWait, "")
	ceiling := flags.Duration(catchupCeilingFlag[2:], catchupCeiling, "")
	if err := flags.Parse(args); err != nil {
		return "", "", catchupThresholds{}, fmt.Errorf("reading the catchup arguments: %w", err)
	}
	return *api, *metrics, catchupThresholds{
		maxGaps: *maxGaps, maxQueue: *maxQueue, quietChanges: *quiet, noPeerWait: *noPeer, ceiling: *ceiling,
	}, nil
}

// serveCatchup runs the role on the listener given until ctx ends.
func serveCatchup(ctx context.Context, args []string, listener net.Listener, client *http.Client, log io.Writer) error {
	api, metrics, limits, err := catchupFlags(args)
	if err != nil {
		return err
	}
	role := newCatchupRole(agentReader{client: client, metrics: metrics, catalog: NewCatalog(api, client)}, limits, log)
	server := &http.Server{Handler: role.handler(), ReadHeaderTimeout: metricsReadHeaderTimeout}
	// A listener that fails ends the reads too, so the role exits and the
	// kubelet restarts it.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		role.run(ctx)
		_ = server.Close()
	}()
	fmt.Fprintf(log, "library.liken.sh: serving the verdict of the agent at %s\n", api)
	err = server.Serve(listener)
	cancel()
	<-done
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func runCatchup() {
	stopped, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(catchupPort))
	if err == nil {
		err = serveCatchup(stopped, os.Args[2:], listener, &http.Client{}, os.Stdout)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "library.liken.sh: %v\n", err)
		os.Exit(1)
	}
}
