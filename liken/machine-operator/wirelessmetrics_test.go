package main

import (
	"io"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/liken/machine/supplicanttest"
)

// signalPoll is a reply that wpa_supplicant 2.12 sent to SIGNAL_POLL
// on an associated radio.
const signalPoll = "RSSI=-71\nLINKSPEED=144\nNOISE=9999\nFREQUENCY=2437\nWIDTH=20 MHz\nCENTER_FRQ1=2437\nAVG_RSSI=-70\nAVG_BEACON_RSSI=-70\n"

// scrapeRadios scrapes a registry that has only the wireless
// collector, for the supplicants with sockets in dir.
func scrapeRadios(t *testing.T, dir string) string {
	t.Helper()
	registry := prometheus.NewRegistry()
	registry.MustRegister(&wirelessCollector{dir: dir, log: io.Discard})
	return scrapeHandler(t, promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
}

func TestTheWirelessMetricsCarryTheSignalOfTheAccessPoint(t *testing.T) {
	dir := t.TempDir()
	s := supplicanttest.Start(t, dir, "wlan0")
	s.Answer("STATUS", "bssid=04:4a:2c:44:55:66\nfreq=2437\nwpa_state=COMPLETED\n")
	s.Answer("SIGNAL_POLL", signalPoll)

	body := scrapeRadios(t, dir)
	requireSeries(t, body, `liken_wireless_signal_dbm{bssid="04:4a:2c:44:55:66",interface="wlan0"} -71`)
	requireSeries(t, body, `liken_wireless_tx_bitrate_bits_per_second{bssid="04:4a:2c:44:55:66",interface="wlan0"} 1.44e+08`)
}

func TestARadioThatIsNotAssociatedReportsNoSignal(t *testing.T) {
	dir := t.TempDir()
	s := supplicanttest.Start(t, dir, "wlan0")
	s.Answer("STATUS", "wpa_state=SCANNING\n")

	body := scrapeRadios(t, dir)
	requireNoSeries(t, body, "liken_wireless_signal_dbm")
	if asked := s.Asked(); len(asked) != 1 {
		t.Errorf("the collector sent %q to a radio with no access point, want only STATUS", asked)
	}
}

func TestAMachineWithNoRadioReportsNoSignal(t *testing.T) {
	body := scrapeRadios(t, t.TempDir())
	requireNoSeries(t, body, "liken_wireless_signal_dbm")
	requireNoSeries(t, body, "liken_wireless_tx_bitrate_bits_per_second")
}

func TestASupplicantThatRefusesThePollReportsNoSignal(t *testing.T) {
	dir := t.TempDir()
	s := supplicanttest.Start(t, dir, "wlan0")
	s.Answer("STATUS", "bssid=04:4a:2c:44:55:66\nfreq=2437\nwpa_state=COMPLETED\n")
	s.Answer("SIGNAL_POLL", "FAIL\n")

	body := scrapeRadios(t, dir)
	requireNoSeries(t, body, "liken_wireless_signal_dbm")
}

// Prometheus scrapes about every minute, for as long as the supplicant is
// broken. Each interface has a line of its own.
func TestASupplicantThatKeepsRefusingIsLoggedOnce(t *testing.T) {
	dir, log := t.TempDir(), &apiservertest.Log{}
	for _, name := range []string{"wlan0", "wlan1"} {
		s := supplicanttest.Start(t, dir, name)
		s.Answer("STATUS", "bssid=04:4a:2c:44:55:66\nfreq=2437\nwpa_state=COMPLETED\n")
		s.Answer("SIGNAL_POLL", "FAIL\n")
	}
	registry := prometheus.NewRegistry()
	registry.MustRegister(&wirelessCollector{dir: dir, log: log})
	for range 5 {
		scrapeHandler(t, promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	}
	for _, name := range []string{"wlan0", "wlan1"} {
		if lines := log.About(name); len(lines) != 1 {
			t.Errorf("5 scrapes logged %q about %s, want one line", lines, name)
		}
	}
}
