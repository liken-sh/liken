# `init` can finish with a child while its I/O still runs

Open bugs, reproduced on 2026-12-14 at `b673d51a1`. A test of
`wpa_supplicant` sometimes ends while a goroutine still waits for the
control socket. The k3s supervisor can lose the last lines that would
explain why k3s exited.

## Evidence

- `supplicantProcess.watch` starts `attach` in a goroutine and can
  return on stop, cancellation or process exit without joining it
  (`init/wireless.go:344–405`). `waitForWPASocket` uses a separate
  background context (`init/wpactrl.go:243–285`). The test waits for
  `p.done` (`init/supplicant_test.go:203–252`), which signals the end
  of the loop alone. The [testing skill](../../../.agents/skills/testing/SKILL.md#L118-L130)
  explains why the test must wait for every goroutine.
- `teeOutput` gives `os/exec` one writer for both streams
  (`init/supervisor.go:41–51`). The reaper collects the exit status
  independently. On that status, `execK3s.release` closes the log
  (`init/k3ssupervisor.go:224–232,408–449`). The copier can still
  call `cappedLogFile.Write` (`init/logrotate.go:121–174`).
  `TestTeeOutputWritesTheLogFromOneGoroutine` calls `cmd.Run()`,
  which waits for the copy.

## The reproduction

### A late attachment

Run the existing tests from `liken/`. The failure is intermittent.

```sh
timeout 100s go test -race -count=200 -run '^Test(TheSupplicantStartsAgainAfterItDies|AFailedStartIsTriedAgainUntilOneSucceeds|AFailedStartNeverSignalsTheProcessThatAlreadyDied|CancellingThePlaneEndsTheLoop)$' ./init
```

The second process started, and the test stopped the supervisor.
The fake clock reported a goroutine left behind. The stack below is
abridged. The test did not establish that a radio disconnected.

```text
--- FAIL: TestAFailedStartIsTriedAgainUntilOneSucceeds (0.00s)
panic: deadlock: main bubble goroutine has exited but blocked goroutines remain [recovered, repanicked]
    waitForWPASocket       init/wpactrl.go:259
    (*wpaControl).attach   init/wpactrl.go:284
    (*supplicantProcess).watch.func1   init/wireless.go:388
```

### A late log write

In a temporary `init` test, open a capped log with a 256-byte limit.
Use `teeOutput` on a child that prints `last line` and a newline once.
Pass `io.Discard` as the console. Wrap the log in a writer that signals
when it receives the bytes and waits on a channel before forwarding
them. Start the command. Once the writer signals, collect the exit
with `cmd.Process.Wait()` so the copy stays blocked, as it can when
PID 1 reaps the process. Call `release()` on an `execK3s` with this
command and log. Unblock the writer and wait for it to finish.
Assert that the file contains the line.

```text
--- FAIL: TestRecordLog (0.01s)
    record_test.go:68: after process exit and log release got "", want the last line
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

How long can the supervisor wait for I/O when it must replace a child
or reboot? It could cancel and join the attachment on each process
exit, or let an older attempt finish and discard its result. The log
copier could own the file until it drains, with a deadline in case a
descendant keeps the pipe open. Only the reaper can wait for child
exit in PID 1.
