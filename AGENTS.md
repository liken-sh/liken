# The liken repository

Read the [README](README.md) to find the component you need, then
read that component's `README.md` and `AGENTS.md`. These instructions
apply to every component. Start at the repository root for work that
spans components.

Use `.agents/skills/` when working on the repository. The `skills/`
directories inside components serve a different audience. We generate
them from the manuals so people can use the guides with their own
agents.

`corrosion`, `plugins`, `log`, and `liken-dev-cluster` are separate
repositories. Root plan 69 in `plans/completed/` explains why.

## Use what Linux and Kubernetes already provide

We want `liken` to be as native to Linux and Kubernetes as possible.
When designing a feature, look for an existing Linux kernel mechanism
first. Then check what Kubernetes provides. Write a new implementation
only if neither can do the job.

For example, a pod requests a device through a Kubernetes Dynamic
Resource Allocation claim. Kubernetes also runs the services on each
machine, so the OS doesn't need a separate service manager. Leave
scheduling and pod lifecycle decisions to Kubernetes. If you need to
work around an upstream bug, link to the issue in a comment where
you implement the workaround.

## Design for the people who do this for a living

The maintainer's interests decide what we build. They don't set the
limit of what it can do. Design each component for people who work in
that field, such as a recording engineer or an observatory's staff.
Use their vocabulary, and meet their standards for scale and
reliability. A beginner should get good results from the defaults,
and learn how professionals work along the way. A home setup is a
good first test, but it's never the reason to leave something out.

## Hardware operators stand on their own

Design each hardware operator so that someone can use the hardware
without installing any of our applications. A person can drive a
telescope through `observatory-operator` with KStars or with
`astrophotography-operator`. The same principle applies between
applications. `media-operator` plays a film without knowing how
`library-operator` found it or why someone chose it. Each layer
offers a public interface that someone can build on to make
different choices.

## Voice

Read [Voice](brand/voice.md) before writing for the project. It
applies to comments, plans, and commit messages as well as the
manuals. Follow its links for guidance on names, messages, and
instructions for other agents.

When you're already editing a file, feel free to clarify nearby
prose. Keep the change small enough to review alongside the work
at hand. Preserve the meaning and leave public names and program
output alone unless changing them is part of the task.

@brand/voice.md

## Privacy

This repository is public, and people test against home clusters
that have their real hardware, workloads, and data. Keep those
details out of every comment, plan, document, commit message, and
chat message: hostnames, the names of workloads and services,
personal data, the people or places behind them, and the titles in a
media library. For an example title, invent one or use a work in the
public domain. Describe a home cluster only as much as the point
needs, such as "a home cluster". For detail, use a cluster that the
project ships, such as the `lab` fleet of `liken/dev-cluster/`.

## Keep state current with events

Do not poll. An operator that reads the same state again on a timer
wakes up for nothing, adds load to the API server, and can disturb a
device. One operator scanned a CEC bus every minute, and a TV on that
bus switched its own input every few minutes until the scanning
stopped.

Open the watch, subscription, or stream before reading the full state.
That way you can receive events that arrive during the initial read.
If the subscription fails, reconnect and read the full state again.
This applies to Kubernetes watches, `pw-dump -m`, MQTT subscriptions,
inotify watches, and CEC receive loops.

Use client-go's reflector for Kubernetes watches. Our hand-written
loops missed important cases during review. The `operators` skill
describes the failure modes and how to test for them.

Use timers for deadlines, retries, expiration, and certificate age.
If you need to check for changes on a timer, explain why in a comment.
A periodic resync can recover from a missed event. Name the failure
it covers. If there's no event to subscribe to, as with a file served
over HTTP without a change feed, explain that limitation.

## Conditions, Events, and log lines

Controllers and `kubectl wait` read conditions to find out what's true
now. Someone running `kubectl describe` can see recent changes in the
object's `Event`s. The API server deletes those after an hour. Record
anything people need for longer in status.

Use `kubernetes/events`. Its `Recorder.SetCondition` posts an `Event`
for each condition transition. Also post an `Event` when the component
takes an action that changes no condition, such as recreating a pod.
Skip individual readings, key presses, and retries. Log the details
of each attempt. Root plan 78 explains these choices.

