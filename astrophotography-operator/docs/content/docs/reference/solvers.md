---
title: Solver
weight: 105
toc: true
---

<!-- Generated from deploy/solvers-crd.yaml by crdref. Do not edit. -->

# `Solver`

A `Solver` plate-solves the frames of the targets in its namespace whose `spec.centering.solver` is the name of this `Solver`. `astrophotography-operator` runs one pod for it with `plate-solver` and the star catalog in `spec.catalog`, and a `Service` for that pod. An outbox pod beside each reservation's outbox finds the stars in each frame, so the solver receives a list of stars and never the frame itself.

## spec

The star catalog of the solver, and how far it searches.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--catalog"></span>`catalog` | [object](#speccatalog) | yes | The star catalog that the solver matches frames against. |
| <span id="spec--search"></span>`search` | [object](#specsearch) | no | How far from the expected center the solver searches. The operator first asks for a search within the first radius around the position where the frame should point. When the frame does not solve, it tries each next radius. One search can take 60 seconds of every CPU that the solver can use, which delays the solves of the other telescopes. |

### spec.catalog

The star catalog that the solver matches frames against.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="speccatalog--image"></span>`image` | string | yes | An image that has a catalog in the file `/catalog.bin`, such as `ghcr.io/liken-sh/star-catalog-standard:<version>`. The solver's pod mounts it as a volume. There is no default, because the license of the data in our catalogs doesn't allow commercial use. The guide [Set up a solver](../../guides/set-up-a-solver/) helps you choose one, or build your own. |

### spec.search

How far from the expected center the solver searches. The operator first asks for a search within the first radius around the position where the frame should point. When the frame does not solve, it tries each next radius. One search can take 60 seconds of every CPU that the solver can use, which delays the solves of the other telescopes.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specsearch--radii"></span>`radii` | []number | no | The search radius of each attempt, in degrees, in the order that the operator tries them. The default is `[2, 5]`. |

## status

The state that `astrophotography-operator` reports. Only the operator writes it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--observedgeneration"></span>`observedGeneration` | integer | no | The `metadata.generation` of the spec that the status reflects. |
| <span id="status--endpoint"></span>`endpoint` | [object](#statusendpoint) | no | The solver's `Service`. It is set while the pod is ready. |
| <span id="status--catalog"></span>`catalog` | [object](#statuscatalog) | no | The catalog that the solver has open, from the header of its file. It is set while the pod is ready. |
| <span id="status--conditions"></span>`conditions` | [\[\]object](#statusconditions) | no | `Ready` is `True` with the reason `Loaded` when the solver's pod is ready and has its catalog open. Otherwise it is `False` with the reason `NoCatalog`, `CatalogPullFailed`, `CatalogNotMounted`, `CatalogNotOpened`, or `PodNotReady`. |

### status.endpoint

The solver's `Service`. It is set while the pod is ready.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusendpoint--service"></span>`service` | string | yes | The name of the `Service`. |
| <span id="statusendpoint--host"></span>`host` | string | yes | The DNS name of the `Service` in the cluster. |
| <span id="statusendpoint--port"></span>`port` | integer | yes | The `Service`'s port. |

### status.catalog

The catalog that the solver has open, from the header of its file. It is set while the pod is ready.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statuscatalog--release"></span>`release` | string | no | The release of ESA's Gaia mission that the stars come from, such as `DR4`. It is missing for a catalog of a release that `plate-solver` doesn't know. |
| <span id="statuscatalog--limitingmagnitude"></span>`limitingMagnitude` | number | yes | The faintest magnitude that the catalog can have. Two catalogs with the same limit can differ in `stars`, because a smaller one keeps only the brightest stars of each part of the sky. |
| <span id="statuscatalog--stars"></span>`stars` | integer | yes | The number of stars. |

### status.conditions[]

One condition, in the shape of `metav1.Condition`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusconditions--type"></span>`type` | string | yes | The type of the condition, such as `Ready`. |
| <span id="statusconditions--status"></span>`status` | string | yes | Whether the condition is met: `True`, `False`, or `Unknown`. One of: `True`, `False`, `Unknown`. |
| <span id="statusconditions--observedgeneration"></span>`observedGeneration` | integer | no | The `metadata.generation` of the spec that the condition reflects. |
| <span id="statusconditions--reason"></span>`reason` | string | yes | A one-word CamelCase reason for the status. |
| <span id="statusconditions--message"></span>`message` | string | yes | A message for a person that gives details of the reason. It can be empty. |
| <span id="statusconditions--lasttransitiontime"></span>`lastTransitionTime` | string | yes | When `status` last changed. A write that sets the same `status` keeps this time. |
