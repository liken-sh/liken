# A power cut before the arm can reject an untried release

Open problem. [Milestone 110b](../completed/110b-separate-boot-from-supervision.md)
flushes the BIOS device after writing grubenv or grub.cfg. The
attempted marker and the one-shot boot selection still require two
writes on both UEFI and BIOS.

## Reproduce on disposable disks

1. Boot A with a proven record and stage a verified B. In a test
   build of [armProvingBoot](../../init/proving.go), return immediately
   after WriteAttempted succeeds, before calling armTrial. This leaves
   the same records as a cut between the writes.
2. Reboot through the normal operator request. Confirm the firmware
   still selects A and there is no kernel command line for B.
3. On A, check the release rejection. The attempted hash matches B,
   so init can report fallback even though B never ran.

Keep the [post-arm power cut](../../dev-cluster/recovery.md) separate.
Once init reports success, B must run once. Moving the marker after
the arm would instead allow B to run without an attempted record.
