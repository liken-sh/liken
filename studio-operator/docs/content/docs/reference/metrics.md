---
title: Metrics
weight: 30
toc: true
---

# Metrics

The operator serves Prometheus metrics at `/metrics` on port `9200`. A
scrape reads only memory, so it sends nothing to your mixer. The
environment variable `METRICS_ADDRESS` of the `Deployment` sets the
address, and an empty value turns the metrics off.

If you run the prometheus-operator, add the component
`deploy/monitoring` beside the base. It has a `PodMonitor` in
`liken-system`, and a Grafana dashboard in the namespace `monitoring`:

```yaml
resources:
  - https://github.com/liken-sh/liken//studio-operator/deploy?ref=<ref>
components:
  - https://github.com/liken-sh/liken//studio-operator/deploy/monitoring?ref=<ref>
```

For any other Prometheus, scrape port `9200` of the pods with the label
`app: studio-operator`.

## The series

| Metric | Type | Meaning |
| --- | --- | --- |
| `studio_ready{namespace, studio}` | gauge | 1 while the `Studio` is `Ready`, otherwise 0 |
| `studio_instruments_ready{namespace, studio}` | gauge | 1 while `InstrumentsReady` is `True`, otherwise 0. A `Studio` without instruments doesn't have it |
| `studio_playback_ready{namespace, studio}` | gauge | 1 while `PlaybackReady` is `True`, otherwise 0. A `Studio` without `playback` doesn't have it |
| `studio_backing_tracks_ready{namespace, studio}` | gauge | 1 while `BackingTracksReady` is `True`, otherwise 0. A `Studio` without backing tracks doesn't have it |
| `studio_mixer_ready{mixer}` | gauge | 1 while the `Mixer` is `Ready`, otherwise 0 |
| `studio_mixer_reachable{mixer}` | gauge | 1 while the mixer answers over the network, otherwise 0. A mixer that is off is 0, so don't alert on it alone |
| `studio_reconcile_duration_seconds{kind}` | histogram | how long the operator took to bring the status of one `Studio` or `Mixer` up to date |
| `studio_reconcile_errors_total{kind}` | counter | status writes of a `Studio` or a `Mixer` that failed |
| `studio_watch_restarts_total{kind}` | counter | watches that the API server closed and the operator opened again, by the kind that they watch |
| `liken_build_info{component, version}` | gauge | the release that the operator runs, always 1 |

If you run several replicas, only the pod that holds the `Lease` has the
gauges of a `Studio` and a `Mixer`. The levels of a mixer's inputs aren't
metrics, and the operator doesn't read them.
