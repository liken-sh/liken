# mpv patches

The `mpv` build applies each `.patch` file in this directory to the
release tarball, in the order of the file names, and the build fails
when a patch does not apply exactly. Each file is an upstream `mpv`
commit included in a later release and missing from the pinned one.
Run `git format-patch -1 <commit>` in mpv's repository to preserve
the author, date, subject, and commit ID. Keep the
resulting patch as generated.

`pin.toml` names each commit in `backports`, so the image's SBOM
states the release with those commits as its pedigree. A patch and its
`backports` URL are added and removed together.

| Patch | Upstream commit | First release with the commit | Why |
| --- | --- | --- | --- |

`latest.sh --bump` stops if this directory contains a patch. If the
newest release already includes the commit, the patch won't apply.
The `mpv` README describes how to bump the release in this case.
