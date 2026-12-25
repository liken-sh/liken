package main

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

func TestAccountSurvivesRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := t.TempDir() + "/account"
		a := newAccount(path)
		srv := apiservertest.Start(t, a)
		client := srv.Client()
		client.Timeout = 2 * time.Second
		v := entry{Node: "node-2", Kind: "ack", Durable: 12, Overwritten: []conflict{{Table: "edits", Key: []string{"6"}}}}
		must(t, post(client, apiservertest.Host+"/record", v))
		got, err := readAccount(path)
		must(t, err)
		if len(got) != 1 || got[0].Durable != 12 || got[0].Overwritten[0].Key[0] != "6" {
			t.Fatal(got)
		}
	})
}

func TestAwaitNeedsFreshWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newAccount(t.TempDir() + "/account")
		srv := apiservertest.Start(t, a)
		client := srv.Client()
		client.Timeout = time.Minute
		must(t, post(client, apiservertest.Host+"/record", entry{Node: "node-2", Kind: "commit"}))
		resp, err := client.Get(apiservertest.Host + "/await?node=node-2&kind=commit&seconds=5")
		must(t, err)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusRequestTimeout {
			t.Fatal(resp.Status)
		}
	})
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestWaitForPrivateInsert(t *testing.T) {
	for _, tc := range []struct {
		name string
		e    entry
		want bool
	}{
		{"a fresh key", entry{Kind: "commit", Row: row{Key: "node-3-1"}}, true},
		{"existing key", entry{Kind: "commit", Row: row{Key: "node-3-1"}, Parent: row{Key: "node-3-1"}}, false},
		{"shared key", entry{Kind: "commit", Row: row{Key: "hot-0"}}, false},
		{"uncommitted", entry{Kind: "intent", Row: row{Key: "node-3-1"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.e.matches("insert") != tc.want {
				t.Fatal(tc.e)
			}
		})
	}
}
