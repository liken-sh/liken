---
title: Metrics
weight: 60
toc: true
---

# Metrics

The operator and the media browser each serve Prometheus metrics on
port 9200, and the Corrosion agent of each durable copy of the catalog
and of the progress store serves its own on its own telemetry port,
under [liken milestone
65](https://github.com/liken-sh/liken/blob/main/plans/completed/65-prometheus-metrics.md)'s
contract. The base applies with no Prometheus in the cluster. An owner
who runs the prometheus-operator adds the `deploy/monitoring` component
beside the base, which has a `PodMonitor` for the operator, the media
browser, the catalog copies, and the progress copies.

| Component | Metric | Type | Why |
| --- | --- | --- | --- |
| library-operator | `liken_build_info{component, version}` | gauge | the release each process runs, always 1 |
| library-operator | `library_reconcile_duration_seconds{kind}` | histogram | how long one reconcile pass over one object took |
| library-operator | `library_reconcile_errors_total{kind}` | counter | reconcile passes that ended in an error |
| library-operator | `library_watch_restarts_total{kind}` | counter | watches the API server closed that the operator reopened |
| library-operator | `library_run_duration_seconds{library, worker}` | histogram | a worker whose run got slow |
| library-operator | `library_run_last_success_timestamp_seconds{library, worker}` | gauge | a worker that stopped finishing |
| library-operator | `library_items{library, kind}` | gauge | catalog size over time |
| library-operator | `library_fact_gap{library, fact}` | gauge | a fact whose gap never closes |
| library-operator | `library_titles_placements{library, kind, count}` | gauge | the placements of the last placing of the end titles (`placed`), the sure ones (`sure`), and the readings with no end titles (`none`) |
| library-operator | `library_attempts_total{library, fact, result}` | counter | a fact that stopped finding anything |
| library-operator | `library_provider_requests_total{library, provider, status}` | counter | a provider that started refusing |
| library-operator | `library_provider_request_seconds_total{library, provider}` | counter | the time one provider costs a run |
| library-operator | `library_trailer_fetches_total{library, site, result}` | counter | a site whose downloads started failing |
| library-operator | `library_trailer_fetch_bytes_total{library, site}` | counter | what a library's trailers cost the volume |
| library-operator | `library_gossip_certificate_requests_total{outcome, reason}` | counter | the agents' certificate requests that the signer issued, denied, or failed. `outcome` is `issued`, `denied`, or `failed`, and `reason` is the reason of a denied or failed request and empty for an issued one |
| library-operator | `library_gossip_ca_not_after_timestamp_seconds` | gauge | when the gossip CA that signs now expires, as a Unix time |
| library-operator | `library_gossip_ca_rotation_step{step}` | gauge | the step of a [CA rotation](/docs/guides/gossip-ca/#a-rotation): 1 for the current step of `Steady`, `Publishing`, and `Retiring`, and 0 for the others |
| media-browser | `library_browser_frame_seconds` | histogram | the covered-spin problem as a graph |
| media-browser | `library_browser_art_cache_bytes` | gauge | the RSS problem as a graph |
| media-browser | `library_browser_dialogue_videos` | gauge | how many videos a search finds by what is said in them |
| media-browser | `library_browser_dialogue_pending_videos` | gauge | videos whose subtitle file is not in the index: not read yet, not readable, or older than the catalog says. A count that stands still is a file or a volume to look at |
| media-browser | `library_browser_dialogue_volume_short` | gauge | 1 while the volume of the dialogue index has less than 512 MiB free, so the index does not grow. With `library_browser_dialogue_videos` at 0, the index is deleted |
| media-browser | `library_browser_dialogue_library_hung{library}` | gauge | 1 while a read of a library's volume does not come back, so its new subtitle files are not indexed |
| media-browser | `library_browser_store_rows{store, table}` | gauge | how many rows of a table this screen's copy has. `store` is `catalog` or `progress` |
| media-browser | `library_browser_store_expected_rows{store, table}` | gauge | how many rows the store's first durable copy has in the table. A screen whose rows stay below this has a copy that stopped filling |
| catalog | upstream `corro_*` | upstream | sync and change health |
| progress | upstream `corro_*` | upstream | sync and change health of each durable copy of the progress store |
| catchup | `library_store_copy_state{state}` | gauge | which catch-up state a durable copy is in: 1 for its state and 0 for the others, so a copy in `GapsNoPeerHolds` or `NotQuiet`, which reads ready, can still be found |

Each durable copy of a store of two or more copies runs a `catchup`
container that serves `library_store_copy_state` on port 8790, the port
named `catchup`, which the catalog and progress `PodMonitor`s scrape.
The catalog guide lists the
[states](/docs/guides/catalog/#when-a-copy-has-caught-up). The progress
agent of each durable copy opens Corrosion's metrics on port 9091,
named `progress-corro`, because its `catchup` container reads the
agent's sync counters there, and the progress `PodMonitor` scrapes it.
A screen pod's progress agent opens none.

The media browser sets the two `library_browser_store_` metrics when it
counts its copy: when new [totals](/docs/reference/bus/#the-totals-of-a-store)
arrive, and after the copy changes while it lacks rows. It counts at most
once in 2 seconds while the copy fills, once a minute when at most 0.1
percent of the rows are missing, and once in 10 minutes while a film plays.
A copy that stops filling is counted less and less often, down to once in
10 minutes. A screen that has 97 percent or more and stopped filling draws
no mark, so its missing rows show only here. Both metrics are absent until
the browser has the totals. A browser compares only the tables that its copy
has too. To find the screens whose catalog is not whole, compare the sums:

```promql
sum by (pod) (library_browser_store_rows{store="catalog"})
  / sum by (pod) (library_browser_store_expected_rows{store="catalog"}) < 0.999
```

The `worker` label names the runs row a run wrote. `scan` is a full
walk and `rescan` a walk of the folders webhooks named, each timed from
the walk's start to its end. `enrich` is the whole of a `Library`'s
`Job`, from the start its close container writes to the hand-off, so it
covers the walk and every phase. `webhooks` is the post of a walk to
the addresses of `spec.webhooks`, which the close container sends after
its hand-off. `cleanup` is the sweep of a deleted `Library`. The counters read the tallies every phase container writes,
and they carry no worker.

```yaml
resources:
  - https://github.com/liken-sh/liken//library-operator/deploy?ref=<ref>
components:
  - https://github.com/liken-sh/liken//library-operator/deploy/monitoring?ref=<ref>
```
