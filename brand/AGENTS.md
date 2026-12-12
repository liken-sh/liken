# Working on brand

Read the [README](README.md) to see which parts of `brand` a change
will affect. The [writing guide](voice.md) applies to the examples
in our instructions, too. Before adding an example, check it against
the code and read it as if it appeared in the manual.

## Design

Edit the originals, `liken.svg` and `liken.css`. Run `make` here and
commit the updated copies along with the originals.

Hugo serves the copies in `static/` and `assets/` without running
`make` in this directory. The release channel embeds the originals,
and the screens read them at compile time. If you forget the copies,
the manuals will still show the old design.

If a Dockerfile needs another file from the `brand` build context,
include it in [`.dockerignore`](.dockerignore). Docker excludes
everything else, and CI uses the same rules to decide which images
to rebuild.

See [the mark](mark.md) and [the theme](theme.md) for design decisions.
The [plans](plans/completed/) explain how we generate skills and API
reference pages.
