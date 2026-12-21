# 21, Request a pull on any verified webhook

Proposed and built on 2026-12-20.

A wiki edit can change a Git tree without producing a push event.
A forge may name the repository that owns the wiki and omit the wiki's
clone URL and branch. Guessing either one can leave the checkout stale.
The person mounting the wiki already knows both.

A read-only PersistentVolume will choose which deliveries request a
pull with `webhookMode`. The default, `push`, will keep the repository
and ref checks from plan 12. With `any`, the volume must name a
`webhookSecret`. Every delivery verified with that Secret in the claim's
namespace will request a pull of the volume's configured URL and ref.
Give unrelated sources separate Secrets. The sender may filter events
before delivery. The driver will need no list of forge events.

One delivery can match both kinds of volume. A verified body that
cannot describe a push will still get a bad request response when
no volume accepts it. The existing request size limit, signature checks,
pull intervals and retry rules will apply to both modes.

Tests will send wiki edits and pushes to volumes sharing a Secret,
check which pull requests reach the nodes, and exercise invalid
settings, bad signatures and unrelated claims. A drill will compare
the mounted files before and after a verified event.

## What the lab measured

In Minikube, a pod mounted a Gitea 28.5.0 wiki with `pull: on-demand`
and `webhookMode: any`. Gitea sent a wiki event for each change. Each
delivery marked one volume. From the start of the API request, the
pod saw the edit in 0.77 seconds and a new page in 0.70 seconds.
Deleting that page immediately took 10.04 seconds to reach the pod.
The node waits at least 10 seconds between demanded pulls by default.

In a separate drill, two volumes shared a Secret. A bad signature
returned 401 and marked neither volume. A signed wiki event marked
only the wiki. A matching push marked both volumes.
