# A store stays Synced while its reflector waits to watch again

Open bug, recorded on 2026-12-21. A unit test reproduced it on the same
day. A fix was written and set aside, because it makes a store count as
out of date for longer after the API server restarts.

With `Options.UnreadyOnWatchError`, `Synced` is false after a watch request
that failed or got no answer (`open` in `informer/open.go`). Nothing
marks the store between the end of a watch and the next request. client-go's
reflector waits there: 0.8 to 1.6 seconds at first, and twice as long each
time, up to a minute, while watches keep ending within two minutes of each
other. So on a network that drops again and again, `Synced` stays true for
the whole wait, and the store misses every change.

One drop on a quiet network isn't affected. The first wait is short, and the
request after it fails within seconds.

## Evidence

- `defaultBackoffInit`, `defaultBackoffMax`, and `defaultBackoffReset` in
  `tools/cache/reflector.go` of client-go 0.37.3 set the waits.
- In a test with a fake network that dropped repeatedly, `Synced` was true
  for up to 45.8 seconds after a drop.

## The reproduction

The test starts a store with `UnreadyOnWatchError` over a connection with the
pings of `informer.ForConfig`, and lets it run for ten minutes. Twelve times,
it drops the network, waits 11 seconds (5 for the ping, 3 for its answer, and
3 for the watch), reads `Synced`, and restores the network for a minute.

```go
network.drop()
time.Sleep(found)
synctest.Wait()
if c.Synced() {
	t.Errorf("drop %d: Synced() = true %s after the network dropped, want false", drop+1, found)
}
```

It fails on the sixth, the eighth, and the ninth drop. The test is not in the
tree, because a failing test cannot land on `main`.

## What a fix has to decide

How long an operator may do nothing after the API server restarts, in
exchange for never acting on an old store.

- **Mark the store when a watch ends and no other is accepted within 3
  seconds.** This is the fix that was written, and every drop in the test is
  then found within 11 seconds. But a restarted API server usually accepts
  the resumed watch and then ends it with a `410`, because its watch cache
  starts empty. The reflector waits before it lists again, for as long as the
  outage had made its backoff grow, and with this fix the store counts as out
  of date for that wait. In 200 runs against a fake API server that was gone
  for 30 seconds and then sent one `410`, the median time until `Synced`
  stayed true grew from 8 to 44 seconds. `theater-operator` changes no volume
  and no power in that time, and the screen of a `Recorder` says that the API
  server doesn't answer.
- **The same, with a lower limit for the reflector's wait.** This would
  shorten both cases. `ReflectorOptions` has a `Backoff`, but
  `InformerOptions` in client-go 0.37.3 doesn't pass one on, so `informer`
  would have to run the reflector itself or change client-go. A lower limit
  also means more requests to an API server that is starting.

Whichever is chosen, a related gap needs the same care. `informer` counts a
store as current when the API server accepts a streaming list, and the
objects arrive after that. In a test with an outage of 20 seconds and a list
that took 20 seconds, `Synced` was true for 23 seconds with the objects from
before the outage. The `initial-events-end` bookmark marks the end of such a
list.
