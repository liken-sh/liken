# The liken repository

Read the [README](README.md) to find the component you need, then
read that component's `README.md` and `AGENTS.md`. These instructions
apply to every component. Start at the repository root for work that
spans components.

Use `.agents/skills/` when working on the repository. The `skills/`
directories inside components serve a different audience. We generate
them from the manuals so people can use the guides with their own
agents.

`plugins`, `log`, and `liken-dev-cluster` are separate repositories.
Root plan 69 in `plans/completed/` explains why.

## Principles

These settle a choice when nobody is there to ask. The sections below have the details.

- **Linux and Kubernetes first.** Use what they provide as far as it goes, and add our own code
  only on top of that.
- **Events, not polling.**
- **Organize by domain,** not by the kind or type of a file.
- **Explicit, not implicit.** Put a choice into the API, not into the code.
- **Open source, not proprietary,** for what we build on, what we ship, and the formats that we
  write.
- **Calm displays.** Give the ink to the data, and leave out what says nothing.
- **Tests first.** Reproduce a bug with a test before you fix it, keep coverage high, and accept
  no flaky test.
- **The domain's own words.** Coining a term is the last resort, and the maintainer decides it.

When two of them conflict, or a design leaves out something that the maintainer asked for, say so
in the report on the work. A note in a plan isn't enough.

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

## Put choices in the API

When a behavior applies to some inputs, devices, or modes and not to others, a field of the
custom resource says which. The CRD's schema describes the field, so `kubectl explain` answers
why something does or doesn't happen. Code that quietly skips one kind of input is a choice that
nobody can see or change.

Treat everything that the API doesn't tell apart in the same way. Before you write a branch for
one kind of source, look for the field that should make the choice, and add it if it's missing. A
default is fine when the schema states it. A limit that comes from the hardware, a protocol, or a
model isn't a choice. Say it in the manual, and in a condition when somebody runs into it.

## Hardware operators stand on their own

Design each hardware operator so that someone can use the hardware
without installing any of our applications. A person can drive a
telescope through `observatory-operator` with KStars or with
`astrophotography-operator`. The same principle applies between
applications. `media-operator` plays a film without knowing how
`library-operator` found it or why someone chose it. Each layer
offers a public interface that someone can build on to make
different choices.

## Writing

Our readers are Kubernetes experts who are new to the hardware, and people
who know the hardware well and are new to Kubernetes. Write for both.

Read [Messages](brand/messages.md) before you write an error, a log line, a
condition, an `Event`, or a field's description, and
[Names](brand/names.md) before you name anything public.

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

## Screens are calm

People read our screens from across a room while they do something else. Show the data as large
as it needs to be, and take away borders, labels, colors, and motion that carry none. Nothing
moves or changes its place unless the data did. When a program isn't sure, it shows less, not a
guess. Look at each visible change on a real screen before you call it done.

## Tests run on the Go toolchain alone

CI runs component tests on every push. Keep them fast and reproducible.
Use the fake clock in a `synctest` bubble. Don't start containers or
clusters or connect to anything outside the test process.

Write the failing test before the fix, and see it fail for the reason that you expect. It stays
in the tree as the regression test. A test that fails now and then is a bug, in the test or in the
code. Find the cause and fix it. Never run it again until it passes, and never skip it.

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

Group files by what they are about, not by what they are made of. The manifests, the types, and
the code of one domain belong together, and a directory for everything of one kind doesn't.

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
