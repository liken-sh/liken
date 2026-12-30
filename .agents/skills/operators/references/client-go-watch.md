# Watch a collection with client-go

Read this file before you write or review the code of a watch: an
informer, its handlers, its imports, or the test of its handlers.
`SKILL.md` has the decision to watch through client-go and the guards
that every watch must meet.

Contents:

- The lean form: the imports and the decode
- The measured cost of the lean form
- The differences between the reflector and the guards
- The code of a watch
- The log of a watch that fails
- The test of the handlers

## The lean form

An operator imports only `k8s.io/client-go/tools/cache`,
`k8s.io/client-go/dynamic`, and `k8s.io/client-go/rest`. It decodes
each object into its own struct with
`runtime.DefaultUnstructuredConverter`. It does not import
`dynamicinformer`, `informers`, or `kubernetes` (the typed clientset),
because those link a client and an informer for every built-in kind,
and that doubles the size of the binary. The operator keeps its own
client for reads and writes. Only the watches use client-go.

`k8s.io/client-go/util/workqueue` is allowed only when a queue for
each object makes the code simpler.

The client-go version follows the Kubernetes minor version that
`liken/k3s/VERSION` pins. `ci pins` fails when two modules use
different versions of one dependency.

## The measured cost

`bluetooth-operator` plan 09 measured its port on 2026-09-27. Each
binary ran only its three watches against a k3s v1.36.3 API server in
Docker, with client-go v0.36.3, and linked every package of the
operator.

| | Hand-written loop | client-go, lean form |
|---|---|---|
| Stripped binary (the image is `FROM scratch`, so the same) | 15.0 MB | 19.9 MB |
| Linked Go packages | 354 | 474 |
| RSS, idle, 50 objects | 16.0 to 16.9 MB | 21.0 to 22.4 MB |
| RSS, idle, 250 objects | 18.4 MB | 25.5 MB |

The earlier research used one watch, and it measured a binary of
39.1 MB that used `dynamicinformer`. A transform that removes
`metadata.managedFields` before the informer stores an object lowered
the RSS at 250 objects from 28.2 MB to 25.5 MB. On that date, a
two-node test cluster ran seven operator pods on one node and four on
the other that did not link client-go yet. At 5 to 7 MB for each pod,
the port cost about 20 to 50 MB on each node, which matters on a
1 GB machine. The port removed 309 lines of code and 682 lines of
tests, and added 264 lines of code and 326 lines of tests.

## The differences from the guards

The reflector does not meet the guards in `SKILL.md` exactly. These
differences come from a reading of `tools/cache/reflector.go` in
client-go v0.36.3:

1. After a `410`, it waits a backoff of 0.8 to 1.6 seconds before it
   reads the collection again.
2. When a watch closes in under a second with no event, the reflector
   reads the collection again after the backoff. It does not resume.
3. It never treats a watch that delivered an event as short.
4. It measures a watch's life from the request, not from the `200`.
5. Its backoff resets after two minutes with no failure, not after one
   watch that ran for a second.

The organization accepts them, because none of them loses an event.
Differences 1 and 2 cost one more read of the collection, or a read
that happens a second later. Differences 3, 4, and 5 change only how
long the reflector waits during a fault. The reflector also reads with
a streaming list (`WatchListClient`, on by default from v0.36). When
the API server rejects a streaming list, the reflector uses a plain
list.

## The code of a watch

`kubernetes/informer` has the skeleton below. `Start` runs one watch
of a `Source`, with the `Handler`, `Synced`, and `Reopened` of its
`Options`. `Convert` decodes each object, and `Report` logs an object
that does not decode. `bluetooth-operator` is the reference for the
handlers: they are in `requestwatch.go` and `editwatch.go`, and the
tests beside each file run them through the real reflector against
the fake server of `watch_test.go`.
`liken/kubernetes/watch` has `liken`'s handlers. `WakeOnChange`,
`WakeOnEdit`, and `WakeOnContent` are for a collection whose
`Transform` trims each object to the fields that the pass reads.
`WakeOnAnotherWritersChange` is for an object whose status the pass
writes and another writer also changes.

- **One informer for each collection.** Call `informer.Start` once
  for each collection, with a `Source` that names the resource and
  its selectors. `Start` builds the `cache.ListWatch` on the dynamic
  client, runs `cache.NewInformerWithOptions`, and removes
  `metadata.managedFields` before it stores an object. Set
  `Options.Transform` only to drop other fields that no pass reads.
  The CSI drivers build their informer themselves
  (`git-csi-driver/listwatch.go`), so they call `kubernetes/watchlog`
  for the log of a watch that fails.
- **Convert, and report what does not convert.** A handler receives an
  `*unstructured.Unstructured`. For an object that was deleted while
  the watch was down, it receives a `cache.DeletedFinalStateUnknown`
  tombstone instead. Unwrap the tombstone, and decode with
  `runtime.DefaultUnstructuredConverter`. Log an object that does not
  convert, with its kind and name, and do not drop it silently. A
  tombstone can have no copy of the object at all. In that case,
  forget the object by the tombstone's key, or wake the pass.
