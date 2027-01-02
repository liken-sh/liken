package main

// The path that the operator reads out of a Radarr, Sonarr, or Jellyfin
// payload. webhookserver_test.go has the requests.

import (
	"testing"
)

func TestExtractWebhookPath(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "radarr prefers the file path",
			body: `{"movie":{"folderPath":"/movies/X"},"movieFile":{"path":"/movies/X/x.mkv"}}`,
			want: "/movies/X/x.mkv",
		},
		{
			name: "radarr folder path when there is no file",
			body: `{"movie":{"folderPath":"/movies/X"}}`,
			want: "/movies/X",
		},
		{
			name: "sonarr episode file path",
			body: `{"series":{"path":"/tv/Show"},"episodeFile":{"path":"/tv/Show/S01E01.mkv"}}`,
			want: "/tv/Show/S01E01.mkv",
		},
		{
			name: "sonarr series path when there is no file",
			body: `{"series":{"path":"/tv/Show"}}`,
			want: "/tv/Show",
		},
		{
			name: "jellyfin top-level Path",
			body: `{"ItemType":"Movie","Path":"/movies/X/x.mkv"}`,
			want: "/movies/X/x.mkv",
		},
		{
			name: "no path in the payload",
			body: `{"eventType":"Test"}`,
			want: "",
		},
		{
			name: "a non-string path field is ignored",
			body: `{"movieFile":{"path":42}}`,
			want: "",
		},
		{
			name: "malformed json",
			body: `{not json`,
			want: "",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := extractWebhookPath([]byte(testCase.body)); got != testCase.want {
				t.Errorf("extractWebhookPath = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestExtractWebhookPathIgnoresANonObjectField(t *testing.T) {
	if got := extractWebhookPath([]byte(`{"movie":5}`)); got != "" {
		t.Errorf("extractWebhookPath = %q, want empty when the nested field is not an object", got)
	}
}
