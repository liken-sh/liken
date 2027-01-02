package main

// webhook.go reads the changed path out of the webhook that Radarr, Sonarr,
// and Jellyfin send on import. webhookserver.go accepts the request and starts
// a Job for that one path. A full walk finds a file that arrived with no
// webhook.

import (
	"encoding/json"
	"strings"
)

// webhookBodyLimit bounds the payload the endpoint reads, so a webhook cannot
// hold the operator with an endless body.
const webhookBodyLimit = 1 << 20

// extractWebhookPath reads the changed path out of a webhook payload. It
// prefers a file path, then a folder path, across the shapes Radarr, Sonarr,
// and Jellyfin send, and returns the first it finds.
func extractWebhookPath(body []byte) string {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil {
		return ""
	}
	for _, field := range []struct{ object, key string }{
		{"movieFile", "path"},
		{"episodeFile", "path"},
		{"movie", "folderPath"},
		{"movie", "path"},
		{"series", "path"},
	} {
		if value := nestedString(top, field.object, field.key); value != "" {
			return value
		}
	}
	for _, key := range []string{"Path", "path"} {
		if value := topString(top, key); value != "" {
			return value
		}
	}
	return ""
}

// nestedString reads a string field from a nested object in a payload, the
// shape the *arr tools use for a file or a folder path.
func nestedString(top map[string]json.RawMessage, object, key string) string {
	raw, held := top[object]
	if !held {
		return ""
	}
	var inner map[string]json.RawMessage
	if json.Unmarshal(raw, &inner) != nil {
		return ""
	}
	return topString(inner, key)
}

// topString reads a string field from an object, and reads nothing from a
// field that is not a string.
func topString(top map[string]json.RawMessage, key string) string {
	raw, held := top[key]
	if !held {
		return ""
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return strings.TrimSpace(value)
}