## Tests run on the Go toolchain alone

CI runs component tests on every push. Keep them fast and reproducible.
Use the fake clock in a `synctest` bubble. Don't start containers or
clusters or connect to anything outside the test process.

Test operators against `kubernetes/apiservertest`. It uses in-memory
connections because a real socket would stop the bubble's clock.
Follow the `testing` skill to verify changes on real machines by hand.

## The manual changes with the code

Someone following the manual should be able to install and run the
component without reading its code. Update the manual in the same
commit as any change to what a person installs, runs, reads, or sees.
That includes manifests, containers, flags, metrics, printer columns,
conditions, `Event`s, and automatic behavior. Check the affected pages
in other components too. Use the `manuals` skill to find them.

## Plans

Write a plan before you implement a design. You can skip the plan
for a small fix when a test reproduces the bug and the design stays
the same. Read the relevant plan before changing how a component
works. Its `AGENTS.md` describes the design and the plan explains
the decisions behind it.

Keep proposals at the top of the relevant `plans/` directory. In the
commit that implements a plan, add the date to its header and move
it to `completed/`. See the `plans` skill for how to document a design
or an open problem.

## Code layout

Give each operator and CSI driver its own directory and Go module.
Put the program's files directly in that directory in `package main`.
Keep each domain in a file with its tests beside it. Skip `cmd/`,
`internal/`, and `pkg/`. In `liken/`, the programs share a module
and each has its own directory.

Use a subpackage for code another component imports, a protocol or
device driver, the Go types for a component's API, or a second
program. If other packages need a fake for their tests, put it in
`<package>test/`.

Use the `kubernetes/` module to talk to Kubernetes. We don't use
controller-runtime or kubebuilder. Write CRDs by hand unless the
component's `AGENTS.md` says to generate them. In the `deploy/` base
of each operator and CSI driver, set the namespace with a
`NamespaceTransformer` in `unsetOnly` mode.

Pin Rust dependencies to exact versions, as in `=0.25.1`. The
`ci pins` check fails if Go modules or Rust crates disagree about
the version of a dependency.

Each component's `package.toml` lists the commands CI runs. If the
component has a `make test` target, use it to run the same checks
locally.

## Branches and landing

Other sessions use the same checkout. Start in your own worktree.

```sh
git fetch
git worktree add .worktrees/<slug> -b <slug> origin/main
```

Follow the `commit-messages` skill when you commit. If the maintainer
wants to review the change first, stop before pushing.

We push directly to `main` without a pull request. Rebase onto
`origin/main`. If the rebase brought in changes to a component you
edited, run its tests again. Push `HEAD:main` and verify the push
before removing the worktree and deleting the branch. If your local
`main` is behind, you may need `git branch -D` to delete the branch.

In the separate `corrosion` repository, work on the `liken` branch.

## Pins, images, and releases

Use the latest release of each dependency. An older release line
may lack a fix that matters to us. When our base images used Debian
stable, Weston fell two major versions behind and drew the wrong
colors. If you need to keep an older version, record the reason for
the hold in the `make versions` report. A comment alone won't appear
in the report.

Record the digest of every file the build downloads. That way a
reviewer can check which files a build of this commit will use.
Run `cd ci && go run . pins -root ..` to check pins, downloads, and
Dockerfiles. Follow the `pins` and `images` skills and use
`bump-components` to update dependencies.

Build images from the repository root with the target of the same
name in `docker-bake.hcl`. For example, to build the media player,
run `docker buildx bake media-operator-player --load`.

We publish base images under fixed tags. CI compares the published
build of each image with a hash of its inputs. Even a comment in
another directory such as `toolchains/` can change the hash. Run
`cd ci && go run . bases -root ..` to see which images need a new
revision. CI will fail until you raise those revisions.

A CalVer tag releases every component whose outputs have changed
since its last release. A push to `main` publishes development
builds of the affected components.

When you change a `package.toml` or a Dockerfile's `FROM` line, run
`make workflows`. The code in `ci/` generates the workflows and
`docker-bake.hcl` from those files. CI checks that the generated
files are up to date. See the `releases` and `sbom-and-scans` skills
for details.
