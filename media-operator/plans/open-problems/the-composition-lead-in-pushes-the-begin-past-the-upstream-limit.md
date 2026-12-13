# The composition lead-in pushes the begin past the upstream limit

Open bug, recorded and reproduced in a unit test on 2026-12-13.

`media-api` accepts a `begin` of up to 60 seconds. For a composed
stream it adds one second to line up the screen and sound. A `begin`
over 59 seconds then exceeds the limit of both upstream APIs. They
return 400 before the composition starts. The screen and audio
redirects add no lead-in.

## Evidence

- `parseCaptureQuery` in `apifragment.go` accepts `t=60`.
- `serveComposed` in `apicompose.go` passes `composeLeadIn` to
  `displayTarget` and `audioTarget` in `apicapture.go`. Both use
  `shiftedTemporal` in `apifragment.go` to add it to the span.
- `captureSelection.check` in `display-operator/fragments.go` and
  `parseSpan` in `audio-operator/fragments.go` each reject a `begin`
  greater than 60 seconds.

## The reproduction

In `media-operator/apicomposelead_test.go`, the test parsed the
request and checked the `t` parameter of each upstream URL against
the upstream limit.

```go
func TestComposedBeginFitsUpstreamLimit(t *testing.T) {
	query, err := parseCaptureQuery("t=60", mediaCaptureKeys)
	mustSucceed(t, err)
	for _, target := range []string{
		displayTarget(testDisplayBase, "screen", "mp4", query, composeLeadIn),
		audioTarget(testAudioBase, "sink", "opus", query, composeLeadIn),
	} {
		u, err := url.Parse(target)
		mustSucceed(t, err)
		begin, err := strconv.ParseFloat(u.Query().Get("t"), 64)
		mustSucceed(t, err)
		if begin > 60 {
			t.Errorf("%s got t=%g, want a begin of at most 60 seconds", u.Path, begin)
		}
	}
}
```

```
apicomposelead_test.go:21: /v1/display/displays/screen/screen.mp4 got t=61, want a begin of at most 60 seconds
apicomposelead_test.go:21: /v1/audio/sinks/sink/audio.opus got t=61, want a begin of at most 60 seconds
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

Should the composed route accept the same 60-second `begin` as the
redirects? To keep both that limit and the one-second lead-in, the
upstreams would need to accept a 61-second `begin`. Alternatively,
`media-api` could reject a `begin` over 59 seconds on the composed
route and document that limit.
