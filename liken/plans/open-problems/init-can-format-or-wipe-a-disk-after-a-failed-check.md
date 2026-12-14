# A direct kernel boot can claim a disk with data beyond a zero header

Open bug, recorded on 2026-12-14. A unit test reproduced it that day.
[Milestone 110b](../completed/110b-separate-boot-from-supervision.md)
stops an installed boot with a missing partition before claim planning.
[Milestone 111](../completed/111-one-install.md) requires explicit
permission to erase the declared disks during installation.

This leaves a direct kernel boot without `liken.slot` and without
the installer. Use only disposable disks on that path. A missing
role can still reach the following check.

## Evidence

In [claim.go](../../init/claim.go) `isBlank` accepts a disk whose
first 2 KiB are zero. `planClaim` then allows a new partition table.
`applyClaim` can overwrite data outside the checked region, including
the backup GPT at the end of a disk.

## The reproduction

Run this test in `liken/init` with `os`, `path/filepath` and `testing`.
It exercises the decision without writing a partition table.

```go
func TestDataPastAZeroHeader(t *testing.T) {
    path := filepath.Join(t.TempDir(), "disk")
    data := make([]byte, 8192)
    copy(data[4096:], "keep")
    if err := os.WriteFile(path, data, 0600); err != nil {
        t.Fatal(err)
    }
    if blank, err := isBlank(path); err != nil || blank {
        t.Fatalf("blank=%v err=%v, want refusal", blank, err)
    }
}
```

```text
--- FAIL: TestDataPastAZeroHeader (0.00s)
    tail_test.go:8: blank=true err=<nil>, want refusal
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

Should every automatic first claim read the whole disk? A full scan
can take hours. Signature checks can still miss arbitrary data.
An explicit wipe clears only the ends, so any exception for that
boot must apply only to the disks the installer actually reclaimed.
A kernel device name alone can be reused after unplugging a disk.
