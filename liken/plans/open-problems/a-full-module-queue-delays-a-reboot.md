# A full module queue delays a reboot

Open bug, recorded and reproduced on 2026-12-14 at `b673d51a1`.
A module load can delay an unrelated reboot indefinitely. The
operator's reboot file exists, but the one goroutine that reads it
is waiting to deliver another module request.

## Evidence

- `init/main.go:451–483` gives the module loader a channel with room
  for one request. A load can block in `finitModule`
  (`init/modules.go:328`). Further passes can request the load again
  while the facts still show drift (`machine-operator/converge.go:356–360`
  and `machine-operator/staging.go:78–86`).
- `watchForOperatorIntents` calls `scanIntents` synchronously
  (`init/reboot.go:42–64`). It checks for a reboot first on each scan.
  A blocking send at `init/reboot.go:143,161` can prevent the next
  scan and delay cancellation. The release proving watch has its
  own path to the supervisor.

## The reproduction

In a temporary `init` test inside `synctest.Test`, substitute a buffered
wake channel for the result of `watchIntentDir`. Use `intentRecord(t)`,
a temporary directory and channels of capacity one. Leave the module
consumer stopped and fill its channel. Write a second request with
`machine.WriteModulesIntent`. Start `watchForOperatorIntents` in a
goroutine and call `synctest.Wait()` so the first scan blocks.

Call `machine.WriteRebootIntent` in the same directory, signal the
watch and call `synctest.Wait()` again. Assert that the reboot channel
holds one request. It was empty. Reading one module request let the
watch deliver the reboot and return.

```text
--- FAIL: TestRecordBlockedIntent (0.00s)
    record_test.go:43: no reboot delivered while the load queue was full
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

Can repeated requests collapse into one wakeup, or must each be
delivered? A worker could read its pending file on a wakeup and
acknowledge the exact change it applied. Separate readers could also
keep reboot delivery independent. A nonblocking send alone could lose
a request because the scan deletes the file before it sends.
