# Which build outputs should init clean up?

Open question, recorded on 2026-11-18. Checked on 2026-12-13.

`make -C init DIST=…` writes the binary into the directory the caller
names. With the same override, `make -C init clean` still removes
`init/dist` and leaves the caller's binary in place.

## What the build does

From `liken/`, inspect the commands without removing any files.

    make -n -C init clean DIST=/tmp/liken-example-build/init
    make -n -C releases clean

The first command prints `rm -rf dist`. The second prints
`rm -rf build dist` in `releases/`. A release builds init under
`releases/build/<version>/init`, so the release already cleans up its
own copy. The other programs that the release builds also clean
only their local `dist` directories.

## What a fix has to decide

Should the caller always clean up a custom output directory? Or
should `make -C init clean DIST=…` remove the binary it built there?
A caller can share that directory with other builds, so removing
the whole directory can delete unrelated files.
