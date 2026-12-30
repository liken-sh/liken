package main

import (
	"io"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/liken-sh/liken/kubernetes/failurelog"
	"github.com/liken-sh/liken/liken/machine"
	"github.com/liken-sh/liken/liken/metrics"
)

var (
	wirelessSignalDesc = prometheus.NewDesc(metrics.Prefix+"wireless_signal_dbm",
		"The signal level of the access point a radio is associated with, in dBm, as the driver last measured it. Absent while the radio is not associated.",
		[]string{"interface", "bssid"}, nil)
	wirelessBitrateDesc = prometheus.NewDesc(metrics.Prefix+"wireless_tx_bitrate_bits_per_second",
		"The bitrate a radio last sent at to its access point. Absent while the radio is not associated.",
		[]string{"interface", "bssid"}, nil)
)

// supplicantTimeout bounds each request to a supplicant, so a
// supplicant that is restarting delays a scrape by at most this long
// for each request.
const supplicantTimeout = time.Second

// wirelessCollector publishes each radio's signal level and transmit
// bitrate on each scrape. Both change constantly, so they are not in
// status, where each change would be a datastore write. Collect queries
// wpa_supplicant through each control socket in dir only during a
// scrape. The supplicant answers SIGNAL_POLL with what the driver
// measured on frames the radio already received, so a query sends
// nothing over the air.
type wirelessCollector struct {
	dir string
	log io.Writer

	// failures has the log of each interface, because every scrape asks a
	// broken supplicant again.
	mu       sync.Mutex
	failures map[string]*failurelog.Log
}

func (c *wirelessCollector) failuresOf(ifname string) *failurelog.Log {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failures[ifname] == nil {
		if c.failures == nil {
			c.failures = map[string]*failurelog.Log{}
		}
		c.failures[ifname] = failurelog.LinesOf(component, "reading the signal of wireless interface "+ifname, failurelog.To(c.log))
	}
	return c.failures[ifname]
}

func (c *wirelessCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- wirelessSignalDesc
	ch <- wirelessBitrateDesc
}

// Collect publishes nothing for a radio that is not associated, or
// whose supplicant does not answer, because a zero would look like a
// measurement.
func (c *wirelessCollector) Collect(ch chan<- prometheus.Metric) {
	sockets, _ := filepath.Glob(machine.SupplicantSocket(c.dir, "*"))
	for _, socket := range sockets {
		ifname := filepath.Base(socket)
		failures := c.failuresOf(ifname)
		association, err := machine.AskSupplicantAssociation(socket, supplicantTimeout)
		if err != nil {
			failures.Failedf("reading the association of wireless interface %s: %w", ifname, err)
			continue
		}
		if association.BSSID == "" {
			failures.Worked()
			continue
		}
		poll, err := machine.AskSupplicant(socket, "SIGNAL_POLL", supplicantTimeout)
		if err != nil {
			failures.Failedf("polling the signal of wireless interface %s: %w", ifname, err)
			continue
		}
		failures.Worked()
		if rssi, err := strconv.Atoi(poll["RSSI"]); err == nil {
			ch <- prometheus.MustNewConstMetric(wirelessSignalDesc, prometheus.GaugeValue,
				float64(rssi), ifname, association.BSSID)
		}
		// The supplicant reports LINKSPEED in Mbit/s.
		if mbps, err := strconv.Atoi(poll["LINKSPEED"]); err == nil {
			ch <- prometheus.MustNewConstMetric(wirelessBitrateDesc, prometheus.GaugeValue,
				float64(mbps)*1e6, ifname, association.BSSID)
		}
	}
}
