# The screen is dark while its new image downloads

Recorded on 2026-12-22. It was seen on a home cluster on that day, and
no fix is chosen.

An upgrade of `recording-operator` replaces the screen's pod. The old
and the new pod can't have the monitor and the keyboard at the same time,
so the `Deployment` has the strategy `Recreate` (`newScreenDeployment`
in `screenpod.go`), and it deletes the old pod first. The kubelet
downloads the new images only after the scheduler has placed the new
pod. So the time without a screen includes the download. The container
that reads the keyboard has a small image and starts first, so the space
bar can work while the monitor is still dark. Someone who presses it then
can't see whether a session started. A session that runs goes on.

The install guide says that the monitor shows nothing during the
restart, and to upgrade between sessions. A cluster that follows
releases by itself upgrades at any time.

## Evidence

On 2026-12-22, the download of `recording-operator-screen`, 83 MB, took
1 minute 59 seconds, and the monitor was dark for about 2 minutes. A press
of the space bar in that time created a session. The machine's network was
slow at the time.

## Possible remedies

- **Download first.** The operator creates a pod without the claim on the
  same node, with the new images, and changes the `Deployment` when that
  pod has run. The time without a screen is then a restart of the pod.
  The operator has to handle a download that never succeeds.
- **Wait for the end of the session.** The operator changes the
  `Deployment` only while no session runs. The screen is still dark
  between sessions, for as long as the download takes, and a studio that
  records all day upgrades late.

The two can be combined.

## The question

May an upgrade of the screen wait until no session runs, and for how
long at most?
