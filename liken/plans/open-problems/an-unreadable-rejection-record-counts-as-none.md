# An unreadable rejection record counts as none

Open bug, recorded on 2026-11-18. Unit tests reproduced both effects
on 2026-11-19.

When init cannot read the record of a document it rejected at boot,
the boot record shows no rejection and the console gives no reason.
When machine-operator cannot read the same record, it can stage the
rejected document again and reboot into it.

## The evidence

`ManifestStore.LoadRejection` in [`machine/staging.go`](../../machine/staging.go)
returns an error when the file cannot be read or `yaml.UnmarshalStrict`
cannot decode it. Both init and machine-operator discard that error.

In init, the following functions copy the stored rejection into the
boot record so the `Machine` status keeps showing why a document was
refused. Each assigns the error to `_`, even though nearby reads such
as `LoadStaged` print their errors.

- `loadManifestCandidates` in `init/manifests.go` reads the `Machine`
  manifest's rejection.
- `chooseCluster` in `init/cluster.go` reads the `Cluster` document's
  rejection.
- `settleSystemRelease` in `init/proving.go` reads the system release's
  rejection.
- `chooseRegistryCredentials` in `init/registries.go` reads the
  registry credentials' rejection.

In `machine-operator/`, `reconcile.go`, `cluster.go`, `release.go` and
`registries.go` read the same records. A failed read leaves the
rejection nil. For example, `decideConvergence` in `converge.go` blocks
a spec only when the rejection is present and its hash matches the
spec's hash. Without the record, it can stage that spec for the next
boot.

## The reproduction

### At boot

A unit test wrote a credentials `rejection.yaml` with a field that
`Rejection` does not have, read init's console stream from a file, and
called `chooseRegistryCredentials`. It asserted that the boot record
holds a rejection or that the console has a line about the record, and
failed with:

```
with a rejection record that does not decode, the boot record has no rejection and the console has "", want a line about the record
```

### When the operator stages the document

A unit test ran `convergeRegistryCredentials` against a fake API server
whose credentials `Secret` differs from what the machine booted with,
to learn the hash of the declared document. Then it wrote a
`rejection.yaml` with that hash and a field that `Rejection` does not
have, so `yaml.UnmarshalStrict` refuses it, and ran the same pass
again. It asserted that the pass stages nothing, and failed with:

```
with a rejection record that does not decode, the pass stages the document (False/RestartRequested), want nothing staged
```

With the same record and no extra field, the pass staged nothing.
The tests are not in the tree, because a failing test cannot land on
`main`. They confirm both effects for the credentials document. The
callers for the other documents discard the error in the same way.

## What a fix has to decide

When init cannot read a rejection record, should it only print the
error on the console, or should it also report the error in status?
For example, the rejection reason could say that the record could
not be read.

When the operator cannot read the record of an earlier rejection,
what does the pass do?

- Report the condition as `Unknown`, and stage nothing until the
  record reads.
- Treat the record as present, and report `RejectedLastBoot`, so the
  document is not tried again until a person changes it.

Each decision applies to every document with a rejection record.
