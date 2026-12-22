---
name: commit-messages
description: Writes a commit message or the description of a pull request for the liken repository - the first line, the reason in the body, the evidence, and what the change leaves open. Use before every git commit and before opening or editing a pull request.
---

# Commit messages

The reader has the diff, so the message gives what the diff can't show: why
the change was made and, if you know, how we learned it was needed. The
history is public, so the privacy rule of the root `AGENTS.md` applies.

## The first line

Say what changed in the behavior of the system, as a command, in at most 72
characters with no period, because release notes publish it as written:
"Read a pushed image's labels again when the registry answers 404". A
commit that only bumps a pin starts with "Move" and gives the version, and
the reason if it fixes a known fault: "Move the kernel to <version> to fix
<CVE id>".

## The body

Give the reason in a paragraph or two, and what the change leaves open,
such as a cause we don't know or a check that wasn't run. Include evidence
you have seen, such as an error's text or a measurement with its
conditions, and never a date, error, or measurement you haven't. Link
issues and plans ("Closes #123"). An approach that was tried and replaced
belongs here, not in a code comment.

Write each paragraph as one line, because GitHub shows hard-wrapped text as
ragged lines. Leave out file lists and test checklists.

## Make the commit

- In a worktree of your own, stage every changed file with `git add .`, so
  that the hooks check the same tree that the commit contains.
- Pass the message from a file or a heredoc, as in
  `git commit -F - <<'EOF'`, so that a backtick reaches git unchanged.
- Trailers such as `Co-Authored-By` go last, after a blank line.
- A pre-commit hook can change a file, and the commit then fails. Check the
  commit's exit status, and do not pipe the command into a filter that
  hides it. Run `git add .` and the same commit again. Do not amend, and do
  not pass `--no-verify`.

"Branches and landing" in the root `AGENTS.md` says how a commit gets to
`main`.

## Pull requests

Work in this repository goes to `main` directly, with no pull request. For
one to another repository, such as an upstream project, use the commit's
message as the description, or describe the whole change when it has
several commits.
