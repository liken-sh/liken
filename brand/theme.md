# The Hugo theme

Use this directory as your site's Hugo theme to share the page
layout, navigation, and artwork with the other `liken` manuals.
In `hugo.yaml`, set the theme and enable Markdown output.

```yaml
themesDir: ../..
theme: brand

params:
  # The repository this site documents. The nav's "repository"
  # entry links here, and the sidebar's heading names the project,
  # the last path segment of the URL.
  repository: https://github.com/liken-sh/liken

outputFormats:
  markdown:
    mediaType: text/markdown
    baseName: index
    isPlainText: true

outputs:
  home: [html, markdown]
  section: [html, markdown]
  page: [html, markdown]
```

When the site is in a component's `docs/` directory, `themesDir: ../..`
points to the top of the repository. So Hugo reads the theme from the
same commit as the site.

## Pages as HTML and as Markdown

Hugo puts the HTML page and its Markdown source in the same
directory. For example, the footer of `/docs/guides/install/` links
to `/docs/guides/install/index.md`. An agent or script can read the
Markdown directly. Without the `outputFormats` and `outputs` settings
above, Hugo generates only HTML.

## The files every site serves

The theme's `static/` tree merges into the site's output, so every
site serves the same URLs: `/favicon.ico` and `/icon.svg` for
browsers, and `/brand/liken.svg` and `/brand/liken.png` for anyone
who needs the mark at a stable address. [`mark.md`](mark.md) says
how `make` writes these files from `liken.svg`. The
[web fonts](#the-web-fonts) and their license are in `/brand/fonts/`.

## The stylesheet

The manuals and releases.liken.sh share `liken.css`. It defines the
colors, typography, and styles for prose and reference tables. The
reader's system settings determine whether the page uses the light
or dark theme. The comment at the top explains the color choices.

A machine needs to reach the release channel to upgrade even when
the cluster is down. We host the release pages in object storage
outside the cluster. Loading a stylesheet from liken.sh would make
those pages depend on the website again, so every page includes
the CSS inline. The stylesheet has no separate URL. The web fonts are
the only files that it loads, and each site has its own copy of them.

The Hugo theme inlines the copy in `assets/`. The pages of the release
channel read the original through the `brand` Go package, because a
Go program can embed only files from its own module. Edit only
`liken.css`, and run `make` to write the copy in `assets/`. Put a
layout rule for one site in that site. For example, the manual's
sidebar is styled in `layouts/baseof.html`, and the digest column of
the release channel in `liken/releases/page.html.tmpl`.

## The web fonts

All the text of the sites is in Noto Sans, the font of the screens.
Code is the exception: it uses the browser's monospace font. The
stylesheet has a `@font-face` rule for each style of each file, and the
rule lists the characters that the file has. The browser reads those
lists and downloads only the files that a page needs:

| File | Has | Downloaded for |
| --- | --- | --- |
| `noto-sans-latin` | the characters of an English page | every page |
| `noto-sans-latin-italic` | the same, in italic | a page with italic text |
| `noto-sans-symbols` | arrows and a few signs of music, from Noto Sans Symbols | a page with one of them, such as the arrow after an outside link |
| `noto-sans-extended`, `noto-sans-extended-italic` | the rest of the Latin script, Greek, and Cyrillic | a page with one of those characters |

Each file has the weights from 400 to 700. Noto Sans Symbols has no
italic, so a symbol in italic text is upright.

The rules name each font by its path from the root, such as
`/brand/fonts/noto-sans-latin.<digest>.woff2`. On liken.sh, every
manual therefore uses the one copy at the root, and a reader downloads
it once. When you preview one manual by itself with `make -C docs
serve`, a manual that is served under a prefix has no copy at the root,
and its text is in your system's font. `make preview` at the top of the
repository shows the fonts. The release channel has its own copy, which
`liken/releases/publish.sh` uploads.

Until a font arrives, the page uses the reader's system font. The page
does not preload the font, because on a slow connection the preload
delayed the first text by more than it hurried the font.

To make the files again, for example from a newer release of Noto, edit
the release and the digests in `fonts/web/make.py` and run
`make web-fonts`. It needs `uv` and the network. Commit the fonts, the
copies in `static/`, and both copies of the stylesheet.

A browser draws a character that no file has in a font of the reader's
system. So the tests of every manual, the theme, the release channel,
and the coverage report fail on such a character. The message names the
page and the character. Code is not checked, because it is not in Noto
Sans. There are two ways to fix the page:

- Write the text without the character. Do this for most characters,
  such as `≥` or an emoji.
- Add the character. When Noto Sans Symbols has it, add it to `SYMBOLS`
  in `fonts/web/make.py`. Otherwise add an entry to `main()` there for
  another font of the same Noto release, with only the characters that a
  page uses. Then run `make web-fonts`.

The license of Noto allows a changed font to keep its name, because
Noto reserves no font name. It requires the license with each copy, so
`static/brand/fonts/LICENSE.txt` is beside the fonts.

## The nav and the sidebar

Edit `data/nav.yaml` to change the order or destination of links
in the top navigation bar across all sites. Absolute URLs work
the same way on every site. The repository link uses each site's
`params.repository`. Omit that setting to hide the link.

On wide screens, sites with a `/docs` section show the manual's
page tree in a sidebar on every page, including the home page.
On narrow screens, readers can use the breadcrumbs to find their
place. The manual has no separate entry in the navigation bar.
Sites without a `/docs` section have no sidebar.

The sidebar heading uses the last segment of `params.repository`.
For example, the heading on liken.sh reads “liken manual” and the
one on the Bluetooth site reads “bluetooth-operator manual”.
Without that setting, the heading reads “Manual”.

## The coverage link

A site that publishes the test coverage report of its component
serves it at `/coverage.html` and sets this parameter:

```yaml
params:
  coverage: true
```

Every page's footer then links to the report. A site that does not
set the parameter has no link. `coverage/main.go` describes the
report.

## Changing one part of a page

A site can replace any layout of the theme with its own file of the
same name, because Hugo prefers a site's `layouts/` over the theme's.
A site can also add layouts that the theme does not have, as liken.sh
does for its `llms.txt` outputs.

Do not copy `baseof.html` to change one part of the page. It is
split into partials under `layouts/_partials/`, each with a default,
and a site overrides only the partial it changes. For example,
`head.html` is empty in the theme, and a site overrides it to add
style rules or `link` elements at the end of the `head`. The comment
at the top of each partial says what it draws and when a site
overrides it. The devlog, which is in its own repository, overrides
several partials and does not copy `baseof.html`.

Each heading of a route reference page has its HTTP method in a
`data-method` attribute. The theme draws the method as a badge, in
`--warm` for a method that changes state. `apiref/main.go`
describes the heading.
