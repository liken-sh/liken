# k3s's gateway-api-crd chart retries forever

Open problem on clusters with the `helm` feature enabled. The k3s
release in [`k3s/VERSION`](../../k3s/VERSION) still ships the affected
`gateway-api-crd` HelmChart. Without `helm`, `DisabledComponents` in
[`cluster/features.go`](../../cluster/features.go) disables that chart.

On an affected cluster the chart's install Job fails, and with the
chart's `failurePolicy: retry` it is recreated every few seconds for as
long as the cluster runs. Each failed try writes a helm release Secret,
so the loop grows etcd's database with no error that any node, pod, or
Flux condition reports.

## The evidence

The release that brought the loop used k3s v1.37.3+k3s1, pinned
in `eff6f6035`. The packaged manifest at
`/var/lib/rancher/k3s/server/manifests/gateway-api-crd.yaml` sets both
`takeOwnership: true` and `forceConflicts: true` on chart 1.7.1. For a
chart with `takeOwnership`, helm-controller sets the Job's
`SERVER_SIDE` to `false`, and passes `FORCE_CONFLICTS` through. The
`get_ssa_args` function in klipper-helm `v0.14.0-build20261106`
should drop `--force-conflicts` when server-side apply is off, but it
compares with `==` where it needs `=~`, so the Job runs:

```
helm upgrade --take-ownership gateway-api-crd ... --server-side=false --force-conflicts=true
```

and helm refuses it:

```
invalid client update option(s): forceConflicts enabled when serverSideApply disabled
```

On 2026-12-07 a home cluster and a two-machine testbed both rolled to
the release that brought this k3s, and both started the loop at once.
On the home cluster the Job was recreated about every 15 seconds, the
release reached revision 248 in 25 minutes, each failed revision's
Secret held about 870 KB, and etcd's database grew from 266 MiB to
402 MiB in those 25 minutes. Helm keeps only ten revisions, so the
Secrets stay few. The growth is in etcd's history of them, which
compaction frees and only a defrag returns to the disk. The Gateway
API CRDs stayed at the previous chart's v1.6.3, so nothing that uses
them broke. No alert fired. The loop showed only in the event stream
and in `kube_job_created`.

Upstream:

* the bug: https://github.com/k3s-io/helm-controller/issues/367
* the k3s reports: https://github.com/k3s-io/k3s/issues/15097,
  https://github.com/k3s-io/k3s/issues/15100,
  https://github.com/k3s-io/k3s/issues/15101
* the fix, open when checked on 2026-12-07 and merged later that day:
  https://github.com/k3s-io/klipper-helm/pull/151

## The workaround

A `HelmChartConfig` of the same name overrides the chart's
`forceConflicts`, and k3s never rewrites it:

```yaml
apiVersion: helm.cattle.io/v1
kind: HelmChartConfig
metadata:
  name: gateway-api-crd
  namespace: kube-system
spec:
  forceConflicts: false
  failurePolicy: retry
```

`failurePolicy` must be stated. The HelmChartConfig CRD defaults it to
`reinstall`, and a reinstall of this chart deletes the Gateway API CRDs
and every object of their kinds. With the override applied, the next
Job upgraded the release to chart 1.7.1 in seven seconds, the CRDs
moved to v1.7.0, and the Job was not recreated again.

## The fix

The fix is upstream: a k3s release that ships klipper-helm with
#151. When liken moves to that release, each cluster that applied the
workaround can delete its HelmChartConfig. Until then, an affected
cluster keeps retrying the upgrade until its operator applies the
workaround.

## The design question

This needs the maintainer's decision.

**Whether liken should apply the workaround itself.** liken already
elects k3s's bundled components through `features`, so it could write
this HelmChartConfig beside the HelmChart it overrides, and remove it
again with the k3s that fixes the bug. That stops the loop on every
cluster without each operator finding it, but it puts a k3s workaround
in liken that has to be tracked and taken out.

**Whether a release should check for this kind of loop.** The loop
showed no failing condition anywhere. A check after a testbed rollout
that every `helm-install-*` Job in `kube-system` completed and stayed
completed would have caught it before the release reached another
cluster, and so would an alert in the monitoring component on the
rate of `kube_job_created` changes for those Jobs.
