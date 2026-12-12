# Messages

Someone investigating a failure may have just one line of output to
work with. Give them enough information to decide where to look
next. Use the [project voice](voice.md) and read the message as it
will appear in the terminal, in a log, or in `kubectl describe`.

## What every message contains

Identify the operation and the object involved. When a request
succeeds but a required field is empty, for example, the person
debugging the client needs to know which response to inspect.

```text
tmdb /3/configuration: missing or empty images.secure_base_url
```

The client checks the decoded string. It can't tell whether the
server omitted the field or returned an empty string. Be as precise
as the evidence allows.

When a value is invalid, show the value and the requirement. Include
units on both sides of a comparison. Quote strings that might be
empty or contain spaces, using `%q` in Go or `{:?}` in Rust. Never
print a token or other secret.

If the outcome might surprise the reader, explain it. After a
download fails, for instance, can the operator still use the previous
version? If it will retry, say when. Give a concrete next step when
you know what will fix the problem. Avoid guessing or assigning blame.

Use plain text in terminal output. Preserve the spelling and case of
identifiers. Backticks and asterisks appear literally in `kubectl`.

## Capital letters and periods

Start error values and text following a command's name in lowercase.
A caller may include the error in a longer message. Capitalize the
standalone message in a condition, an `Event`, or a structured log
entry. Keep the original case of a field path or kind even at the
start of a line. Omit the final period in all these cases.

## Error values in Go and Rust

Read the entire chain of errors. Each caller should add only the
context it can supply. For example, `os.Open` already reports the
path and the operating system's error. Its caller can explain why
it was opening the file.

```text
reading the machine configuration: open /etc/liken/machine.yaml: permission denied
```

Use a phrase such as `reading the machine configuration: %w` to wrap
the cause. Repeating “failed to” at every level makes the cause
harder to find. If you have no context to add, return the error
unchanged. Log it where you handle it so the same failure appears
once in the log.

Keep the cause last. A sentinel error that callers check with
`errors.Is` can come first, followed by the details. Compare errors
by value or type with `errors.Is`, `errors.As`, or a Rust enum.
Depending on the wording makes a future edit a compatibility change.

When a tool, daemon, or provider reports a failure, preserve its
diagnostic text in the error and in the status or record of the
failure. Include the relevant stderr, error string, or response
without paraphrasing it. Check for sensitive data before exposing it.

## Errors that a person reads

A command prints the error once on stderr and exits with a nonzero
status. Prefix a script's errors with its name so someone running a
pipeline can identify which script stopped.

Put advice at the end of the message the user sees, including in
admission webhook responses. Name the command to run or the field
to change. If you've identified a defect in `liken`, say what
information to include in a report.

## Log lines

Use a consistent message for each operation so people can search
for it. In a structured log, put the variable details in fields.

```go
slog.Warn("The scan pod exited", "pod", name, "exitCode", code)
```

Use lowerCamelCase keys consistently across components. Name the
object field after its kind, such as `pod` or `machine`, and use
`error` for the error. In formatted logs, start with the component
prefix and describe the operation, the object, and the cause in
that order.

For a user action such as a volume change, log one line connecting
the request to the command the operator sent and the device's
response. Log the details of retries. Skip routine polls and status
writes that change nothing.

## Conditions and Events

A condition describes the current state. Its type and reason
identify the situation. Use the message to explain what the operator
observed and what that means for the user.

For example, suppose a firmware catalog fails validation. The
condition type is `Ready`, the status is `False`, and the reason is
`ChecksumMismatch`. Explain why the operator won't start a new scan.

```text
No new scans will start for this catalog because the SHA-256 checksum of firmware-09139-stable.xml.zst doesn't match the catalog metadata
```

When the reader needs to change a field, include the field path and
its current value. If an operation failed, describe the resulting
state before giving the cause.

On a transition, `Recorder.SetCondition` posts an `Event` with the
same reason and message. Write the message in the present tense so
it makes sense in both places. For an action that doesn't change a
condition, use the past tense to describe what the component did.

See the [operators skill](../.agents/skills/operators/SKILL.md) for
when to post an `Event`, and [Names](names.md) for condition types
and reasons.

## Test failures

Someone reading CI output should be able to identify the failing
case without opening the test. Report the actual result first,
followed by `want` and the expected result. If the test checks the
same value at different times, say when the check failed.

```go
t.Errorf("after the retry, got %d scan pods, want 1", got)
```

Explain why you expected that result when it isn't obvious. Report
setup failures the way you would any other error, for example
`t.Fatalf("creating the PersistentVolume: %v", err)`.
