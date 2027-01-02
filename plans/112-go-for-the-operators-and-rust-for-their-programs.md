# 112, Go for the operators and Rust for their programs

Proposed on 2027-01-02. Partly built: the plans in the table below say which programs have moved. [Root
plan 111](completed/111-the-studio-in-rust.md) gave each language one job in the studio. This plan
does the same for the rest of `liken`.

## The problem

The Go binary of an operator also runs as the program of its pods: it reads a remote, wraps a
daemon, captures a screen, or scans a library. None of these programs calls the Kubernetes API, and
each one loads the client for it. On a workstation on 2027-01-02, such a wrapper had 5.5 MB of
memory of its own, and the PipeWire beside it had 2.1 MB. The screens, the servers of `celestial`,
and the studio's programs are in Rust already. So what both sides need, such as the connection to a
`Broker`, exists twice.

## One job for each language

- **Go is for what works with Kubernetes:** the operators, their API servers, the CSI drivers, and
  the `kubectl` plugins.
- **Rust is for the programs that the operators run in pods:** whatever touches sound, video, a
  screen, an input device, MIDI, or files, and doesn't call the Kubernetes API.

`control` and `follow-clock` call that API from Rust. Root plan 111 explains that exception.

## What moves

| Component | Programs | Plan |
| --- | --- | --- |
| `media-operator` | `player`, `remote`, `command` | [55](../media-operator/plans/55-the-programs-of-a-player-in-rust.md) |
| `library-operator` | The scan and each fact, the reporter, the recorder of progress, `jellyfin`, the workers | [126](../library-operator/plans/completed/126-the-library-programs-in-rust.md) |
| `audio-operator` | The wrappers of PipeWire and WirePlumber, the realtime hook, the capture server | [21](../audio-operator/plans/completed/21-the-sound-programs-in-rust.md) |
| `display-operator` | The wrapper of weston, the capture server | [33](../display-operator/plans/completed/33-the-screen-programs-in-rust.md) |
| `astrophotography-operator` | `solver`, and `worker` as `outbox` | [15](../astrophotography-operator/plans/completed/15-the-solver-and-the-outbox-in-rust.md) |

Each program does what the Go program did. The Go program is the reference, also where another way
would be better, and its code goes away in the commit that brings the Rust one. No layer for
compatibility stays behind. An operator and its programs have one version, so what only those two
say to each other can change on both sides at once.

## The shared crates

Each one has one subject and its own directory, and no component that uses it owns it. A crate
inside an operator's directory would release that operator with each change to the crate.

| Crate | What it does | Who uses it |
| --- | --- | --- |
| `mqtt-client/` | Connects a pod to a `Broker`: the address, the pod's certificate, the session, and three ways to send. It knows no topic | `media-screen`, the programs of `media-operator` and `library-operator` |
| `evdev/` | Opens an input device and reads its events | `remote`, and `control` of `recording-operator` |
| `progress-clock/` | The version of a position, and the order of two versions | `command`, the media browser, the recorder of progress |
| `kubernetes/podtls/` | Serves TLS with the files that the kubelet writes into a pod | Both capture servers |
| `kubernetes/metricsport/` | Serves the metrics and the probes of a small server | Both capture servers |

`mqtt-client` is designed in `media-operator` plan 55, and `podtls` in `display-operator` plan 33.
`podtls` stays beside the Go package of the same name, because both follow the same rules.
`progressclock` stays in Go too, for the operators that read a version.

**The security of a connection doesn't change.** A program in Rust accepts and refuses the same
peers, versions of TLS, and key exchanges as the program in Go.

## What every program does

- **It ends on a panic,** so that the kubelet restarts it. A panic in one task of a program that
  lives on would leave a pod that runs and does nothing. There are two exceptions. The realtime
  hook exits with 0, and `audio-operator` plan 21 says why. In the two capture servers, a panic in
  one request ends that request, because other clients record on the same machine.
- **It installs its handler for `SIGTERM` first.** Linux drops a signal that process 1 has no
  handler for.
- **Its logic is pure:** an input and a time go in, and effects come out. Sockets, clocks, and files
  are at the edge, so a test needs neither a wait nor a device.

## How a port is proved

- **The same answers.** Before a Go program goes away, it writes its answers to made-up inputs into
  `testdata/`. The tests of the Rust program read these files, and they stay.
- **One file for both sides.** Where Go and Rust still talk to each other, both test suites read the
  same files of examples: requests, messages, and refusals. A test on each side lists the directory,
  so a file that one side ignores fails.
- **Side by side.** Where a fault would damage something that a person can't get back, both programs
  run on copies of the same input, and their output is compared. `library-operator` plan 126 has the
  largest of these.
- **What it uses.** Memory, CPU, and the size of each image are measured before and after on one
  machine.

Real hardware has to prove what depends on a device, a GPU, or a certificate of a real kubelet. Each
plan lists its own.

## What stays in Go, and why

| What | Why |
| --- | --- |
| The operators, and programs that read and write objects, such as `declare` and the `node` of `midi-operator` | client-go's reflector, leader election, and the rules of our watches are in Go. Work on a device that decides an object's status stays with the status |
| `media-api`, `audio-api`, `display-api` | They sign certificates, check tokens, and watch objects, and each has few copies |
| `media-capabilities` | It serves the kubelet's gRPC API for devices, as six other Go programs do. It can move when a first device driver does |
| `promote` of `astrophotography-operator` | It shares the rule for a frame's name with the operator, and runs only at times |
| `init` and the other programs of the OS | They share the format of the machine's documents with the OS's operators. `liken-logs` shares little and could move, but it would bring Rust into the build of the OS, which is a decision of its own |
| The agent of `sqlite-operator` | It calls the Kubernetes API, and most of its code keeps people's data safe |
| The CSI drivers and the `kubectl` plugins | They work with Kubernetes |
| Small programs in `bluetooth-operator`, `midi-operator`, `firmware-operator`, and `indi-shim` | The rule fits them, but they gain little. A plan of that component moves one when there's a reason |

## What we set aside

- **Smaller Go programs without client-go.** A wrapper would need about 1 MB in place of 5.5, so
  most of the memory would come back. But the code for the bus, the screens, and the clock would
  still exist twice.
- **The operators in Rust, for now.** They would need the reflector, the election, the types, and the
  fakes again. The memory of an operator could be a reason for it later, in a plan of its own.
