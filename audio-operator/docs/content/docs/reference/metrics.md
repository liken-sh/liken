---
title: Metrics
weight: 40
toc: true
---

# Metrics

The operator serves Prometheus metrics at `/metrics` from three
workloads, following `liken`'s
[shared metrics contract](https://github.com/liken-sh/liken/blob/main/plans/completed/65-prometheus-metrics.md).

* The `operator` container of the `audio-operator` `DaemonSet` runs on
  every node with a sound card or a Bluetooth radio, and serves plain
  HTTP on port 9200.
* The `capture` container of the `audio-capture` `DaemonSet` runs on
  every node that is not labeled `liken.sh/sound: absent` or
  `audio.liken.sh/sound-card: none`, and serves plain HTTP on port
  9200, which it names `metrics`. Its taps are on port 9201, which requires the client
  certificate of `audio-api`, so a scrape does not use that port.
* The `audio-api` `Deployment` runs once for the cluster and serves
  plain HTTP on port 9200.

The base installs without Prometheus. If your cluster runs the
prometheus-operator, add the `deploy/monitoring` component beside the
base. It has a `PodMonitor` for each workload.

Each workload also sets `liken_build_info{component, version}` to 1.
The `component` label is `audio-operator`, `audio-capture`, or
`audio-api`.

| Component | Metric | Type | What it shows |
| --- | --- | --- | --- |
| audio-operator | `audio_endpoint_connected{endpoint}` | gauge | 1 while the endpoint's physical link is present |
| audio-operator | `audio_endpoint_ready{endpoint}` | gauge | 1 while PipeWire has a node for the endpoint |
| audio-operator | `audio_endpoint_claimed{endpoint}` | gauge | 1 while a claim has the endpoint. Alert on an endpoint that is claimed and not ready |
| audio-operator | `audio_observation_valid{source}`, `audio_observation_last_success_timestamp_seconds{source}` | gauge | whether the last read of PipeWire or BlueZ succeeded, and when a read last succeeded. The `source` label is `pipewire` or `bluez` |
| audio-operator | `audio_control_failures_total{operation}` | counter | writes to hardware that failed. The `operation` label is `volume`, `control`, or `codec` |
| audio-operator | `audio_reconcile_duration_seconds{kind}` | histogram | how long one reconcile pass of one `Sink` or `Source` took. The `kind` label is `Sink` or `Source` |
| audio-operator | `audio_reconcile_errors_total{kind}` | counter | reconcile passes that ended in an error |
| audio-operator | `audio_kubernetes_requests_total{operation}` | counter | attempts to `read` or `write` through the operator's direct Kubernetes client, including retries. The counter excludes cache reads and the informers' lists and watches |
| audio-operator | `audio_watch_restarts_total{kind}` | counter | watches of `Sink`s, `Source`s, or the node's `ResourceSlice` that the API server closed and the operator opened again |
| audio-capture | `audio_capture_ready` | gauge | 1 while the capture pod can read the leaf that the kubelet wrote for it, and can serve a tap |
| audio-capture | `audio_captures_active{aspect}` | gauge | taps running on the node now. The `aspect` label is `audio` |
| audio-capture | `audio_capture_bytes_total{aspect,format}`, `audio_capture_seconds_total{aspect,format}` | counter | the bytes of sound that the taps sent, and the seconds that they kept streams open. The `format` label is `wav`, `flac`, or `opus` |
| audio-capture | `audio_capture_failures_total{reason}` | counter | taps that failed. The `reason` label is `connect`, `target`, `wrong-target`, `encoder`, `limit`, or `certificate`. `certificate` counts a read of the pod's leaf that failed |
| audio-api | `audio_api_requests_total{route,method,status}` | counter | requests that the API served |
| audio-api | `audio_api_request_seconds{route}` | histogram | time from the request to the response headers |
| audio-api | `audio_api_streams_active{aspect}` | gauge | capture streams that the API is relaying now |
| audio-api | `audio_api_certificate_expiry_seconds` | gauge | the time when the leaf that the API signed for itself expires, in seconds since the epoch. The API signs a new leaf after two thirds of its lifetime |
| audio-api, audio-capture | `audio_tls_handshakes_total{listener,group}` | counter | TLS handshakes that completed. The `listener` label is `api` for the API's public port and `capture` for a capture pod's port 9201. The `group` label is the negotiated key exchange group by its IANA name, such as `X25519MLKEM768` or `x25519` |
| audio-api, audio-capture | `audio_tls_handshake_failures_total{listener}` | counter | TLS handshakes that did not complete, such as one from a client that offers no group of `TLS_KEY_EXCHANGE_GROUPS`, or a client certificate that the listener refuses |

To add the monitoring component, reference it from your `kustomize`
file:

```yaml
resources:
  - https://github.com/liken-sh/liken//audio-operator/deploy?ref=<version>
components:
  - https://github.com/liken-sh/liken//audio-operator/deploy/monitoring?ref=<version>
```
