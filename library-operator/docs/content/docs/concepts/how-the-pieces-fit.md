---
title: Libraries, the catalog, and the screens
weight: 10
---

# Libraries, the catalog, and the screens

You tell the operator where your media is and which metadata
providers to use. It scans the media into a catalog, and every screen
in the namespace shows that catalog. The API has three resources, all
in a namespace:

* A `MetadataProvider` is one account with one metadata provider,
  such as TMDb. You declare it once.
* A `Catalog` is the namespace's shared catalog. You declare one for
  each namespace. The operator makes two databases for it, the catalog
  and the watch history, and the `Catalog` says how many durable copies
  they have and on which nodes.
* A `Library` is one root directory on a volume, and it says which
  kind of media is there. You declare one for each directory.

For each `Library`, the operator runs `Jobs`, one at a time. A `Job`
scans the volume on the `Library`'s schedule and writes rows into the
namespace's catalog. A webhook from Radarr, Sonarr, or Jellyfin runs
the same scan over only the folders it names. In the same `Job`,
beside the scan, the enrichment phases ask each provider that the
`Library` names for metadata, and write the answers beside the media, as the `.nfo` files
and the art that Kodi and Jellyfin read. The `Job` ends when its rows
are on the disks of as many durable nodes as the `Catalog` asks for.

Both databases are SQLite.
[`sqlite-operator`](https://liken.sh/sqlite/) keeps a copy on each node
where a pod uses them, and sends every change to the other nodes. The
catalog is built from the files on the volume, so the operator can always
build it again. Nothing can build the watch history again, so
[back it up](/docs/guides/catalog/#back-up-the-watch-history).

A screen is a `Player` that `media-operator` owns. When the
`Player`'s idle controller names this operator, the operator runs a
pod on the `Player`'s display with the media browser. The browser reads
both databases from the disk of its own machine, gets the
remote's presses over the message bus, and publishes what a person
picked. The operator turns that into a `Play`.

Every `Library` in a namespace writes to the same catalog, and every
screen in that namespace shows it.
