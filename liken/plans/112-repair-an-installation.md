# 112, Repair an installation

Milestone 112. Proposed on 2026-12-14, as a stub.

[Install](completed/111-one-install.md) destroys the contents of
every declared disk. Someone with a damaged boot partition or a
failed system disk may still have intact cluster state and workload
data. They need a separate way to recover the machine while keeping
that data. How can we identify the installation, prove which disks
are safe to change and stop when the evidence disagrees?
