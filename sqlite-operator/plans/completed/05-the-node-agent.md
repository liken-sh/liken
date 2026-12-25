# 05, The node agent

Proposed and built on 2026-12-24. No drill of the lab has run with it.

## The problem

[The replication logic](01-the-replication-logic.md) decides what to
send, [the store](02-the-sqlite-store.md) reads and writes the file, and
`peers/` moves bytes between two nodes. Something has to run them
together for every `Database` that a node uses, in an order that never
says more than a disk has. It also has to answer the programs, the CSI
plugin, and the people who look at the cluster.

## The contracts

**Between two agents.** A message is the UID of the `Database` in 16
bytes, and then one message of `replica/`. The zero UID is a greeting:
JSON with the protocol version, a revision, and every copy of the
sender with `durable`, `whole`, and a checksum of its schema. It is the
first message of a link, and it is sent again when it changes, ahead of
everything that waits. It always has everything, so only the latest
revision counts.

**`notify.sock`, in the volume.** One JSON object per line. [The
design](../00-design.md#safe-writes) has `wait`, `catchUp`, and
`changed`. An answer to `wait` names at most 16 KiB of overwritten
edits, and `unnamed` counts the others. `{"ready": {}}` gives `ready`,
`reason`, and `message`. With `{"caughtUp": true}` in it, which the keepers ask,
the copy must also have caught up once since it opened or lost something.
`{"seal": {}}` is for a backup, which copies the file. It asks the agent to write every
checksum now, and `sealed` in the answer says whether the file has them all. A failure
is `{"error": {"reason", "message"}}`. The values of a key are strings, and a blob is in
hexadecimal. The line that answers a request has its `id`, if it has
one. A request has at most 16 KiB, a connection 64 open
requests, and a copy 256 connections. The agent closes a connection that
does not read. A request stays with its connection until the copy takes it,
so a copy that is busy or closed collects nothing from programs that come and
go.

**On the disk of the node**, under one directory: `copies/<UID>/`,
`saved/<UID>.json` with what the agent must know to start with no API
server, `saved/<UID>.unsealed` with the checksums that the file does not have yet,
`mounts/` with the records of the plugin, and `kept/` with the
copies of deleted Databases, the removed copies, and the damaged files,
for 30 days or longer. `kept.json` has how long the agent saw each of them, because
the clock of a machine can be wrong. `agent.lock` and `plugin.lock` keep a
second process of each kind out. `copies.lock` is an empty file with one byte
to lock for each directory of a copy.
`/run/sqlite-operator` has the socket of the plugin, and for each copy of
this boot the counter and `<UID>.upkeep.json`.

**In the cluster.** The agent makes and writes the `DatabaseCopy` of its
node, and a `ValidatingAdmissionPolicy` refuses the one of another node.
`spec.databaseUID` lets a list have the copies of one `Database`. It has no links for a copy, and does not greet with it, until the
watch shows the object. The operator deletes it when the `Node` is gone,
and warns on the `Database` when the last report had unsent edits. The
name is `<database>-<node>`, and it ends in a hash when it would be too
long or when another copy has it. Two pairs can give one name, such as
`a-b` with `c` and `a` with `b-c`, so every reader compares the UID of
the owner and `spec.node`.

When somebody deletes the object, the agent decides whether the copy goes.

| State of the copy | What the agent does | `Event` |
|---|---|---|
| The node matches `durable.nodeSelector` | makes the object again | `NodeIsDurable` |
| A pod mounts it, or a mount is under way | makes the object again | `CopyIsMounted` |
| It is not `SafeToRemove`, or did not find out within a minute | makes the object again | `EditsNotHeldElsewhere` |
| None of these | moves the files to `kept/` | `CopyRemoved` on the `Database` |

A copy that just opened first compares with the other durable copies, because
it knows nothing about them yet. That can happen when somebody deletes the object
of a machine that is off, and the machine comes back. A copy that finds out nothing
within a minute gets its object again, because a person has to see a copy that can
have the only edits.

The agent finishes the deletion later. It remembers in `saved/<UID>` that the object
was deleted, until a pod mounts the copy. When enough other nodes have everything,
`SafeToRemove` becomes `True` with the reason `DeletedBefore`, and the operator
deletes the object, as the person did. The request names the version of the object.
A mount changes that before a pod can write, so the deletion is refused when a
mount was first.

`SafeToRemove` is false with the reason `Mounted` while a pod mounts the
copy. The operator reads `SafeToEvict` for `EvictionSafe`.

**With Prometheus.** Each agent serves `/metrics` on port 9200 over plain
HTTP (`SQLITE_METRICS_ADDRESS`), as every liken component does. The labels are names of objects and
reasons. No metric has a key, a value, a table, or a column.

## Decisions

- One goroutine has a copy, and a turn of it handles all that arrived.
  After that it syncs the file once, writes the counter to `/run`, and
  only then lets messages and answers out. So one sync serves many
  messages, and nothing leaves that a power cut could take back.
- A mark such as "whole" goes to the disk before any other node hears of
  it. When it is cleared, it is cleared before the file changes.
- "Whole" has two marks, and a copy counts only when both are true. The core
  has one in the file, and ends it in the transaction that finds damage. The
  agent has one in `saved/<UID>.json`, which it tells the other agents, and
  which also ends for another file or an older one. After either of them ended,
  only comparisons that began later count, also for a program that asked
  before. The agent sets both again when the copy has caught up. A peer counts
  only when its answers to the comparison said that it is whole too.
- The core takes a new site after some repairs. The agent saves it before
  anything goes out, because an older image of the file is known by the site
  that it does not have. It posts no `WentBack` for this.
- A file that does not know the saved site gets a new site when it opens, whatever its
  counter says, and `WentBack` says so. The other nodes can have later edits under the
  site in that file, and a new edit with the same number would vanish. Only the agent can
  know this, because the store sees only the file.
- `WentBack` has two texts: the file is older than the last one, or the files are
  gone, which a person sees after erasing only `copies/`.
- When an error of the store ends a turn, the agent opens the copy
  again, because the memory of the logic may not match the file then.
  The requests of the programs survive that.
- A new schema also starts the logic again. The logic counts the rows
  that wait for a schema for each peer until the next comparison with
  it, and a peer that is gone for good never compares.
- A peer that says it has no copy leaves the list at once.
- A node that does not speak counts only while it has a `DatabaseCopy`.
  Without this rule, one machine that is off kept each new `Database` from
  ever having a whole copy. The agent lists the objects after each
  question. A durable node that joined a moment ago can be missing from every
  older list, and its edits can be durable already. The agent lists them again
  after a link is lost, and after somebody deletes the object of a node that
  counts. A watch on the objects of that node reports the
  deletion, and runs only while the node is away.
- The agent makes no `DatabaseCopy` while its `Node` does not exist. The
  operator deletes the object of such a node, and the two would go on
  forever.
- A copy whose object is deleted keeps its links until it knows whether
  it is safe to remove, because only a linked peer shows what it holds.
  A durable copy loses them at once: its confirmations count, and the
  other agents must see every node whose confirmations count.
- After a mount was asked for, the copy counts as mounted until the record
  of the plugin arrives, or for 5 minutes. Otherwise the files could
  move between the answer of the agent and the mount.
- A removed copy does not come back with its old files. The next mount
  makes a new one, which fills from the others.
- `SafeToEvict` becomes false only after 10 seconds in which the copy could
  not be away. A program that writes all the time would otherwise change it
  at each report.
- The backstop comparison takes one peer at a time, so that each has its
  turn once in five minutes. It recovers from what has no event: a row
  that a peer refused, and a commit
  that the watch of the log did not report.
- The work that nobody waits for, which is the scrub and the counts for
  the status, takes at most a twentieth of the time.
- `CheckDisk` cannot see what is under an overlay from inside a
  container, so it refuses every overlay.

- The index check reads one table in one transaction, which holds up the
  log. It stops when the log has 32 MiB, and the table waits for its next
  turn. `sqlite_index_checks_total` counts the results.
- The times of the last checks and of the next one are in
  `saved/<UID>.json`. So an agent that restarts often still checks every
  table, and does not wait an hour again. They are
  saved with the other facts, by the same synced write.
- When `saved/<UID>.json` cannot be read, the copy counts as not whole and
  the `DatabaseCopy` gets the `Event` `SavedFactsUnreadable`.
- One statement that ends with `SQLITE_CORRUPT` or `SQLITE_NOTADB` is no
  proof of a damaged file, and a refill is the most expensive work of the
  agent. So it closes the copy and runs `integrity_check` on a new
  connection. When that finds nothing, the copy opens again, with the
  `Event` `DamageNotConfirmed`. A second report within an hour counts,
  because the check does not see all damage. What the store and the index
  check find gets a second read too: one wrong page from the disk can cause
  each of them. After the index check, it reads only that table.
- The report of damage is on the disk before the index check counts as done,
  because the next check of that table is a day away. It stays until a
  second read finds nothing or the file was emptied. So an agent that starts
  again goes on with the repair.
- An error of the disk or of the memory says nothing about the rows, so it is
  never damage, also when a check gives it as a finding. A refill would lose the
  edits that only this file has. The agent opens the copy again and again.
- `DiskFailed` is true for 25 hours after the last error of the disk, also over
  a restart of the agent. With one bad page, a copy opens, works, and fails
  again, and the daily check has read every table by then.
- A quiet copy gives back memory. The connections of its store close after 5
  seconds without a use, and the fingerprints of its rows go after 30 seconds
  without an event. An idle copy with 1,000 rows then takes 0.7 MiB of the agent
  instead of 3.2 MiB. The time for the connections is short, because each
  comparison with a peer uses the store once.
- Root in a container can put a link or a pipe in the place of a file of its
  copy, and swap it at any time. Every read of the agent goes through the store,
  which opens only the regular files of that directory. The backup uses another
  SQLite library, so the store looks at what the process has open before a byte
  goes out.
- When SQLite runs out of memory, the copy closes with the reason
  `OutOfMemory`, and opens again after at least 10 seconds. That never
  leads to a repair, unless the check of the store finds damage.
- An open copy needs up to 9 open files, and one more for each program that is
  connected to `notify.sock`. A mount needs none. When the agent or the node has no more, the copy
  closes with the reason `TooManyOpenFiles` and opens again after a pause. The
  agent does not take this for damage or for an error of the disk, and a repair
  goes on later.
- The agent has 3 inotify instances and shares one more between the logs of all
  copies. The kernel counts them for each user, and everything that runs as root
  on the node shares the 128 that it allows by default. `liken` allows 8192. When
  there is none for the agent at its start, the agent ends. Before each end
  from an error, every `DatabaseCopy` of the node gets the Event `AgentStopped` with
  the error, which here names `fs.inotify.max_user_instances`.
- A damaged file can also lack its log, and nothing in the files shows that. So
  the agent compares it with the count of edits in `/run`, which it writes before
  a message or an answer leaves. A file with fewer edits is named `incomplete`,
  whatever came back from it, and has the Event `WentBack`. When the page with the count
  of the file is damaged, the file stays too, but no Event calls it older, because nobody
  knows that. A reboot empties `/run`,
  so the count also goes into the facts on the disk: a minute after the last message
  or answer, at the latest after 10 minutes, and when the agent stops. Edits that a power cut takes before that are
  in no count. A file without damage that has fewer edits after a reboot, such as a
  restored one, gets the same Event.
- While the agent repairs a file, `Ready` has the reason `Repairing`, and
  `notify.sock` answers. The read of the damaged file can take 10 minutes,
  because `store.Salvage` stops then. Only that copy waits for it.
  `SafeToRemove` and `SafeToEvict` are false with the same reason, also in
  place of what an earlier agent reported, and `EvictionSafe` of that
  `Database` is false with the reason `CopyRepairing`. When the 10 minutes ended first, the file is not read
  again: another try gives the same rows. It stays in `kept/`.
- A damaged file can have the only copy of an edit. So its name in `kept/` says
  what the agent knows about it, and `SafeToRemove` is read from the names:

  | Name | Meaning | `SafeToRemove` | Who removes it |
  |---|---|---|---|
  | `.unread` | not read to its end yet | False, `DamagedFileNotRead` | nobody, the agent reads it again |
  | `.incomplete` | read, and something in it did not come back | False, `DamagedFileNotRead` | a person |
  | `.damaged` | it gave everything | not affected | the agent, after 30 days or when the disk is short |

  A person who does not need the edits deletes the directory, and the condition
  changes at once. Only the end of the 30 days of a deleted `Database` takes
  the first two away without a person.
- The agent never deletes a damaged file because of what it remembers. It
  compares the bytes with a newer copy of the same file. The oldest copy goes
  only when the two are the same: a refill that a power cut ended leaves its own
  blocks in the log, and then the newer copy gives fewer rows.
- When the disk does not give a block of the damaged file, the agent tries again
  for 10 minutes. Then it keeps the file without that block, and says how many
  bytes of the database and of the log are missing. A rename in the place of the
  copy would keep every block, but the refill has to write into the same inode,
  because a program can have the file open.
- When the disk does not give back a file in `kept/`, the copy opens without
  it. The agent reads that file again after an hour, then after twice as long
  each time, up to a day, and after each boot. It does that in the background,
  and closes the copy for the salvage only when the disk gave every byte.
- A `Database` can go and come back while a repair waits, as with the restore of a
  cluster's backup. The copy comes back from `kept/`, and most damage to an index
  does not show when a file is opened. So the report of the damage stays in
  `saved/<UID>.finding`, with the times of the checks, so that a check that was due
  is due again at once. It is not beside the copy, because a pod can write there.
- The next try after a failed repair reads the file first. When the refill had
  ended, the file is healthy, and nothing is set aside again.
- The first links after a boot wait until the agent has read its
  `DatabaseCopy` objects. `saved/<UID>.json` has the boot in which it last saw
  the object. In the same boot it goes on without the API server.
- One function, `claim`, decides whether a copy is in use, from the mounts
  that the agent answered, the records of the plugin, and the lock in
  `copies.lock`. Every caller that takes a copy away asks it. At its start the
  plugin also locks what the kernel has mounted and no record names, and it
  forgets a record whose mount does not exist. What it cannot lock or open then,
  it tries again. The lock is not on the directory, because that is the volume
  of the pod: a program with `flock /data` would wait for ever, and could keep
  the plugin out. It belongs to the inode of the directory, so it goes along to
  `kept/`, and an older copy of the same `Database` there has another one. The
  agent holds it from the check until the directory is moved or removed, also
  when it brings a kept copy back or its 30 days end.
- A power cut can end the removal of a copy between the move of its directory
  to `kept/` and the end of its facts. The next start finishes that. It knows
  the directory by the inode of the database file, so a directory that is lost
  keeps its facts. So does one that is still in `copies/`, because the inodes
  mean nothing after a person moved the state to another disk.
- A copy whose `Database` is gone, and that a pod has, leaves the links and
  the status. `notify.sock` says `DatabaseGone`, the pod gets the `Event`
  `SQLiteDatabaseGone`, and `sqlite_copies_without_database` counts it.
- Only the next process removes the name of a socket. One that ends late would
  remove the socket of the next one.
- The certificates stay loaded after their end, and each handshake looks at
  the clock. So a clock that is set right needs no new file.
- The keeper, the agent, and the plugin answer their probes over HTTP
  themselves, on ports that nothing else uses, so a node without metrics still
  gets ready. A probe that started the program every few seconds used most of the
  CPU time at idle. Every pod of the cluster can reach these ports, so one
  question runs at a time, and its answer goes to everybody who waits.
- The pod of the agent is ready when the socket of the plugin answers, the
  port of the peers listens, and each watch has read its objects once. A
  later outage of the API server does not change that, because the agent
  still serves. The state of a copy does not count: one damaged file made
  `EvictionSafe` false for every `Database` of the cluster. A rollout goes on
  after `minReadySeconds`, which is 30 seconds, also when a copy is not
  open again by then. The keeper of that copy is not ready, and its
  `DatabaseCopy` says why.
- The end of the agent stops a check or a repair of a file that is not open
  yet. The next start begins again.
- A mount waits at most 90 seconds for the copy to open, and then the
  `Event` on the pod says why. The kubelet ends the call after 2 minutes,
  and before this rule it ended without a reason.
- An alert of the core gets an `Event` when a person can do something about
  it: `DamagedRowsFound`, `WrittenWithoutTriggers`, `LostRecordDamaged`,
  `SameStamp`, `RowTooLarge`, and `FutureStamp`. `Site` and `Damaged` are only
  in the metric and the log, because the copy has repaired what they name.
- `Damaged` has the reason `RowsDamaged` while the copy has a doubtful row, and
  the count comes from the file, so it is right after a restart. Every node gets
  such a row, so every copy says it. The `Event` `DamagedRowsFound` is only on
  the copy whose disk had the damage. It has the table and how many rows, at
  most once a second. The keys are in the log.
- A damaged file that cannot be kept stays where it is, however long that takes,
  because it can have edits that no other node has. The copy is closed, and
  `Damaged` is true with the reason `DamagedFileNotKept`. The message says how much
  room is missing and what a person can do. The agent gives up its reserve when
  that is enough. The next try comes when the disk has the room, when the file is
  deleted or replaced, and otherwise after a pause that grows to 10 minutes. An
  earlier design emptied the file after 10 minutes.
- Nothing that the agent writes for itself comes before that condition, also on a
  disk with no free block or with a read-only file system. When the agent has a
  copy of the file and cannot make the file again, the reason is `FileDamaged`.
  That also holds when the disk fills after the file was emptied, until the agent has
  read the rows back: the message then says not to delete the damaged file.
- A healthy copy can also stay closed because of its disk. `SafeToRemove` and
  `SafeToEvict` are then false with the reason `DiskFull` or `DiskFailed`. SQLite
  reports some writes on a full disk as an error of the disk, so the agent looks
  at the free space too. While that is less than 4 MiB, it does not open the copy,
  because the copy would open and fail at the next row of a peer. The look at the
  free space every 10 seconds ends that. The kernel has no event for it.
- The agents tell each other whether a copy is open. Before, a closed copy counted
  as linked while its agent ran, and `SafeToEvict` of another node could be true
  because of it.
- The agent remembers what the copy had each time when enough durable copies had
  it too: the site, the number of the last edit, and the checksums of all rows and
  all lost records. When a damaged file still has exactly that, nothing in it can
  be the only copy, and it is named `damaged` and not `incomplete`. The proof is in
  `/run` at once, and on the disk after a minute without a change. After a reboot
  it needs the log of the file too. It does not hold for a file with a damaged row
  or a damaged header, because nobody can tell then what the file had.
- A check of the indexes that did not reach its end is repeated after a minute. The
  number of these checks is in `saved/<UID>.check` before each one begins, because
  a check can be what ends the agent. After the third one in a row the table waits
  for its next turn, and the `Event` `IndexesNotChecked` says so.
- What the conditions say has to be right after a new start of the agent too:

  | Condition | From | After a new start |
  |---|---|---|
  | `Ready`, `CaughtUp` | the comparisons and the requests of the programs | False until a comparison, and the programs ask again |
  | `SafeToRemove` | the comparisons, the mounts, and the names in `kept/` | False until the comparisons. `mounts/` and `kept/` are on the disk |
  | `SafeToEvict` | the comparisons, and the last 10 seconds | False until the comparisons |
  | `Damaged` | the doubtful rows in the file, and an error of a repair | the same rows, and the repair runs again |
  | `DiskFailed` | the last error, in `/run` and in `saved/`. A disk that takes no write keeps none, so the condition of the object counts too | the same |
  | `DiskFull` | the reserve file and the free space | the agent looks again before a copy opens |

  Three things stay in memory only. Each can only make the agent wait longer or
  read once more: since when the disk does not give a block of a damaged file, that a second
  read found nothing, and that the disk gave every byte of a kept file.
- `SafeToRemove` has to be false at the API server before a pod can write,
  because nobody corrects the object of a machine that died. Before the agent
  writes `True`, it notes in `saved/<UID>.said-safe` that the object can say
  that, and then looks once more whether a mount was asked for. A mount leaves
  its mark first and then reads the note. When the object can say `True`, the
  mount waits for a write with `False` and the reason `Mounted`. Without the API
  server it ends with the reason `StillSafeToRemove`, and the kubelet tries
  again. The note also has the mounts that were answered, because the record of
  the plugin comes after the answer, and the agent can end between the two.
- `SafeToRemove` is `True` only from a count that began after the last moment at which a
  pod could write. A pod can mount, write, and end while the copy is busy, or before its
  next count is due, and the older count would hide its edits. So each mount makes every
  earlier count worthless, also one that is still under way. What the agent cannot read
  counts as a pod that writes: a record of the plugin that gives an error, and a lock
  that the plugin holds without a record. An unreadable record does not say whose it is,
  so it holds back every copy of the node. The agent looks at both again on a timer,
  because nothing announces the end of an error or of a lock.
- A `True` whose answer never came can still reach the API server later. The
  `False` therefore always changes the object, if only the time of the
  condition, so the late write has an old version and is refused. A write that
  changes nothing gives the object no new version.
- `/run` has a second copy of the report of damage, of the last error of the
  disk, and of the next reads in `kept/`, because the disk that fails is the one
  that should save them.
- An edit does not wait for its checksum. When a program has the write lock, the edit
  leaves, and the checksum goes to `saved/<UID>.unsealed`, on the disk before the message.
  After a power cut, the core compares the rows with that list before it seals them.
  Otherwise the contents of a damaged row would get a checksum, and they would have the
  same version as the real ones on the other nodes. The list has a checksum of its own.
  A damaged list, or one that the disk does not give for a while, counts as lost: the
  `Event` `ChecksumsLost` says that, and `UncheckedRows` how many rows nobody could
  check. An older file gets an empty list, because the numbers on the list name edits
  of the newer one.
- SQLite ends a log at its first damaged place. The store looks after it, and takes the
  later edits back when it opens the file. It works on a copy of the log beside the
  database, `database.sqlite-later-<ns>`. While the disk does not give all of that copy,
  `SafeToRemove` is false, and the agent reads it again like a damaged file. A log with
  edits that did not come back goes to `kept/<second>.<UID>.incomplete/`. That directory
  is there before the log moves, so the condition names the log at every moment. After a
  power cut, the last commits can be missing, because nobody had synced them. When the
  gaps look like that and no number says otherwise, there is only the `Event`
  `EditsOfAPowerCut`. In the other cases, `LogDamaged` has the numbers.
- The names in `kept/` are unique for each copy: a second that is taken
  gives the next one.
- The path of `notify.sock` has the UID of the `Database` and no name, so
  it has 80 bytes for every `Database`. A Unix socket can have 107.

## What the tests found

- Two repairs in one second gave the damaged files the same name. The
  rename failed at each try, and the copy never opened.
- Six faults in the repair were found by reading, and then
  `TestARepairAtEachFault` was written. It plays an error, a long error, the end
  of the agent, and a power cut at each use of the disk. It found two more: the
  longer log that is described above, and a condition that went on naming a file
  that had another name.
- For a while, that test read `kept/` through the functions of the agent. Its own
  reads counted as uses of the disk, and took some of the planned faults. Now a case
  fails when its fault hit the test. It also fails when its fault did not hit,
  although the disk had enough uses. It is skipped only when the disk had fewer uses.
- None of its damaged files lacked the log at first, and no rule said that the agent
  has to tell of a loss that it knows, or that a false alarm is a failure. So the test
  passed over two faults that a reader found. When a repair failed once after it had
  begun to empty the file, the next copy of the damaged file replaced the first one, and
  the count of edits went with the first one. And an agent that ended between the end of
  a repair and its note about that called the new file an older one. Now the test also
  begins without a log, with an empty log, and beside the damaged file of an earlier
  repair, and it has both rules.
- The number of the last edit in `/run` also gives an older file its new site. The agent
  set it to zero when a second read found an emptied file healthy, before the store had
  opened that file. A person could have put an older file there meanwhile. It then went
  on under the old site, and an edit got the number of another edit that the peers
  already had. That edit vanished without a record. Now the finding stays until the store
  has opened the file. `TestAnOlderFileDuringARepair` puts an older file in the place
  after each end of the agent. It found a second way to the same loss: after the refill,
  the number was zero, and the older file kept its site.
- `SafeToRemove` could say `True` with the only copy of an edit on that disk, when a
  short pod came between two counts. A reader found it. The tests had only pods that
  stayed, or that the agent had counted since.
- The repaired test found that a read error at the open of a copy could delete its
  log. The last connection that closes does that, unless it was told not to, and the
  store told it only after its first reads. With a damaged frame in the log, the edits
  after that frame were gone. The connection of the plugin had the same fault.
- `TestWhatHappensDuringARepair` plays what others do at each of these steps: a
  write, a mount, a new schema, a deleted `DatabaseCopy`, a `Database` that goes and
  comes back, a node that becomes durable, and an API server that is away. It found
  that a copy that came back opened with its broken index.
- The core can end its mark of a whole copy without an alert, when a damaged row
  loses to an edit of the same copy. The agent went on telling its peers that the
  copy was whole. Now it reads the mark again each time the core takes a new site.
- A page that the disk could not read counted as damage in the daily check and
  in the second read, so the agent emptied a file that could be whole.
- A copy whose schema was refused stayed not ready after the `Database` went
  back to the schema that the copy has.
- Damage inside a file that SQLite can open was never repaired. The copy
  opened, a read failed, and the copy opened again.
- `replica/`: a copy that only received rows asked for its next tick at
  a time in the past, forever, and used a whole core.
- A copy with the new schema was not ready while a peer was away that
  once had rows for it.
- A test with the program and the agent in one process got I/O errors.
  POSIX locks belong to a process, so the agent that closed the file
  dropped the locks of the program. The programs are processes of their
  own now, as they are in a cluster.
- A new copy on a slow node said `Ready` and lacked a fifth of the rows. Its
  comparison with a durable copy ran beside an import for many minutes, and it
  proves only what the peer had at its begin. Now a second one has to follow
  when the first took longer than a minute. The second is enough
  however long it takes, because it has to bring only what came during the
  first, and an import that does not end must not hold up a pod. The peer also
  has to be whole during the comparison. When the comparison left out rows, the
  copy asks again after 10 seconds, and takes the second one in a row with a
  whole peer although it left out rows too. A row that is too large to leave
  its node, or a sole durable copy that refused the schema, would else keep it
  `Filling` for good. The log and `status.comparisons` say how many rows
  differed. A copy that
  is whole itself takes any durable one, because it can be the only one left
  that has everything.
- The same copy told a person to look for a machine that is off, while every node
  was connected and sent rows. `CaughtUp` has the reason `Comparing` then.

## Measurements

Taken on a laptop with an Intel Core Ultra 7 165H, limited to four
cores, at a load of 35 to 45 on 22 threads, with the race detector and
with files on a file system in memory. So the times have the code and
not a disk.

- From a commit on one node to the answer that two durable nodes have
  it: a median of 21 ms and at most 32 ms, for 20 writes in a row.
- With a node and a program that never read, the slowest durable answer
  took 0.2 s, for 15 writes after rows of 40 KB.
- `TestSoak` broke four agents for 6 minutes: 250 faults, which were 43
  restarts, 50 reboots, 59 cuts, 55 deleted copies, and 43 damaged
  files. Of 2,957 rows, 2,648 were reported as durable, and every copy
  had all of them.

On 2026-12-25, with the extra push of [plan 11](11-a-wait-ends-beside-an-import.md),
the same laptop had nothing else to do. The programs had two cores for
themselves, two agents shared four others, and the files were on its NVMe
disk. Both nodes were durable, so each answer needed both.

One edit in a transaction of its own, median time with its commit:

| | Plain SQLite | Triggers, no agent | Agent, one other node |
|---|---|---|---|
| Insert, prepared, `synchronous=FULL` | 0.31 ms | 0.35 ms | 0.39 ms |
| Insert, compiled each time, `FULL` | 0.32 ms | 0.44 ms | 0.50 ms |
| Insert, prepared, `NORMAL` | 0.03 ms | 0.06 ms | 0.08 ms |
| Insert, compiled each time, `NORMAL` | 0.04 ms | 0.13 ms | 0.16 ms |
| Read of one row, prepared | 0.02 ms | 0.02 ms | 0.02 ms |

Each value is from 700 edits. The slowest hundredth of the inserts with
`FULL` took 6 to 13 ms with plain SQLite too.

An import of 200,000 rows, 500 in each transaction, into a table with
200,000 rows, beside another program that commits one row five times a
second and waits for the durable answer:

| | Import that never waits | Import that waits every 5,000 rows |
|---|---|---|
| The import is durable after | 12 to 15 s | 15 to 17 s |
| Single edit, median | 0.76 s | 0.18 s |
| Single edit, 99 % | 3.2 s | 0.45 s |
| Single edits under a second | 64 % of 79 | all of 215 |

Of the 0.76 s, the wait for the write lock was 0.03 s in the median and
at most 1.6 s. So the promise of a second holds for an import that waits.

A program that never stopped for 60 s wrote 1,365,000 rows, and they were
all durable after 104 s, about 13,000 rows a second. After about ten
seconds, none of its later rows became durable until it stopped.

The first scan of a catalog of 3,000 invented films by `library-operator`,
225,000 rows, took 3.3 s with plain SQLite, 6.3 to 7.6 s with the
triggers, 21 to 24 s with an agent and one other node, and 40 s with
Corrosion, which ran once. The second scan took 3.4 s, 4.1 to 4.9 s,
3.7 to 4.1 s, and 15 s. Why the first scan is slower beside an agent is
open.

An agent can leave the write lock free for as long as it had it, when a
program writes. In one round, that made the import above faster, 4 s
instead of 7 to 11 s, and single edits durable later, 1.6 s instead of
0.76 s in the median. So it is off (`leavesTheLock`).

## What is left

- A program that sets `seq` in `liken_state` to the number that the store saw
  last is not noticed until the next event of the core.
- When a program lowers `seq` in `liken_state`, the store calls the healthy
  file damaged, and the agent refills it. An edit that had no checksum yet
  does not come back from the old file.
- A file that lost its header gives rows back only for a table that has
  a sealed row, and only with the columns of the accepted schema.
- A node that is off for good and has a `DatabaseCopy` holds up a copy
  that is not whole, until a person deletes that object or the `Node`.
- The times of the comparisons in the status can be an hour old. The
  metrics have the exact ones.
