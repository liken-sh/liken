# The certificate workflow uses one token for DNS and storage

Open problem of medium priority. Since 2026-12-03, the release
channel's certificate workflow verifies the SHA-256 digest of the
`lego` archive before extracting it (`c8180f0e4`). The token split
and the process for updating the pin remain open.

The survey of 2026-09-11 in
[milestone 66](../completed/66-durability-and-safety.md) found this,
and [milestone 94](../completed/94-durability-and-safety-fixes-that-are-not-built.md)
held it until 2026-11-17.

## The evidence

On 2026-11-19, `.github/workflows/releases-cert.yaml` downloaded the
`lego` archive by version alone. A replacement of the release asset
could change the program that ran with the cloud token. A checksum
downloaded beside the archive could change with it. The workflow now
checks the archive against a digest committed in this repository.

The workflow still runs `lego` with `LINODE_TOKEN` set from the
`RELEASES_CERT_TOKEN` secret. The workflow and `liken.sh/terraform.tf`
describe a token with read and write access to Domains and Object
Storage, so it can write the releases bucket. The release upload key
is scoped to that bucket alone. The workflow uses
`RELEASES_CERT_TOKEN` for the DNS-01 challenge and for installing the
bucket's TLS certificate. Nothing in the repository limits the token to one
zone. The review of 2026-09-11 did not inspect the live credential.

## The fix

* Split `RELEASES_CERT_TOKEN` into two tokens, both declared in
  `liken.sh/terraform.tf`: one scoped to Domains, which only the `lego`
  step receives, and one scoped to Object Storage, which only the step
  that installs the certificate on the bucket receives. Each step then
  holds only the access its own work needs. The maintainer chose the
  split on 2026-10-04.
* Add a reviewable update process for the `lego` pin. The
  [`pins` skill](../../../.agents/skills/pins/SKILL.md) describes how
  a `latest.sh` script updates a pin.

A pin fixes which upstream bytes run. It does not make them
trustworthy. The selected bytes and each later pin update still need
review. Certificate renewal keeps its schedule, and a successful run
behaves as it does now.

The tests should verify that a modified archive fails before
extraction and before the token is used, and that matching bytes
proceed. A rehearsal in an authorized workflow run would cover a pin
update and the certificate handshake check.
