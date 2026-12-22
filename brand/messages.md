# Messages

Someone reading an error, a condition, or a log line often has only that
line. Say what was being done and to what, what went wrong, and what to do
about it if we know. Include the offending value and what would be valid.

Messages are plain text, because `kubectl` shows Markdown literally. Keep
the case of an identifier, even at the start of a message.

Never include a secret. When a tool's output has one, replace only the
secret, before the text goes into an error.

## Error values in Go and Rust

- Start lowercase, with no final period, because callers wrap them.
- Add only the context that this caller has, and put the cause last:
  `reading the catalog films: open /data/films.db: permission denied`.
  A sentinel error can come first.
- Keep a tool's stderr or a server's response word for word, in the log and
  in status. After a failed command, it goes last, after the exit status.
- Quote a value that could be empty or contain spaces, with `%q` in Go and
  `{:?}` in Rust.
- Log an error once, where it is handled. Match on its type or value, never
  on its wording.

## Conditions and Events

- Start with a capital, with no final period.
- A condition describes the present: what was observed and what it means.
  `Recorder.SetCondition` reuses its reason and message for the `Event`.
- Leave a countdown to the log. "Trying again in 30 seconds" is out of date
  by the time someone reads it in a condition.
- An `Event` for an action that changes no condition uses the past tense.

## Log lines

- With `slog`, use a constant message for each operation, starting with a
  capital, and put the details in fields. Keys are lowerCamelCase. Name an
  object's key after its kind (`pod`, `machine`), and use `error` for the
  error.
- In a component that logs formatted lines, give the component, the
  operation, the object, and then the cause.
- A person's action gets one line covering the request, the command, and
  the device's response. If we refuse it, log the request and what refused
  it. Log retries. Skip idle polls and status writes that change nothing.

## Field descriptions

The `description` of a CRD field is Markdown, because it becomes the
reference manual, so put identifiers in backticks. Say what the field does,
its unit or format, its default, and what leaving it out means.
