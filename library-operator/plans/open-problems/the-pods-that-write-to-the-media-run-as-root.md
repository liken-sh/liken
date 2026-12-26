# The pods that write to the media run as root

Open design question, recorded on 2026-12-25.

The containers of a `Library`'s `Job`s and workers run as the root user of
their images, with every capability dropped (`unprivileged` in `pod.go`).
So the `.nfo` files, the art, and the trickplay directories that they write
belong to root. A program that runs as another user, such as Jellyfin,
cannot delete or replace them. The
[Jellyfin guide](../../docs/content/docs/guides/jellyfin.md#5-share-the-volume-with-jellyfin)
describes this for the trickplay directories.

## What a fix has to decide

Which user do these pods run as, and who changes the files that are there?

[Plan 122](../completed/122-the-stores-move-to-sqlite-operator.md#the-user-of-the-pods)
proposes a user and a group for each `Library`, with a fixed default that
is not root. An installation can name root to stay as it is. Nothing
changes the owner of present files by itself. These questions are open:

- What the first `Job` with another user does with a file that belongs to
  root and that it has to replace.
- How a share that maps users, such as NFS with `root_squash`, behaves with
  the default.
- Whether the volume of `sqlite-operator` needs an `fsGroup` for the same
  pods.
