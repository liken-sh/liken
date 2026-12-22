# brand

The manuals, release channel, and screens use the same `liken` mark
and colors. This directory contains the artwork, the Hugo theme,
and the code that draws the mark on screen. It also contains the
writing guides and the tools that turn API definitions and guides
into documentation and skills.

Each component maintains its own manual. A manual builds against the
version of `brand` in the same commit, so you can try a theme change
across all the manuals with `make preview` from the repository root.
There's no separate image or release for `brand`.

## Writing for the project

Start with [Voice](voice.md). The root `AGENTS.md` imports it so that
the same advice applies to the documentation and the source code.

- [Messages](messages.md) explains how to write errors, logs,
  conditions, `Event`s, and test failures.
- [Names](names.md) covers identifiers in code and public APIs.
- [Instructions](instructions.md) covers `AGENTS.md`, skills, and
  briefs for agents. Use the [editing brief](editing-prompt.md)
  when assigning a writing task.

## The parts

### Artwork and layout

[The mark](mark.md) explains the design of `liken.svg` and how to
generate the favicon and PNG. [Motion](motion.md) describes when
to animate the mark and how the focus outline moves.

Each site's `hugo.yaml` sets `theme: brand` and `themesDir: ../..`.
[The Hugo theme](theme.md) explains how sites use the templates in
`layouts/`, navigation in `data/nav.yaml`, and files in `static/`.
Each page includes `liken.css` inline. Programs that build pages
without Hugo, such as the release channel in `liken/releases`, can
import the Go package `brand` to embed the same stylesheet and mark.

Screens such as the media browser depend on the Rust crate
`liken-iced` in `iced/`. Their image builds use this directory as
the `brand` build context. The crate reads the palette from the
stylesheet, draws and animates the mark, and embeds the upright and
italic Source Sans 3 fonts from `fonts/`. Its `screen` module has the
canvas, margins, type sizes, and opacities that the full-screen
programs share. The variable fonts are
available for web pages, although the sites use system fonts.

### Manual tools

Each manual's Go module depends on the tools it runs and points to
this directory with a `replace` directive. The comments in each tool's
`main.go` describe its inputs and options.

- `crdref/` generates a reference page from a CRD schema.
- `apiref/` generates the [HTTP API reference](plans/completed/02-openapi-as-a-page.md)
  from an OpenAPI document.
- `skills/` turns [manual guides into Agent Skills](plans/completed/01-guides-as-skills.md).
- `coverage/` combines Go and Rust test coverage into an HTML report.
- `preview/` serves the manuals together on a workstation.

The manuals' tests import `linkcheck/` to verify internal links,
including links to specific headings.

MIT. See [LICENSE](LICENSE). The fonts are under the SIL Open Font
License, in [`fonts/LICENSE.md`](fonts/LICENSE.md).
