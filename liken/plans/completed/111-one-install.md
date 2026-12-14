# 111, One install choice per machine

Milestone 111. Proposed and built on 2026-12-14.

A person installing liken chooses a machine. Show one entry per
machine, “wipe and install as …”. Default to the hardware report.
Every install checks the payload and all targets before it clears the
partition tables on every disk the Machine declares. The installer
creates and formats fresh partitions. This works the same way on
new disks and after an interruption. It does not securely erase data.
[Repair](../112-repair-an-installation.md) needs a separate design.

The selected name must match the manifest's `metadata.name` before
the installer changes any disk. Keep that manifest through storage
setup. A state disk that appears during the wipe must never select
a different machine. The report takes precedence even
when someone supplies conflicting flags. Ordinary disk boots keep
their existing storage rules.

## Release order

> [!WARNING]
> **Update unattended installs before switching the OS.** A lab
> `make install` now erases the guest's state on every run. Use
> `make run` to boot an installed guest. Older OS builds may begin
> wiping before checking the entire payload and every disk.

Ship the toolkit, OS and lab commands together. Use both flags on
new media. Older init needs `liken.install` to stay on the installer
root and `liken.reinstall` to request the wipe. New init accepts the
explicit wipe flag alone too. Refuse the old plain install flag alone
before disk setup. With an old toolkit and new OS choose the explicit
wipe entry or rebuild the stick. Replace old sticks to change their
menus. Upgrading an installed machine requires no install.

## What we checked

On 2026-12-14 the QEMU stick showed five machines with one install
entry each. Enter ran the hardware report. Selecting a machine
installed it to slot A. On the virtio guests, the installed node
reached Ready in 15 seconds under UEFI and 12 under BIOS. Under each
firmware we installed again on the same three disks, then booted
with the old plain flag. The installer refused it and all three
disk image hashes stayed the same. The UEFI guest with AHCI disks
also wrote its hardware report and reached Ready in 15 seconds.

The Go tests reproduce a filename that disagrees with the machine
name, another machine's state appearing during installation, a
partition label appearing on the wrong disk and a late BIOS
partition. Before formatting, check the parent disk of each new
partition. Only use boot partitions whose device, label and size
still match storage setup.

These checks cannot distinguish a replacement with identical names,
labels and sizes. Keep disks connected throughout the installation.
The [direct kernel boot claim question](../open-problems/init-can-format-or-wipe-a-disk-after-a-failed-check.md)
remains open. We did not run an upgrade drill or test on physical
hardware.
