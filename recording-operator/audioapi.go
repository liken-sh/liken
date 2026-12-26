package main

// How the tuner reaches audio-api, which streams the sound of a Source to an
// authorized program. The operator mounts the files into the container
// control of a screen's pod, and only for a Recorder with a tuner.

const (
	audioAPIAddress = "https://audio-api.liken-system.svc"

	// audioAudience is the audience that audio-api requires of a token.
	audioAudience = "audio-api"

	audioAccessDir     = "/var/run/secrets/audio.liken.sh"
	audioTokenFile     = "token"
	audioAuthorityFile = "ca.crt"
)
