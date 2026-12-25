package main

import (
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// TestTheAlertsOfTheCore has a metric for each kind, and an Event for each one
// that a person can do something about.
func TestTheAlertsOfTheCore(t *testing.T) {
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	key := replica.Key{Table: "plays", Values: []replica.Value{{Type: replica.Text, Bytes: []byte("one")}}}
	for _, tc := range []struct {
		alert         replica.Alert
		reason, words string
	}{
		{replica.Alert{Kind: replica.AlertStray, Key: replica.Key{Table: "plays"}, Count: 7}, "WrittenWithoutTriggers", `"plays" had rows that no trigger saw: 7.`},
		{replica.Alert{Kind: replica.AlertDamagedLost, Key: replica.Key{Table: "plays"}}, "LostRecordDamaged", "LostUnreadable"},
		{replica.Alert{Kind: replica.AlertSite, Stamp: replica.Stamp{Site: 5}}, "", ""},
		{replica.Alert{Kind: replica.AlertSameStamp, Key: key}, "SameStamp", `["one"]`},
		{replica.Alert{Kind: replica.AlertTooLarge, Key: key}, "RowTooLarge", `["one"]`},
		{replica.Alert{Kind: replica.AlertFuture, Key: key}, "FutureStamp", `["one"]`},
	} {
		t.Run(string(tc.alert.Kind), func(t *testing.T) {
			before := len(w.api.events.List())
			a.ask(func(l *live) error { return l.alert(tc.alert) })
			eventually(t, "the metric has it", func() bool {
				return strings.Contains(a.scrape(), `sqlite_alerts_total{database="progress",kind="`+string(tc.alert.Kind)+`",namespace="test"} 1`)
			})
			if tc.reason == "" {
				return
			}
			eventually(t, "the Event has it", func() bool {
				for _, e := range w.api.events.List()[before:] {
					if e.Reason == tc.reason && strings.Contains(e.Message, tc.words) {
						return true
					}
				}
				return false
			})
		})
	}
}
