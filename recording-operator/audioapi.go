package main

// How the chord finder reaches audio-api, which streams the sound of a Source to an
// authorized program. The operator mounts the files into the chord finder's pod and
// into no other (soundpod.go).

const (
	audioAPIAddress = "https://audio-api.liken-system.svc"

	// audioAudience is the audience that audio-api requires of a token.
	audioAudience = "audio-api"

	audioAccessDir     = "/var/run/secrets/audio.liken.sh"
	audioTokenFile     = "token"
	audioAuthorityFile = "ca.crt"
)
