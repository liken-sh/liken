package main

import (
	"io"
	"net/http"
	"testing"
	"time"
)

func TestOneSecretCanServeBothWebhookModes(t *testing.T) {
	const wiki = `{"action":"edited","repository":{"clone_url":"https://example.com/project.git"}}`
	pushBody, _ := githubPush("https://example.com/project.git", "refs/heads/main", "s")
	marked := webhookTime.Format(time.RFC3339Nano)
	for _, c := range []struct {
		name, body, secret      string
		status                  int
		response, wiki, project string
	}{
		{"wiki edit", wiki, "s", http.StatusAccepted, "marked 1\n", marked, ""},
		{"non-JSON delivery", "changed", "s", http.StatusAccepted, "marked 1\n", marked, ""},
		{"empty delivery", "", "s", http.StatusAccepted, "marked 1\n", marked, ""},
		{"push", pushBody, "s", http.StatusAccepted, "marked 2\n", marked, marked},
		{"wrong signature", wiki, "other", http.StatusUnauthorized, "", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			hooks := testWebhook(t, io.Discard)
			webhookSecret(t, hooks, "sites", "events", "s")
			followingVolume(t, hooks, "project", "sites", map[string]string{
				"url": "https://example.com/project.git", "webhookSecret": "events",
			})
			followingVolume(t, hooks, "wiki", "sites", map[string]string{
				"url": "https://example.com/project.wiki.git", "ref": "master", "webhookSecret": "events", "webhookMode": "any",
			})
			followingVolume(t, hooks, "elsewhere", "other", map[string]string{
				"url": "https://example.com/other.git", "webhookSecret": "events", "webhookMode": "any",
			})
			header := map[string]string{forgejoSignatureHeader: signature(c.body, c.secret)}
			code, response := post(t, listening(t, hooks), "/webhook/sites/events", header, c.body)
			if code != c.status || response != c.response {
				t.Errorf("got %d %q, want %d %q", code, response, c.status, c.response)
			}
			if got := demandedAt(t, hooks, "wiki"); got != c.wiki {
				t.Errorf("wiki demand %q, want %q", got, c.wiki)
			}
			if got := demandedAt(t, hooks, "project"); got != c.project {
				t.Errorf("project demand %q, want %q", got, c.project)
			}
			if got := demandedAt(t, hooks, "elsewhere"); got != "" {
				t.Errorf("demand in another namespace %q", got)
			}
		})
	}
}
