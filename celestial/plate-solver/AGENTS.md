# Working on plate-solver

`plate-solver` is a Rust server with a Go client. [README.md](README.md)
documents each question, and it is the one description of the API. A change
to a field changes the README, `src/stars.rs` or `src/solve.rs`, and
`client/questions.go` in the same commit.

## Design

- **A wrong answer is far worse than no answer.** A mount moves to where
  the answer says it is. `src/solution.rs` checks every match that
  `celestial-solver` accepts, and `tests/solve.rs` asks about random stars,
  about stars that are there several times, about stars from elsewhere,
  about stars in one corner, and about optics that distort the frame. Add a
  case there with every change to a parameter or to a check.
- **A narrow width means a good focus, so it has to be true.** An autofocus
  moves toward it. `tests/stars.rs` has rings of every size. A frame without
  a width has a `null`.
- **Each question has a process of its own.** `src/worker.rs` explains why.
  Don't move the work to a thread: nothing can stop it there.
- **The memory doesn't depend on the frame.** `src/stars.rs` searches a
  tile at a time. Don't read a whole frame into memory.
- **All the math goes through `libm`,** as in [`sky`](../sky/AGENTS.md), so
  that the saved answers are the same on every machine.

## The tests have a synthetic sky

`tests/field/` makes a catalog, a camera, and frames from random numbers.
Gaia's license doesn't let this repository have a part of a real catalog.
So the tests prove the geometry, the refusals, and the rejection, and they
don't prove that crowded fields solve. Before you change a parameter of the
detector or the solver, measure it on real survey plates, as
[the design](plans/00-design.md) describes, and on plates that you didn't
tune it on.

`client/clienttest/answers/` has the default answers of the Go fake.
`make answers` writes them again. Read the diff before you commit it.

## The celestial crates

`Cargo.toml` takes the celestial crates from a commit of a fork, because no
release has the four changes that this server needs. [The
design](plans/00-design.md#why-the-crate-comes-from-a-fork) describes them.
The fork's branch `for-liken` has a commit for each change, and each is for
the upstream project to take. Keep changes that only this server needs
out of them.

Every celestial crate has to come from the same commit, or their types don't
match. So give all of them one `rev`, in `[dependencies]` and in
`[dev-dependencies]`, and in [`sky`](../sky/). `latest.sh` reports a newer
release than the one that the fork is based on. After a move to another commit, run `make answers` and
read the diff.
