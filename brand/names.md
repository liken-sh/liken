# Names

Use the word that someone who knows the subject would search for, and use
the same word in the API, flags, logs, and docs.

Kinds, fields, condition types, reasons, labels, flags, metrics,
environment variables, skill names, and URLs are public API. Propose a
rename separately from other work.

- Don't repeat the kind in an object's name: `living-room`, not
  `living-room-cec`.
- Kinds are nouns.
- Fields are lowerCamelCase with words spelled out. Include the unit when
  the type doesn't carry it: `timeoutSeconds`.
- Condition types are adjectives or past participles that make sense as
  `True` or `False`: `Ready`, `Connected`.
- Reasons are UpperCamelCase and name the specific cause:
  `ChecksumMismatch`. The [operators skill](../.agents/skills/operators/SKILL.md)
  covers the prefix for an `Event` about another component's object.
- Published skills are verb phrases. A guide's filename is its skill name.
