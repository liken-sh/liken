---
name: install
description: "Install studio-operator and the Studio and Mixer resource definitions from its kustomize base, check that it runs, and upgrade or remove it. Use when a cluster needs Studio or Mixer objects, when kubectl reports no resource type studios, or when the operator does not start."
---

This skill is the guide at https://liken.sh/studio/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

You install the resource definitions and the operator from the
kustomize base in the operator's `deploy/` directory. The base puts
the operator in the `liken-system` namespace. You need:

- `kubectl` with cluster-admin rights.
- [`audio-operator`](https://liken.sh/audio/docs/guides/install/), which
  publishes your audio interface as a `Source`.
- A `DeviceClass` for capture devices. `audio-operator`'s guide shows
  how to create one named
  [`audio-source`](https://liken.sh/audio/docs/guides/install/#2-the-device-classes),
  and the examples in this manual use that name. If you record the
  studio, create the class that
  [allows realtime priority](https://liken.sh/audio/docs/guides/install/#allow-realtime-priority)
  too, and name it in `class` instead. Without it, a recorder can lose
  audio while the machine is busy.

The example selectors in this manual find a USB interface by its
`vendor` and `product` attributes. Your version of `audio-operator` has
to publish both. To check, plug in the interface and list the devices:

```sh
kubectl get resourceslices -o jsonpath='{range .items[?(@.spec.driver=="audio.liken.sh")].spec.devices[*]}{.name}{"\t"}{.attributes.vendor.string}{"\t"}{.attributes.product.string}{"\n"}{end}'
```

The line of a USB interface ends with two IDs of four digits, such as
`1397` and `00d4`. If its `vendor` is empty, upgrade `audio-operator`.

If `audio-operator` isn't installed yet, `studio-operator` still
starts. Each `Studio` and `Mixer` then has `Ready=False` with the
reason `SourceKindMissing`. After you install `audio-operator`, it can
take 5 minutes until `studio-operator` notices.

If you play synthesizers over MIDI, you can also install
[`midi-operator`](https://liken.sh/midi/docs/guides/install/), and join
their notes to their sound [in the
`Studio`](https://liken.sh/studio/docs/guides/describe-the-wiring/#add-an-instrument-that-plays-over-midi).
A studio without them doesn't need it.

## Apply the base

Add the base to your own kustomization, and pin `<ref>` to a release
tag so that every apply installs the same definitions and the same
operator image:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - https://github.com/liken-sh/liken//studio-operator/deploy?ref=<ref>
```

Apply it with `kubectl apply -k` and the directory of your
kustomization. The base contains:

- the `Studio` resource definition, which is namespaced, and the
  `Mixer` resource definition, which is cluster-scoped;
- the `studio-operator` `ServiceAccount` and its `ClusterRole`, which
  let the operator read every `Studio`, `Mixer`, `Source`,
  `DeviceClass`, and `ResourceSlice`, and every `MidiPort`,
  `MidiConnection`, and `Synthesizer` of `midi-operator`, write the
  status of each `Studio` and `Mixer`, and post `Event`s;
- a `ValidatingAdmissionPolicy` and its binding, both named
  `studio-mixer-commands`, which let a program [mute an
  input](https://liken.sh/studio/docs/guides/mute-an-input/#let-a-program-mute-inputs) and change
  nothing else in the status of a `Mixer`;
- a `Role` in `liken-system` that lets the operator create, read, and
  renew the `Lease` named `studio-operator`;
- the `studio-operator` `Deployment`, with one replica.

The pod runs as an unprivileged user and claims no device. It connects
to each mixer over your network with UDP port 10024. If a
`NetworkPolicy` of yours restricts egress from `liken-system`, allow
that port, and DNS if you give a mixer's address as a host name.

## Check that it runs

```sh
kubectl -n liken-system rollout status deployment/studio-operator
kubectl get studios,mixers -A
```

The second command prints `No resources found` until you declare one.
Continue with [Connect a mixer](https://liken.sh/studio/docs/guides/connect-a-mixer/), or with
[Describe the wiring](https://liken.sh/studio/docs/guides/describe-the-wiring/) if your
interface isn't a mixer.

You can run more than one replica. Only the copy that holds the
`Lease` connects to the mixers and writes status, and the others wait
to take it over. To see which pod leads, run
`kubectl -n liken-system get lease studio-operator`.

## Collect metrics

The operator serves Prometheus metrics on port `9200`. If you run the
prometheus-operator, add the component `deploy/monitoring` to your
kustomization, for a `PodMonitor` and a Grafana dashboard:

```yaml
components:
  - https://github.com/liken-sh/liken//studio-operator/deploy/monitoring?ref=<ref>
```

[Metrics](https://liken.sh/studio/docs/reference/metrics/) lists every series.

## Run a development build

Every push to `main` publishes a development build of the image. Set
`<ref>` in the base URL to the commit, and set the image tag to the
build's tag with an `images` entry in your kustomization:

```yaml
images:
  - name: ghcr.io/liken-sh/studio-operator
    newTag: <tag>
```

## Remove the operator

Delete the `Deployment` to stop the operator. Each `Studio` and
`Mixer` keeps its last status, which no longer follows changes.

```sh
kubectl -n liken-system delete deployment/studio-operator
```

Delete the base to remove the definitions too. That deletes every
`Studio` and every `Mixer`.

The operator creates its `Lease` itself, so the base does not include
it, and it stays after you delete the base. Delete it with
`kubectl -n liken-system delete lease studio-operator`.
