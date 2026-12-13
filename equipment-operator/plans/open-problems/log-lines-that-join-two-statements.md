# Log lines that join two statements

Open problem, recorded on 2026-11-18. Checked against the code on
2026-11-19: a search of the Go files outside the tests for a format
string that holds `"; "` finds such lines, for example
`television_show.go:36`, `"%s; asked Television %s to show Display %s"`.

Some log lines join statements with a semicolon. Some say the
operator "asked" a television to do something when it sent a
command. The rewrite in
[root plan 93](../../../plans/93-finish-the-plain-words-rewrite.md)
left both because tests match many of the strings.

The voice guide no longer has a rule about semicolons.
[The log guidance](../../../brand/messages.md#log-lines) calls for
one line connecting a user action, the command, and the response.

## What would confirm it

Search the Go files for `"; ` inside the string of a log call.

## What a fix has to decide

Should the second statement become a field on the same line? For
messages outside a user action, would separate lines be clearer?
Which tests can match less of the text?
