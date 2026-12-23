# Working on sky

`sky` is a Rust server with a Go client. [README.md](README.md) documents
each question, and it is the one description of the API. A change to a
field changes the README, `src/sky.rs`, and `client/questions.go` in the
same commit.

## How it runs

The server is a container in the pods of other components, so a
change here affects each operator that imports `client` or runs the image.
Run their tests too when you change the client or the fake.

## Design

- **The server computes facts, and its clients decide.** A rule such as
  "the night is over at astronomical dawn" belongs in the operator that
  has the rule.
- **An answer depends on its question and the table of the Earth's
  orientation, and on nothing else.** The server never reads the clock. A
  client sends the time, so a test of the client gets the same answer
  every day.
- **The Go client refuses an answer that lacks a field it knows.** It
  gives `ErrNoAnswer`, because a zero would send a mount to the wrong
  place. So a client doesn't work with a server that is older than one of
  its fields. A field that can be `null` has the tag `sky:"nullable"`.
- **All the math goes through `libm`.** The methods of `f64`, such as
  `sin`, call the C library, and its last digit can change between
  versions. The answers that the Go fake has must be the same on every
  machine.
- **A limit protects the other clients of the socket.** A new field needs
  a range or a length, and `question.rs` reads every field, so that each
  refusal names the field and its value.

`sky.rs` names the fields of the questions and the answers. The other
modules know nothing about JSON or HTTP, except `question.rs` and
`server.rs`.

## The two sets of saved values

- `testdata/` has values that ERFA, astropy, and JPL's ephemeris gave.
  They judge the calculations. `make reference` computes them again. Never
  change one to make a test pass. If a new release of the `celestial`
  crates goes over a limit in `tests/reference.rs`, that is a finding to
  report.
- `client/clienttest/answers/` has the default answers of the Go fake,
  which this server gave. `make answers` writes them again from the
  questions in the same files. After a change to an answer, run it and
  read the diff.

## Bumps

The four `celestial` crates come from a commit of a fork, which
[`plate-solver`](../plate-solver/AGENTS.md) builds from too. Give all of them
the same `rev`, and move both servers together. When a release has what
`plate-solver` needs, take the crates of both from the release.
`celestial-eop-data` has a version of its own and releases often. Each
release moves the end of the Earth orientation table. An image that is older than the
end of its table answers with `earthOrientationExpired`, so take a new
release at least twice a year.
