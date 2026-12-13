# 106, The smoke drill watches each boot

Milestone 106. Proposed and built on 2026-12-13.

The fleet drill checks the console every two seconds and Kubernetes
every five. A failed guest can leave the drill waiting for a report
that will never arrive. Its QEMU process can also outlive make and
hold the disks the next boot needs.

The drill will follow each console from the start and wait for either
verdict, the end of the guest or the deadline. Before reusing disks it
will wait for the processes in the guest's group to exit. Waiting for
make alone could leave QEMU flushing a disk.

When k3s sends `READY=1`, `init` reports it on the console. That
line will tell the drill when to open the first Kubernetes watch.
The disk boot will watch the founding Node for Ready and the Machine
for the kernel settings, boot command line and eMMC report. It will
retry a connection when the API cannot serve a watch yet. A new watch
will start with the current state. On an AddOn change the drill will
check the whole list. The first AddOn with a checksum says nothing
about the others.

Run the UEFI, BIOS, hardware and eMMC drills on blank disks. Also
check a guest that exits early, a silent guest, a failed install
and a group whose last process outlives make.

## What the drill checks

The host needs `pidwait` from procps. It waits on the processes in
the group, including a QEMU process that is still flushing the disks.
The drill checks for children that started during shutdown before it
opens those disks again. A guest that prints success only while it is
shutting down after a timeout fails the drill.

The console and Node share one deadline. The Node must be ready to
accept pods. The Machine must report both the kernel settings and
the boot command line in the same update. The eMMC drill checks the
disk walk and all nine storage roles together.

A watch can close while the last unapplied AddOn disappears. The
drill reads the full list again on the first event after reconnecting,
even if it has seen that AddOn before. A failed read also restarts
the watch. Waiting for a change on the old watch could leave the
drill waiting until its deadline on a healthy cluster.

## What we checked

We used the published 2026.12.12-001 release in QEMU with a fresh
lab identity and blank disks. On the emulated eMMC card, the Node
reported Ready 126 seconds after the disk boot began. The drill
found all nine roles on the card and no hardware area in the disk
walk. The whole run took 6 minutes and 12 seconds.

In a fixture, an installer that wrote its success line in response
to the deadline's termination signal passed until the drill checked
the timeout first. A process that outlived make and spawned another
child during shutdown held up the next boot until both had exited.

The pinned kubectl read a fixture with two AddOns. The watch
closed while one still had no checksum. When the pending AddOn
disappeared during the gap, the drill read the remaining list on
reconnect and passed without waiting for another change.

UEFI took 44.2 seconds with the original script and 40.9 seconds
with the final script. Boot time varies between runs. BIOS took
40.1 seconds. The hardware drill took 55.7 seconds, including the
report boot that wrote its proposal to the stick.