- **A handler wakes the pass.** An operator that runs one full pass
  for each wake needs no queue. The handler sends on a channel with
  one slot, in a `select` that has a `default`, so a burst of events
  makes one wake. Sometimes the pass can read a collection before the
  informer's first read does. Then the watch also wakes the pass once
  when the informer has synced, so that an edit between the two reads
  is not lost. Set `Options.Synced` to wake the pass. `Start` runs it
  once, after the first read is in the store and the API server has
  answered the watch that follows it. When the API server refused
  that watch, `Collection.Synced` is false, and `Options.Recovered`
  runs once the API server accepts a watch, so set it to wake the
  pass too. A
  pass that waits until several collections are synced needs the
  `Synced` of each one to wake it, even a collection that only
  another loop acts on. When no object changes, the `Synced` of the
  last collection to sync is the only event that starts the first
  pass. Wait on
  `Collection.Done` before you close a channel that a handler or
  `Synced` sends on.
- **Filter the operator's own status writes.** `UpdateFunc` receives
  the informer's previous copy and the new copy. Wake only when
  `metadata.generation`, `metadata.deletionTimestamp`, or
  `metadata.uid` differ between them. A write to the status
  subresource changes none of them. After a gap in the watch, the
  informer reports each difference from its previous copy as an add,
  an update, or a delete, so the same rule covers the gap. The UID is
  in the comparison because an object that was deleted and created
  again with the same name during the gap arrives as an update.
- **Restart a watch whose selector changes.** A selector is fixed for
  the life of an informer. When the source of the selector changes,
  such as the address of the radio that the pass reads, cancel the
  informer's context. Wait until the old `Collection`'s `Done`
  closes, and
  start a new informer with the new selector (`followPeripherals` in
  `editwatch.go`).
- **Follow one object by name with `informer.WatchOne`.** It selects
  the object with the field selector `metadata.name`, because that is
  how RBAC matches a list and a watch against a Role's
  `resourceNames`. It gives the owner each version of the object. It
  gives nil when the object does not exist, and that includes the end
  of a first read that finds nothing. For example, the API pod of
  `audio-operator` follows its capture `Secret` and the
  `ConfigMap` of the client CA this way (`followCertificateObjects` in
  `audio-operator/api.go`).

## The log of a watch that fails

An API server can refuse a watch with `403` for a long time, for
example when an upgrade brings an operator's pod before its
`ClusterRole`. The reflector logs "Failed to watch" at each attempt,
about 190 times an hour for each watch. `informer.Start` takes those
lines out of the log and writes its own:

- "The watch failed, trying again until it succeeds", with the
  resource and the API server's message, once an hour for each cause.
- "The watch works again", with the time since the first failure, when
  the API server has accepted the watch for a minute. A watch that
  connects and fails in turns doesn't write it.

One watch writes at most ten lines an hour, whatever the causes, and the
tenth says that more are left out.

The same lines appear for a `404`, a `5xx`, a `401`, and an API server
that no route leads to. For a kind that a cluster can lack for good, set
`Options.Absent` to match the `404`. Then the log has no line about it,
and the store is empty and synced. The reflector logs nothing about a refused connection
or a `429`, and `informer.Start` adds no line for them.

`Start` changes the retries only in the first minute. It repeats a
list that the API server refused every 1 to 3 seconds, because the
permission often comes just after the pod. After that minute the
reflector's backoff applies, so an operator notices a permission
within about a minute.

A `404` can also be brief, for example while an API server starts. While the
store has objects, the informer keeps them, and takes the kind for absent only
after five minutes. When a kind that the operator has read stays away for that
long, the log says "The kind can't be read any more", and "The kind can be read
again" when it is back. A kind that the cluster never had gets no line. After a
restart of the operator the store is empty, and the first `404` counts. Set
`Options.AbsentAfter` when a pass undoes work because a kind is absent, as when
`theater-operator` releases a room.

When the operator must notice a missing kind or a new permission sooner
than the recheck of an absent kind, set `Options.AbsentRecheckAtFirst`.
It applies in the first minute, when an installation is still under way.
`recording-operator` uses it.

An operator that logs or reports a refused kind itself, for example in
`ListFailed`, must do so once and not at each attempt. `ListFailed`
runs at every failed list.

A pass that fails is tried again too, and each try fails for the same
reason. Give its error to `kubernetes/failurelog` and not to the log. A
new cause is logged at once, a known one again after an hour, and
"works again" after a minute without a failure. A pass that goes on
with the next object calls `Failedf` for each one, with the object's
name in the text, and `Done` at its end. Test it with a write that the
API server refuses for an hour (`firmware-operator/failedpass_test.go`).

A failure that the program tries again only after some minutes needs no
such log. The passes between the tries succeed, and the log would say
"works again" after each one.

To test an operator without a permission, start it with the context
from `apiservertest.CaptureLog`, call `Refuse` on the fake API server
for one resource, and call `Outlast` on the result. `Outlast` keeps
the refusal for an hour of the fake clock, counts the lines, gives the
permission, and waits until the operator works
(`firmware-operator/refusedwatch_test.go`).

## The test of the handlers

Point the dynamic client at a server from `kubernetes/apiservertest`
that serves a streaming list. The server sends an `ADDED` event for
each object, then a `BOOKMARK` with the annotation
`k8s.io/initial-events-end: "true"`, and then the script's events on
the same stream. Test the wake rule through that server, and leave the
reflector's faults to upstream. The server uses in-memory
connections, so the test runs in a `synctest` bubble and waits out a
backoff on the fake clock.
