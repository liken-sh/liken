# Each run leaves keys in the catalog for good

Open problem, recorded on 2026-12-25 from a reading of the code. Nobody has
measured how much it costs.

The table `tallies` has the counts that the containers of a `Job` raise. The
name of the `Job` and the start of the run are part of its key, so each run
writes rows with new keys. The next run of the worker deletes the rows that
are older than 48 hours (`sweep_tallies` in `programs/src/catalog/runs.rs`).

The catalog is a `Database` of `sqlite-operator`, which keeps the key and
the version of a deleted row for the life of the `Database`. So the catalog
grows by the keys of each run and never shrinks, on every node that has a
copy.

## Evidence

- `schema/catalog.sql`: the primary key of `tallies` is `library`, `worker`,
  `job`, `started`, `container`, `metric`, and `labels`.
- `programs/src/catalog/runs.rs`: `sweep_tallies` deletes by `started`.
- [How replication works](../../../sqlite-operator/docs/content/docs/concepts/how-replication-works.md)
  in the manual of `sqlite-operator`: "A deleted row keeps its version,
  without its contents, for the life of the database."

## What a fix has to decide

Is the growth large enough to act on? Count the rows of
`liken_sync_tallies` in a catalog that has run for some weeks. Then the
remedies are:

- **A new table with a fixed set of keys.**
  [Plan 122](../completed/122-the-stores-move-to-sqlite-operator.md#the-changes-to-the-tables)
  has the design: the key gets a slot of 0 or 1 in the place of the `Job`
  and its start, and each container writes over the older of its last two
  runs. A `Database` cannot change the key of `tallies`, so the new table
  has another name, and the old one stays, empty. No metric changes.
- **Delete the catalog's `Database` from time to time.** A walk fills a new
  one. This needs no code, but the screens are empty until the walk ends.
- **Send the counts over the bus**, and not through the catalog. The
  operator would have to find out which counts it already has after a
  restart.
