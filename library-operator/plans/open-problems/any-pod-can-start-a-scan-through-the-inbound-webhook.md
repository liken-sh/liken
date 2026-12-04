# Any pod can start a scan through the inbound webhook

Open problem, recorded on 2026-12-04. The survey of root plan 96 found
it. It is not a cryptography problem, so it is recorded here and not in
that plan.

`library-operator` serves one HTTP endpoint for Radarr, Sonarr, and
Jellyfin. Each `Library` reports its address as
`http://library-operator.<namespace>.svc/webhook/<namespace>/<name>`.
`webhookHandler` in `webhookserver.go` accepts any `POST` to a path of
that form. It reads a folder out of the body and holds it for that
`Library`, and the next pass creates a scan `Job` for the folder. The
request carries no secret, and the handler checks none. So any pod that
can reach the operator's `Service` can make the operator scan any
folder of any `Library`. A body with no folder holds the empty path,
which is a walk of the whole library.

`heldPathLimit` bounds the memory that a flood of requests takes,
because past 64 paths one full walk covers them all. It does not bound
how often a sender can start a full walk.

## Evidence

- `webhookHandler` checks the method and the path, and then holds
  whatever folder the body names. It reads no header.
- `serveWebhooks` serves plain HTTP on `WEBHOOK_PORT`.
- `TestWebhookHandlerHoldsThePathThePayloadNames` in
  `webhookserver_test.go` posts each payload with no secret, and the
  handler holds its folder.
- `git-csi-driver/verify.go` shows the check the repository already
  uses for a forge's push: an HMAC-SHA256 of the body, or GitLab's
  token header, compared with a `Secret`.

## What a fix has to decide

The question for the maintainer: should a `Library` require a secret
on its webhook by default, and in what form can each sender send it?

- **A password over HTTP basic authentication, or a token in a
  header.** Radarr and Sonarr's webhook connections have a username
  and a password field. Whether Jellyfin's webhook plugin can send
  either is not checked. The `Library` names a `Secret`, and the
  handler compares the credential with it in constant time. Each
  sender has to be set up with the credential.
- **An HMAC of the body,** as `git-csi-driver` checks. Stronger than a
  token, but none of these senders is known to compute one, so it may not work
  with them.
- **A token in the path.** Every sender can use it, because it is part
  of the URL. It shows in each log line that prints a URL.
- **A `NetworkPolicy`** that admits only the senders' pods to the
  webhook port. It needs the `network-policy` feature, and every other
  pod in a sender's namespace can still post.
