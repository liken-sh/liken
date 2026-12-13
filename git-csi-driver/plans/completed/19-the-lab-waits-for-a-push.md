# 19, The lab waits for a push

Proposed and built on 2026-12-13. The lab used the 2026.12.12-001
release and its published Git CSI driver.

## What a push proves

A driver Event can reach the lab before a side branch reaches the
forge. Watch the bare repository's refs and check Git for the branch
and its contents. The host needs `inotifywait` from `inotify-tools`.
Start the watches before checking Git so a push during that check
will wake the drill. For the ignore rule, write the ignored file first
and a tracked file second. Check the tree once the tracked file arrives.

A push alone says nothing about what a reader sees. Follow the file
by name in the pod, because the driver replaces it by rename. A test
that a push leaves a volume unchanged needs its full observation
window. An unreadable file or a broken connection fails that test.

## What the lab waits for

Wait for the driver on the node's `CSINode`. Its list of drivers can
still be null when the DaemonSet becomes ready. The lab uses the
host's `waitpid` from util-linux to wait for QEMU and the local forge
to exit before reusing the disks and port.

For a refused mount, watch Events for the object that tried to mount
the volume. For a push, check the driver's counters through the metrics
port the pod advertises. An HTTP scrape has no change feed, so the
drill retries it up to a deadline.

## What we checked

In the lab, the old proxy request on port 9808 failed and the same
pod answered on 9200. Two writers pushed different files to main.
When both wrote the same file, one volume diverged. After the merge,
the drill saw that volume push to main again and its branch disappear.
The restore drill installed a fresh guest and read the file contents,
mode and empty directory back from the forge.

Twenty on-demand requests produced one pull and one tree update.
The webhook accepted twenty requests and the driver pulled twice.
