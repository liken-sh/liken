# Names

Use the word that someone who knows the subject would search for, and use
the same word in the API, flags, logs, and docs.

Most things already have a name in their field. Use it instead of a metaphor, an image of an old
device, or a word of our own. When you find no name, propose one to the maintainer before it goes
into the API, the code, or a screen.

Kinds, fields, condition types, reasons, labels, flags, metrics,
environment variables, skill names, and URLs are public API. Propose a
rename separately from other work.

- Don't repeat the kind in an object's name, even as a synonym:
  `living-room`, not `living-room-cec` or `living-room-tv`.
- Spell out the words in a field's name, and include the unit when the type
  doesn't carry it: `timeoutSeconds`.
- Condition types are adjectives or past participles that make sense as
  `True` or `False`: `Ready`, `VolumeCapped`.
- Reasons name the specific cause, such as `ChecksumMismatch`. When the code
  can't tell causes apart without reading an error's wording, name the
  operation that failed: `SetVolumeFailed`. The
  [operators skill](../.agents/skills/operators/SKILL.md) covers the prefix
  for an `Event` about another component's object.
- Metrics start with the component's name without `operator`, and end with
  the unit or `_total`: `audio_reconcile_errors_total`.
- A guide's filename is the name of its published skill.
