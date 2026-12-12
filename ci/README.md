# ci

`ci` is the program that runs the parts of CI that need to see every
component and the dependencies between them. You declare a
component's checks, dependencies, and outputs in its `package.toml`.
From those files, `ci` writes the workflows that test, build, publish,
and sign each component. On each workflow run, `ci` decides which
components to build and publish.

`ci` writes `.github/workflows/`, `.github/dependabot.yml`, and
`docker-bake.hcl`. During a workflow run, it checks pins, dependencies,
and deploy bases. It publishes component images and deploy artifacts,
scans the published images, and writes the GitHub release for a tag.
The workflow runs the component's `make` target for each check and
uses `docker buildx bake` to build its images. The `ci` component
itself has no build or publication step.

`ci` reads every `package.toml`, the `FROM` lines of every Dockerfile,
the `go.mod` and `Cargo.lock` files, and the images in
`toolchains/images.toml`. It queries ghcr.io and the release channel
to find what each component last published. In GitHub Actions, the
generated workflows run `ci`. On a workstation, `make workflows` at
the top of the repository runs it.

## The commands

Each task that the paragraphs above name is one command of `ci`,
such as `generate`, `plan`, `pins`, or `publish`. The doc comment at the top of `main.go`
lists each command with its flags. `generate -check` fails when the
generated files on disk differ from what `generate` would write, and
CI runs it on each push.

## `package.toml`

The comments on `Component` in `component.go` and on `Job` in `job.go`
describe each table and field of a `package.toml`.

MIT. See [LICENSE](LICENSE).
