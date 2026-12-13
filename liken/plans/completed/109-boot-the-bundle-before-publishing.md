# 109, Boot the bundle before publishing it

Milestone 109. Proposed and built on 2026-12-13.

The [publish job for 2026.12.12-001](https://github.com/liken-sh/liken/actions/runs/48999222008/job/150712036027)
built the release, made install media from the lab's 2026.12.12-000
bundle and booted it under UEFI. It skipped the ordinary build job.
The binaries carried the same version stamp in both builds, but the
release documents had different digests.

The publish job will make one installer from the directory it will
upload. It will use the release's toolkit to verify and pack the
artifacts with the lab's deployment layer. Both UEFI and BIOS must
install onto blank disks, boot from disk and pass the fleet checks
before publication. A dry run will exercise the same path. The
ordinary smoke targets will keep their development build.

Run both firmware drills on a published bundle and check that a bad
digest stops the drill before installation. Check the generated
workflow and verify that a failed boot stops publication.

## What we checked

On 2026-12-13, `make smoke-release VERSION=2026.12.12-001` ran
against the published bundle. The installer read that version from
the release document on both installs. After booting from disk,
node-1 reported Ready in 16 seconds under UEFI and 17 seconds under
BIOS. Both boots passed the Machine status and k3s manifest checks.
The two drills together took 87 seconds including media preparation.

Changing one byte of boot.cpio made the toolkit reject its digest.
A simulated installer reporting the lab serial failed the release
check. Both the dry run and tag versions of the generated build step
returned a simulated boot failure. We did not publish a new release.
