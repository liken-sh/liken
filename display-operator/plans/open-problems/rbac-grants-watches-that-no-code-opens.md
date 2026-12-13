# RBAC grants watches that no code opens

Open bug, recorded on 2026-11-18. On 2026-11-19 the operator had
no watch on `ResourceClaim`, and the API had no watch on the
`display-api-ca` `ConfigMap`. On 2026-12-05 the API signer began
watching that `ConfigMap` through `trustAnchor.follow` in
`trustanchor.go` (`c675a23c4`). The unused grant on `ResourceClaim`
remains.

`deploy/rbac.yaml` grants the operator `get`, `list`, and `watch` on
`resourceclaims` in every namespace. The watch grant lets the
operator follow changes to every claim in the cluster, even though
it only reads claims on demand.

## Evidence

- `listResourceClaims` in `claimholders.go` lists claims.
- `GetResourceClaim` in `dra.go` reads one claim. The caller in
  `claimholders.go` explains why the operator does not watch claims.
- The comment above the `resourceclaims` rule describes the reads
  and lists. No code opens a watch on this resource.

## What would confirm it

Remove `watch` from the `resourceclaims` rule on the lab fleet.
Run the operator through a claim and a restart, and check the logs
for a `forbidden` error.

## What a fix has to decide

Does a planned watch need the grant, or can we remove it?
