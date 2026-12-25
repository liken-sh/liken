# 12, A durable copy leaves its node

Proposed on 2026-12-25. Nothing is built.

## The problem

A person who wants to take a disk out of a node waits for `SafeToRemove`
on its `DatabaseCopy`. For a durable copy, that condition has two faults.

1. **`True` can be wrong at once.** The copy goes on confirming edits after
   the agent wrote `True`. A program on another node can get the answer that
   its edit is durable because of this copy and its own, while a third copy
   is still behind. When the person then erases the disk, the edit is on one
   disk only. A test of the core shows this. The object says `False` only
   after the next report of the agent, up to about 10 seconds later.
2. **`True` may never come.** Each row and each lost record of another node
   asks for a new comparison, and the comparison waits for a quiet moment.
   In the lab, four nodes wrote twice a second, and the condition stayed
   `False` for the 150 seconds of the writes.

Both have one cause: a copy cannot be free to go while others still rely on
it.

## The design

### A person asks with a deletion

`kubectl delete databasecopy <name>` asks a durable copy to leave, when its
node is cordoned. A finalizer of the agent holds the object, so `kubectl`
waits. When the command returns, the disk can go.

- The cordon alone is no request, because each reboot and each update
  cordons a node.
- A deletion cannot be taken back, and the guide says so. After an uncordon,
  the node gets a new copy, which fills from the others.
- The deletion of the `Database` or of its namespace is no request, although
  it also sets a `deletionTimestamp` on each copy.
- On a node that is not cordoned, the request waits and the copy goes on
  counting. A condition says since when, and that the copy leaves at the next
  cordon. A later reboot also cordons the node, so the guide says that too.
- A durable copy that no longer matches the selector goes the same way,
  without a deletion. There, a limit of the [design](00-design.md) stays: the
  other nodes take the copy out of the number of durable copies when they see
  the label, before it proved anything. A program that catches up in that time
  can miss an edit. The mark in the messages below does not help here, because a
  node that is not linked to the copy cannot know that it still matters. So the
  guide uses the deletion, and names this weakness of the label.

`SafeToRemove` on a durable copy that counts is `False` with a reason of its
own, `CountsForOthers`, and the message names the command. On a copy that
never counts, it stays as it is.

### A copy stops counting

Every message from one copy to another says whether the sender counts. A copy
counts when it is durable, the API server has its object, and it did not stop.
A receipt, an answer in a comparison, and an announcement prove something for
`copies` only when two things are true: the message says that the sender
counts, and the receiver sees the sender as durable. When a label changed,
either side can have the old view, and the other one then prevents a wrong
proof.

Messages can overtake each other, because receipts do not wait behind rows. So
the mark uses the number that each message has in its session, as the site of
the sender does: a receiver ignores a mark with a lower number than the last
one. A new session starts again.

A receipt that does not count still moves the stream, or the sender would send
the same rows again. It proves nothing for a wait or for another copy. After
the stop, the programs on the node of the copy cannot count its own disk
either.

A copy that does not count goes on as before in every other way. It takes
rows, sends them, answers, and stays in the number of durable copies that a
program needs to catch up. So no peer waits for it, and a program that
catches up still meets each confirmed edit.

### The order

1. No pod has the copy.
2. At least `copies` other durable copies are linked and count. Until then
   the copy goes on counting.
3. The agent saves on the disk that the copy stopped, and then tells the
   core.
4. The core begins a new comparison with each durable peer. A comparison
   proves something only when it began after the stop, when the copy was whole
   at that moment, and when every message of the peer in it counts, the
   receipts for its rows too.
5. The copy can go when all of this is true at one moment:
   - It is whole. When it loses something after the stop, every proof is void,
     and the comparisons begin again.
   - `copies` peers are linked and count, one such comparison with each of them
     is complete, and they confirmed every edit of this copy and each of its own
     lost records, the later ones too. A new life of a peer ends its proof.
   - The author of each later row is linked, or a comparison proved the row.
     That is `SafeToEvict`.
   - Nothing else keeps `SafeToRemove` at `False` today: no repair runs, no row
     is in doubt, and no damaged file in `kept/` has edits that did not come
     back.
6. The agent takes the lock that a mount needs, reads the commits, and checks
   step 5 once more. When the check fails, it frees the lock and goes on.
7. It saves a note that this copy may go, with the UID of the object. The note
   is a file of its own on the disk of the copies. After a sync of the note, the
   agent moves the files to `kept/`. After a sync of the move, it ends the
   finalizer. An error of the move stops it there.

**Why nothing is lost.** An edit that a program calls durable because of
this copy has a receipt that counts. The copy sent it before the stop, so it
had the row then. When it is whole at the begin of the comparison, it still has
the row or a later one, and the comparison covers it. That is also true for a
receipt that was under way at the stop and arrives later. Nobody counts on this
copy for a row that came later, so the comparison need not cover that one. This
is why writes on other nodes cannot delay the end.

