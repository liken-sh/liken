# Messages

Someone reading an error, a condition, or a log line often has only that
line. Say what was being done and to what, what went wrong, and what to do
about it if we know. Include the offending value and what would be valid.

Messages are plain text, because `kubectl` shows Markdown literally. Never
include a secret.

## Error values in Go and Rust

- Start lowercase, with no final period, because callers wrap them.
- Wrap with `%w` and the context that only this caller has, with the cause
  last: `read catalog "films": open /data/films.db: permission denied`.
- Quote values with `%q` in Go and `{:?}` in Rust.
- Keep a tool's stderr or a server's response verbatim, in the log and in
  status, after checking it for sensitive data.
- Log an error once, where it is handled. Match on its type or value, never
  on its wording.
- A command prints its error once to stderr and exits nonzero.

## Conditions and Events

- Start with a capital, with no final period.
- A condition describes the present: what was observed and what it means.
  `Recorder.SetCondition` reuses its reason and message for the `Event`.
- An `Event` for an action that changes no condition uses the past tense.

## Log lines

- With `slog`, use a constant message for each operation, starting with a
  capital, and put the details in fields. Keys are lowerCamelCase. Name an
  object's key after its kind (`pod`, `machine`), and use `error` for the
  error.
- A formatted line gives the component, the operation, the object, and then
  the cause.
- A person's action gets one line covering the request, the command, and
  the device's response. Log retries. Skip idle polls and status writes
  that change nothing.
