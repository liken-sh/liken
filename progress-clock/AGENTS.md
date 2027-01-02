# Working on progress-clock

This directory contains `progress-clock`, a Rust crate. `README.md` says
what it is for.

## Design

The crate reads no clock and no file, except for `now` and for the random
number of a `Clock`. Each caller gives the time in milliseconds.

`kubernetes/progressclock` is the same in Go, for the operators. The files
in `testdata/` have cases that the tests of both read, so a change to a
rule changes both. `media-operator/testdata/progress-order.json` has the
cases for the order of two versions.

## Finding things

To list the programs that link the crate, run
`grep -rl --include=Cargo.toml progress-clock .` at the top of the
repository. Run the tests of each after a change.
