# 03, The lab observes a sweep

Proposed and built on 2026-12-13. The lab ran the published
2026.12.11-001 driver on the 2026.12.12-001 release.

## What the drill can prove

Waiting twice the sweep interval cannot tell the drill whether the
driver ran a sweep. Give the sweep a second copy to remove, with no
volume or pod that could keep it. The sweep reads the directory in
name order, so give that copy a name that sorts after the mounted one.

Follow the driver's log for the deletion of that run's extra copy.
Check that the directory is gone and that the mounted copy remains.
After deleting the pod, claim and volume, wait for the driver to
remove the original copy too. Check absence inside the pod so a
failed connection cannot count as a deletion.

The lab watches the reader's Events for a refused mount. The
kubelet serves volume statistics over HTTP without a watch, so the
drill still retries that read. Several drills name their claim
`store`. Match both the namespace and name before checking the size.

## What we checked

All five drills passed on one guest. The sweep removed the extra
copy and then the original. The kubelet reported 1,048,576 bytes for
the writer's claim. A fixture with two claims named `store` exposed
the old check reading ten bytes from a different namespace.

A pod running an idle shell took 31 seconds to delete. With the
shell handling the termination signal, the same pod took 1.25 seconds.
