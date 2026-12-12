# Working on ci

`ci/` is a Go program in `package main`. `README.md` explains what it
is for and describes its commands.

## How it runs

The generated workflows run `ci`. Read `.github/workflows/ci.yaml`,
`scan.yaml`, and a component's workflow to see which job runs which
command. The `plan` job runs `plan` and `bases`, and every later job
of the run uses their outputs. Every command reads the tree, and some
also query ghcr.io and the release channel. Only `publish`, which
pushes images, and `record`, which writes the GitHub release, change
anything outside the machine that runs them.

## Design

The workflows, `.github/dependabot.yml`, and `docker-bake.hcl` are
generated. Their sources are each component's `package.toml`, the
templates in `templates/`, and the generator's code. To change a
generated file, change one of those sources and run `make workflows`
at the top of the repository. Then commit the source and the
generated files together.

Keep the jobs in static workflow files. GitHub can then display the
dependency graph for each run, and you can see which components had
their jobs skipped because they did not change.

A pinned component, such as a base image, publishes under a tag of
its version and revision, and that tag is never overwritten. The
recipe hashes the files used to build the component's images. The
generator code is outside that hash. `bases` treats the tag as
current when its recipe label matches the recipe for the tree.
If a change to the generator affects a build's output or the labels
that `publish` writes on a pinned image, raise the recipe format.
A new format changes the recipe of every pinned component.

## Finding things

- The comment at `recipeFormat` in `recipe.go` says when to raise it.
  A test in `imagemeta_test.go` fails when the labels of a pinned
  image change and the format does not.
- Root plan 69 describes the design: what a tag releases, and which
  change runs which job.
- When a component's `[depends]` leaves out a dependency, the
  component does not rebuild when that dependency changes. So `deps`
  fails when `[depends]` leaves out a dependency that `go list -deps`,
  `cargo metadata`, or an image's `FROM` lines and bake contexts find.
- The `releases` skill describes how an image is published, and the
  `sbom-and-scans` skill describes how it is signed and verified.
