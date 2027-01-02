# liken

`liken` is an operating system that boots a machine directly into
Kubernetes. You can use a manifest and `kubectl` to manage the machine
itself, the software it runs, and the hardware connected to it.

For example, a pod can request a particular monitor output to show
a film. The OS makes the graphics device available to Kubernetes.
`display-operator` manages the device and lets the pod claim just
the output it needs. You install only the operators you want.

The immutable OS image includes the Linux kernel, k3s, and a single
`init` process. It has no shell or package manager. Everything else
runs in containers. We use the facilities Linux and Kubernetes
already provide wherever possible.

The [OS and its operators](liken/) join machines to the cluster,
publish their hardware for pods to claim, and upgrade the fleet one
machine at a time. Each component's README links to its manual on
[liken.sh](https://liken.sh/).

## Hardware

- [`display-operator/`](display-operator/) lets a pod claim one
  monitor output, and runs the Weston compositor that draws on it.
- [`audio-operator/`](audio-operator/) lets a pod claim a sound
  output or input, and runs PipeWire.
- [`bluetooth-operator/`](bluetooth-operator/) pairs a Bluetooth
  controller through the Kubernetes API and lets one pod claim it.
- [`firmware-operator/`](firmware-operator/) loads firmware into
  devices that store none, and installs the updates that you approve.

## Home theater

- [`media-operator/`](media-operator/) plays films, music, and series
  on a `Player`: the screens, speakers, and controllers in one place.
- [`library-operator/`](library-operator/) builds a catalog of your
  media libraries, and draws a media browser on a `Player`'s screen.
- [`equipment-operator/`](equipment-operator/) controls the TV and
  the A/V receiver in a room, over the network and HDMI-CEC.
- [`theater-operator/`](theater-operator/) connects a player to its
  receiver and TV and decides when to switch inputs or wake the room.
- [`people-operator/`](people-operator/) defines the `Person` that
  the other operators use to refer to the people of a cluster.
- [`media-screen/`](media-screen/) is the Rust crate with the rules
  that the idle screen and the media browser follow on the message bus.
- [`progress-clock/`](progress-clock/) is the Rust crate that decides
  which of two positions in a film is newer.

## Music

- [`midi-operator/`](midi-operator/) connects MIDI keyboards and
  synthesizers that are plugged into a machine.

## Recording studio

- [`studio-operator/`](studio-operator/) keeps the names of what is
  plugged into each channel of an audio interface, and reads a mixer's
  input names and USB routing.
- [`recording-operator/`](recording-operator/) records a session of a
  studio to one file for each instrument, and moves the files to an
  archive.
- [`htdemucs/`](htdemucs/) builds the image of a model that splits a
  song into six parts, for a program that lets a player take one out. It
  contains data only.

## Astronomy

- [`observatory-operator/`](observatory-operator/) runs a telescope's
  equipment through INDI and PHD2 for the time of a `Reservation`.
- [`astrophotography-operator/`](astrophotography-operator/) images
  the targets that you declare, through `observatory-operator`.
- [`indi/`](indi/) builds the INDI images: `indiserver` with the core
  drivers, and one image for each vendor's SDK.
- [`celestial/sky/`](celestial/sky/) answers questions about positions
  and times in the sky, for a program that runs it as a sidecar.
- [`celestial/plate-solver/`](celestial/plate-solver/) finds the stars of
  a frame and where the telescope points, for a program that runs it as
  a sidecar.
- [`celestial/star-catalog/`](celestial/star-catalog/) builds images of
  the star catalog that the plate solver `celestial-solver` matches
  frames against. They contain data only, which is not for commercial
  use.
- [`celestial/plate-solver/`](celestial/plate-solver/) finds the stars
  of a frame and where it points, for a program that runs it as a
  sidecar.

## Messaging

- [`mqtt-operator/`](mqtt-operator/) runs an MQTT broker for each
  `Broker` you declare and signs the certificates client pods use
  to connect.
- [`mqtt-client/`](mqtt-client/) is the Rust crate that connects a
  program in a pod to one of those brokers.

## Storage and maps

- [`git-csi-driver/`](git-csi-driver/) mounts a git repository as a
  volume, read-only or writeable.
- [`per-node-csi-driver/`](per-node-csi-driver/) gives a pod a
  directory that stays on the node where the pod runs.
- [`sqlite-operator/`](sqlite-operator/) gives pods a replicated
  SQLite database, with a full copy on each node that uses it.

## What the components build on

- [`kubernetes/`](kubernetes/) is the Go module that the operators
  import to read, write, and watch Kubernetes objects.
- [`evdev/`](evdev/) is the Rust crate that reads keyboards and game
  controllers.
- [`vulkan/`](vulkan/), [`vaapi/`](vaapi/), [`ffmpeg/`](ffmpeg/),
  [`mpv/`](mpv/), and [`weston/`](weston/) are the base images of the
  screens, players, and compositor. Each one is built `FROM scratch`
  from the Debian packages of one snapshot date.
- [`trust/`](trust/) pins Mozilla's CA bundle, which the OS and each
  image that verifies TLS use.
- [`fonts/`](fonts/) pins a font for every script, which the images
  that draw text use.
- [`notices/`](notices/) copies the license notices of the Go modules
  and Rust crates in an image into that image.
- [`toolchains/`](toolchains/) pins each outside image that a build
  runs, and has the library that every pin script uses.
- [`brand/`](brand/) has the mark, the stylesheet, the Hugo theme,
  the writing rules, and the tools that build the sites.
- [`ci/`](ci/) writes the CI workflows from each `package.toml`, and
  decides what each run builds and publishes.
- [`liken.sh/`](liken.sh/) is the Terraform for the liken.sh DNS zone,
  the release channel, and the organization's repositories.
- [`plans/`](plans/) has the plans that cover more than one
  component. Each component has its own `plans/`, and the design of
  the OS is in [`liken/plans/`](liken/plans/).

## Working in the repository

Read [`AGENTS.md`](AGENTS.md) for project conventions and
[`.agents/skills/`](.agents/skills/) for individual tasks. A single
release tag covers all the components that changed.

To preview the manuals together, run `make preview` and open
<http://localhost:8080/>.
