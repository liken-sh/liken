# A live change can prove a document the machine did not apply

Open bugs, recorded and reproduced with unit tests on 2026-12-14 at
`b673d51a1`. During a module load, the proven manifest can move ahead
of the running machine. After a k3s restart, the opposite can happen.
The running machine reports that it dropped its registry credentials,
but the next boot selects the old ones again.

## Evidence

- `moduleLoader.apply` reads the staged manifest A, computes its hash
  and loads its modules (`init/liveload.go:68–137`). During the load,
  `machine-operator` can stage B (`machine-operator/staging.go:47–52`).
  `ManifestStore.Promote` renames whatever now occupies `staged.yaml`
  (`machine/staging.go:199–206`). So `init` promotes B and reports A
  in `boot/manifest` (`init/liveload.go:139–164`). This race starts
  **after** the read. The [missing check for resource limits](a-live-load-promotes-a-spec-that-changes-rlimits.md)
  affects a change that arrives **before** the read.
- With no mirrors and the embedded registry off, removing the last
  entry removes `registries.yaml`. `renderRegistriesConfig` returns
  `false` both on successful removal and on a write error
  (`init/registries.go:186–202`). On `READY=1`, `restartState.complete`
  skips promotion in both cases but publishes the new hash
  (`init/restart.go:192–205,224–242`).
- A matching hash makes the operator withdraw the staged document
  (`machine-operator/registries.go:164–174` and
  `machine-operator/staging.go:30–38`). With no stage left,
  `chooseRegistryCredentials` reads the old proven document
  (`init/registries.go:86–113`). [How a change reaches a machine](../../docs/content/docs/concepts/how-liken-works.md#L196-L202)
  assumes the promotion succeeded.

The comment above `settleClusterLifecycle` in
`machine-operator/cluster.go:318–320` places publication before the new
k3s starts. Run `go test -run '^TestARestartWritesItsFactsWhenTheNewK3sIsReady$' ./init`
from `liken/` to see the actual order. The supervisor waits for the
new process to report readiness before it publishes the facts.

## The reproduction

Each case used a temporary test in `init` with the package's fixtures.
Run each with `go test -race -count=1 -run '^TestName$' ./init` from
`liken/`, replacing `TestName` with the name of the test.

### Replace the manifest while a driver loads

Start A with `liveLoadable()` and set its modules to `[]string{"zebra"}`.
Call `liveLoadFixture(t, a, nil)` and `fakeModuleTree(t, base, "zebra")`.
Make B by adding `rlimits.nofile` set to `"1048576"` to a copy of A.
Get B's staged bytes from a second `liveLoadFixture`. Replace
`finitModule` for the test with a function that calls
`store.WriteStaged` on A's store with B's bytes and returns that error.
Call `loader.apply` with A's hash. Assert that `store.LoadProven()`
does not hash to B. Read the reported hash with `bootManifestRecord`.

```text
--- FAIL: TestReviewApplyProvesOnlyWhatRan (0.00s)
    boot_review_test.go:48: promoted unapplied B 7f71f61ffea4 while reporting 34319e163060, A was 34319e163060
```

### Remove the last registry entry

Use `newRestartFixture(t)`, `registriesTempPath(t)` and the real
`renderRegistriesConfig` in `f.state.renderRegistries`. Promote the
document from `f.stageCredentials(t)`, set `f.state.credsHash` to its
hash, and load and render the proven credentials. Stage the bytes of
`machine.RenderRegistryCredentials(nil)`. Call `f.state.apply` with
an empty restart intent, then `f.state.complete()` to simulate readiness.
Check that the boot facts name the empty document. Simulate the
operator's cleanup with `store.WithdrawStaged()`. Call
`chooseRegistryCredentials(f.root, true, &boot)` with a fresh boot
record. Assert that the old hash does not return.

```text
--- FAIL: TestReviewRemovalSurvivesNextBoot (0.00s)
    boot_review_test.go:103: after removal and READY the next boot selects the old document
```

### Fail the write

In a fresh restart fixture, point `registriesConfigPath` into a
missing directory and use the real renderer again. Stage one entry
with `f.stageCredentials(t)`, apply and complete the restart. Assert
that `f.state.tree.Read()` does not report the staged hash in
`Boot.CredentialsHash`.

```text
--- FAIL: TestRecordFailedRender (0.00s)
    record_test.go:80: advertised the staged hash after the file write failed
```

The tests are not in the tree, because failing tests cannot land on
`main`.

## What a fix has to decide

When B replaces A in flight, should the machine retain A as proven
or keep the previous fallback until B runs? A store can keep the
applied bytes separately or serialize replacement and conditional
promotion under a lock that both programs take. Checking the hash
and then renaming without that lock still leaves a race.

For registry settings, should a render failure defer the entire
restart or only the credentials change? Either choice needs to
distinguish a successful removal from a failed write and report
which settings k3s actually read.
