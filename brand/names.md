# Names

Choose a name someone familiar with the subject would think to
search for. If the device documentation calls something a logical
address, use that term in the driver and the manual. If the driver
calls it a device ID, the reader has to work out whether those are
the same thing.

Use the [project voice](voice.md) when you name things. Keep the
vocabulary consistent across code, flags, logs, and documentation.
When two terms mean different things, make the distinction clear.
For example, the receiver's current input can differ from the input
a `Player` requested.

## Every name

Choose the detail that helps a reader decide when to use the code.
Someone looking for a way to replace a file atomically can find
`writeFileAtomically`. Calling it `safeWrite` leaves them guessing
which failures it protects against.

Name code for its behavior. A name that describes its age or quality
stops being useful as soon as someone changes it. Follow the
conventions of the language, including `New` for a Go constructor.

Use short names where the reader can see the definition. A Go receiver
or loop index can be a single letter. Spell out names people encounter
far from their definitions, such as exported functions, fields, flags,
metrics, and log keys. Keep familiar abbreviations like HDMI, DRA, and
EDID.

Include units when the type doesn't specify them. A field named
`timeoutSeconds` makes the unit explicit. A Go `time.Duration` already
specifies how to interpret the value.

Phrase booleans so the positive case reads naturally. It's easy to
misread a condition like `!notReady`.

## Packages, files, and directories

Group related behavior by subject. A developer looking for code that
records Kubernetes events should find it in `kubernetes/events`.
Read an exported name as it will appear at the call site. In
`events.Recorder`, the package already tells you what it records.

In Go, omit the `Get` prefix on accessors. For example, use
`receiver.Volume()` to read the current volume and
`receiver.SetVolume(level)` to change it. Avoid generic suffixes
such as `Manager` when a more specific name describes the job.

## Tests

Name the behavior the test verifies and the circumstance that makes
it interesting. A developer reading a failure in CI should be able to
tell what's at risk before opening the test.

For example, `TestFailedDownloadPreservesCatalogETag` tells the
reader which value must survive a failed download. In a table-driven
test, let the case name supply the detail that varies, such as
`checksum mismatch` or `connection closed during download`.

## Names in the API

A Kubernetes user may wait for a condition in a script or filter
`Event`s by reason. Treat a change to either name as an API change.
The same applies to kinds, fields, labels, flags, metrics, environment
variables, published skills, and URLs. During a writing review,
identify consumers and propose a new name separately.

- **Kinds.** Use a noun for the resource, such as `Receiver`.
- **Fields.** Use lowerCamelCase. Spell out words and include units
  for numeric values where the type leaves them ambiguous.
- **Conditions.** Describe an observable state with an adjective or
  past participle, such as `Ready` or `Joined`. Check what both
  `True` and `False` would mean to a reader.
- **Reasons.** Use UpperCamelCase and identify the specific cause.
  For example, `Ready=False` with reason `ChecksumMismatch` tells
  you why a `FirmwareCatalog` isn't ready. The [message](messages.md)
  can identify the file and explain which checksum didn't match.
- **Published skills.** Name the task with a verb phrase, such as
  `declare-a-player`. The guide's filename determines the skill name.

Follow the [operators skill](../.agents/skills/operators/SKILL.md)
for component prefixes on `Event` reasons and where to declare them.
