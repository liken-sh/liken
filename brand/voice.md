# Voice

Someone who knows Kubernetes well may never have configured a telescope.
An experienced astrophotographer may be installing Kubernetes for the
first time. Respect both readers.

Use the established vocabulary of each field. When an explanation
crosses from one field into another, take the time to explain how the
two fit together.

> A `Receiver` represents an A/V receiver on your network. In its
> manifest, you specify which inputs are connected to which `liken`
> machines. When playback starts, `theater-operator` asks
> `equipment-operator` to turn on the receiver and select the
> input connected to the machine playing the media.

In the installation guide, follow that explanation with a manifest
that shows how to describe the wiring in `spec.inputs`.

## Explain one idea at a time

Give each idea as much space as it needs. A paragraph can explain
why a setting exists, what happens by default, and when you might
want to change it.

> The Linux Vendor Firmware Service (LVFS) doesn't notify clients
> when it publishes a new firmware catalog. By default,
> `firmware-operator` checks for updates every hour. To change how
> often it checks, set `--catalog-interval`.

Read the paragraph aloud. If you wouldn't say it that way to a
colleague, try again. A conversational tone is welcome, and so is
humor. Skip the sales pitch and let the explanation end when the
reader has what they need.

It's natural to say a server listens or a connection drops. Be more
specific when the mechanism matters. If you're explaining why an
operator acted on stale data, tell the reader where it read the data
and which update it hadn't received yet.

## Names

Use familiar terms for familiar things. A name in the code can be
misleading even if everyone on the project has gotten used to it.
Spell the identifier exactly, explain the behavior in ordinary
language, and flag the name for review.

For example, a troubleshooting guide can explain why Flux is still
running after you disable it.

> Before removing Flux, `cluster-operator` checks whether the
> `flux-system` namespace has the annotation `liken.sh/feature=flux`.
> If the annotation is missing or has a different value, the operator
> leaves Flux in place. Look for the reason `NotPlantedByLiken` in
> the `FluxTeardown` condition on your `Cluster`.

## Claims

Give readers enough information to check a claim. Identify the part
of the system responsible for the behavior, especially when it comes
from Linux, Kubernetes, or a device driver. Link to the relevant
specification or implementation when it helps explain a decision.

Include numbers that affect a decision. Show the actual value
alongside the limit, with units. When reporting a measurement,
describe the conditions of the test and distinguish what you
observed from what the system guarantees.

Avoid incidental counts and exhaustive lists that readers can
easily get from the code. A comment that says a function has three
callers can make someone hesitate to add a fourth. Explain what
each caller must do.

## Pages

Start with what the reader came to find.

- **Manual home page.** Show what someone can build with the
  component and link to the guides that will get them started.
- **Concepts.** Explain what problem the component solves and how
  it works. Introduce the relevant objects before discussing their
  fields.
- **Guides.** Describe the result and prerequisites. Walk the reader
  through the steps in order and show them how to check the result.
- **Reference.** Explain what the object is for and link to a guide
  that uses it. Make individual entries useful to someone following
  a link directly to a field.

When several pages need the same explanation, write it once and
link to it. Keep any warning that affects a decision next to the
step where the reader makes that decision.

## Comments

Explain the reasoning someone would need to change the code safely.
A good comment can save a maintainer from removing a check that
looks redundant or moving an operation ahead of its prerequisite.

For example, `firmware-operator` checks a small metadata file before
downloading a firmware catalog. The server sends an HTTP `ETag` that
identifies the version of the metadata. Here's why the operator waits
until the catalog download succeeds to save the new `ETag`.

```go
// If the download fails, keep the old ETag. If we sent the new
// ETag on the next metadata request, the server could return
// 304 Not Modified and we'd skip the download we need to retry.
```

Write complete sentences. Skip commentary that repeats the code.
Describe the current behavior and put the history of the change in
the commit message.

## Formatting

Use sentence case for headings. Use lists for steps, options, and
fields. Reserve bold for the term at the start of a list item.
Avoid em dashes and emoji.

In Markdown, use backticks for `liken` and for technical identifiers
such as commands, file names, Kubernetes kinds, field paths, label
keys, and hostnames. Include the backticks in CRD field descriptions
because they become part of the reference manual.

## Rewriting

Preserve the facts and the reasons behind design decisions. Compare
the revision with the original. Check conditions, exceptions, timing,
order, quantities, defaults, units, and what happens on failure. An
omitted field can mean something different from zero. What a user
requested in `spec` may differ from what the operator observed and
reported in `status`.

If a passage is ambiguous, read the surrounding text and the code.
If you're still unsure or the claim appears wrong, leave it alone
and report the issue separately.

Plans record what the authors knew at the time. Preserve the date,
status, measurements, constraints, and reasons for rejecting
alternatives. Keep a proposal in the future tense. A completed plan
can describe a design that the project has since changed.

Keep headings and filenames stable during a style edit. If you do
rename one, update incoming links and preserve published URLs or
provide redirects.

Edit the source of generated text. For example, revise the guide
that produces a skill or the schema that describes a field, then
regenerate the output.

## Related guidance

These principles apply throughout the project, including the sites,
source code, and commit history. Read the relevant guide for the
work you're doing.

- [Messages](messages.md) covers errors, logs, conditions, `Event`s,
  and test failures.
- [Names](names.md) covers code and public interfaces.
- [Instructions](instructions.md) covers `AGENTS.md`, skills, and
  briefs for other agents.
- [Commit messages](../.agents/skills/commit-messages/SKILL.md)
  covers commits and pull request descriptions.