**A lost record that this copy makes after that** needs no proof either.
Each copy that has the losing edit records the loss itself when the winner
reaches it. If the edit was durable, `copies` other nodes had it. If it was
not, its author has it on its own disk.

**Two copies that leave at once** cannot rely on each other. Each saves its
stop before it asks. If X accepts an answer of Y that counts, Y had not
stopped then. So the comparison of Y begins later, covers what Y had for X,
and gets an answer from X that does not count.

**A restart changes nothing.** The agent opens a copy with the stop from the
disk, and the comparisons begin again. A copy without that note counts only
when the agent says so.

**When peers go away after the stop,** the copy does not count again,
because the request stays. The proof is gone until enough peers are linked
again. Edits on other nodes can wait longer for their durable answer in that
time, and writes go on.

**A pod that mounts the copy** before the files moved is allowed. Its edits
need `copies` holders, as on a node that is not durable. The request waits
until the pod is gone, and the condition says so.

### One copy at a time

Two copies that stop at the same moment lose nothing, but both can wait
because neither counts. So the operator lets one copy of a `Database` leave
at a time. It writes the UID of that `DatabaseCopy` into the status of the
`Database`, after a live read of the copies, and with the `resourceVersion`.
The UID matters, because a new copy on the same node has the same name. The
operator ends the claim after it read from the API server that the object is
gone. While no operator runs, a request waits.

No safety depends on the claim.

### After the copy is gone

- A durable node gets a new copy when it is uncordoned, or when a pod needs
  one. That follows from the API server and the disk alone, so a restart of
  the agent changes nothing.
- When an agent was killed after the move, it finds an object that is being
  deleted and no file. It ends the finalizer only when it finds the note of
  step 7. Without the note, the disk of the copies can be missing or be another
  one. Then the agent reports that and waits for a person.
- When an agent starts and finds both the note and the file, it was killed
  between the two. A pod can write now, so the agent removes the note, with a
  sync, before any mount, and begins again at step 4.
- When the Node is gone, the operator ends the finalizer. When the `Database`
  is being deleted, it does that after the last pod is gone, together with the
  finalizer of the `Database`. Until then its copies go on counting, also when
  a foreground deletion has marked them. So no namespace hangs, and no pod
  loses its durable answers.
- When a person removes the finalizer by force, the copy stays stopped. The
  agent makes the object again, and the copy counts only when the API server
  has the new one.

### What the person sees

Somebody stands beside the machine while a request waits. So the condition
names the step that is missing and the nodes that it is about. Examples are
the pod that has the copy, "only one other durable copy is linked, and two are
needed", the copy that leaves first, and the peer whose comparison is not
complete.

## Who builds what

| Part | Work |
|---|---|
| Core (`replica/`) | The mark in each message. An input that says whether the copy counts, at the start and later. The comparisons after a stop, and their repetition. One answer: whether the copy can go, or what is missing. |
| Agent | The finalizer from the first version of each object. The note of the stop on the disk, written before the core hears of it. The cordon and the deletion as events. The condition with what is missing. The move to `kept/`. No new copy on a cordoned node without a pod. |
| Operator | The claim. The end of a finalizer that no agent can end. `patch` on `databasecopies`, for the agent too. A look at each place that leaves out a copy with a `deletionTimestamp`, because that state now lasts for minutes. |
| Manual | The guide to take a disk out, the step before an uninstall, and `CountsForOthers`. |

The core takes one call, `SetCounts(now, counts)`, and a field for the start.
The other two sides can build against that.

## Set aside

- **The cordon as the signal.** With three durable nodes and `copies: 2`,
  each reboot would leave only two that count.
- **An acknowledgement of the stop by the peers.** The order above does not
  need it, and a peer that is away would hold the request.
- **A leaving copy that takes no more rows.** Its contents would stand still,
  so one comparison would prove everything. But a peer that sends it rows
  would need a new kind of answer, or its comparisons would never be
  complete, and programs that catch up need those. The rule that only the
  rows before the stop need a proof gives the same end without that.

## How it will be proved

The first test is the one that shows the wrong `True` today. The simulator
gets a step in which a copy leaves, with these events at any moment:

- two copies in the same step, and a claim that ends early or names another
  copy
- a kill between the note of the stop and the end
- damage or an older file on the copy after the stop
- an author that sees a label late, and an answer that waited in a queue while
  the copy stopped
- a pod that mounts, writes, and ends between the last check and the move
- a start at which the disk of the copies is missing

The disk is wiped as soon as the copy can go. After that, three properties
must hold, as long as no other disk failed. Each edit that a program was told
is durable is on `copies` other durable disks. A program that catches up right
then has every such edit. A copy can go within a limited time while others
write.

The planted faults are today's behavior, a comparison that began before the
stop or while the copy was not whole, a stop that is saved after the first
question, a wait that a receipt without the mark answers, an answer whose mark
nobody reads, the mark of the last message to arrive in place of the last one
sent, and a finalizer that ends without the note.

In the lab, the drill `remove-disk` cordons a node under writes from every
node, deletes its copy, gives it an empty disk, and looks for each confirmed
edit.
