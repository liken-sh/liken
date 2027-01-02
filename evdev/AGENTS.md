# Working on evdev

This directory contains `evdev`, a Rust crate. `README.md` says what
it is for.

## How it runs

The crate runs inside the process of each program that links it
through a path dependency. To list them, run
`grep -rl --include=Cargo.toml 'evdev = ' .` at the top of the
repository. A change here reaches each of them in the same commit, so
run the tests of the crate and of each program.

## Design

The crate has what two programs need, and only that. A rule about a
key or about the choice of a node belongs to the program.

`src/device.rs` has every `unsafe` block: the ioctls of an input
device, which no other crate of the repository has, and the
registration of the node with tokio. The kernel writes the answer of
an ioctl into a space that is already full of zeros, because it can
write fewer bytes than the space has.

`Records` takes anything that gives the bytes of a node, so a test of
a program sends its events through a pipe.

The tests need no input device. They check the numbers of the ioctls
against the values of the C macros, and the kernel refuses each of the
ioctls for a file that is no input device. That a real device answers
them is checked by hand.
