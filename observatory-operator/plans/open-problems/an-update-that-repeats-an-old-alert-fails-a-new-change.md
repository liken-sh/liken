# An update that repeats an old Alert fails a new change

Open bug, recorded on 2026-12-22. A unit test reproduced it on
2026-12-22.

An INDI property stays in the state `Alert` after a driver refuses a
change. When the operator sends a new change to that property, a driver
can report the property once more before it handles the change. That
report has the old value and the old `Alert`. It can come from the
driver's poll, or from another client that asks for the definitions.

`reply` in `indi/send.go` returns an `AlertError` for any `Alert` that
arrives after the send. So `Settle`, `Answered`, and `Accepted` report
that the driver refused the new change, although the driver has not read
it and can still accept it.

A camera's cooler is the most exposed. `setTemperature` in `cooler.go`
waits with `Answered` on `CCD_TEMPERATURE`, which camera drivers also
send on a poll. A cooler whose last setpoint failed can fail a retry
this way. The time between the send and the driver's first reply is
short, so this should be rare. No real driver has shown it.

## Evidence

- `indi/send.go`, `reply`: it compares the update's sequence number with
  the send, and then returns an `AlertError` for the state `Alert`. It
  does not compare the values.
- `cooler.go`, the comment on `setTemperature`: it says that an `Alert`
  state left from an earlier setpoint does not fail a retry. That is
  true only until the driver repeats the state.
- `indi/send.go`, the comment on `Answered`: it says to use `Answered`
  only for a property that the driver does not also send on a poll.

## The reproduction

A test in a `synctest` bubble defines `CCD_TEMPERATURE` in the state
`Alert` with the value 10, and calls `SetNumbers` with -10. The server
then sends an update with `Alert` and 10, and one second later an update
with `Ok` and -10. The test calls `Settle` and wants no error. It failed
in each of 20 runs with:

```
Settle returned "indi: Camera.CCD_TEMPERATURE is Alert", want the Ok reply with -10
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

What proves that a driver refused a change? An `Alert` with the old
values, and no `Busy` before it, can be a repeat of the earlier refusal.
A driver that refuses a new value and keeps the old one can send exactly
the same update.

- Ignore such an `Alert` when the property was already in `Alert` at the
  send. A real second refusal then ends only at the caller's deadline,
  and the error is a timeout that does not name the refusal.
- Ignore it for a short time after the send, and accept it as a refusal
  if nothing else arrives. That reports a real refusal late. It also
  needs a limit that fits drivers that poll at different rates.
- Use the message that a driver usually sends with a refusal as the
  proof. INDI does not require one, so a driver that sends none would
  still need one of the other rules.
