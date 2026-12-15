---
name: install
description: "Install a liken cluster from a downloaded release: describe the cluster, mint its identity, build the install stick, boot each machine from it, and reach the cluster with kubectl. Use when creating a cluster on x86-64 machines."
---

This skill is the guide at https://liken.sh/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install a cluster

This guide gives the steps from a downloaded release to `kubectl get
nodes`. You do not need the repository, and you do not need to build
the system. The release contains all the files, including the `liken`
toolkit that does these steps.

You need:

* One or more x86-64 machines with disks you can erase. UEFI firmware and
  BIOS firmware both work. A machine needs 1 GB of memory, and more
  for its workloads. The default disk layout asks for about 20 GB.
  Installation erases every disk named in the machine's `spec.storage`.
* A USB stick. The installation image overwrites it.
* A Linux workstation with `kubectl`.
* A keyboard and a screen on each machine, for the installation. A
  person selects the boot entry and answers the message at the end. If
  a machine has no screen, use a serial console. Build the stick with
  `-console`, as step 4 shows.

After the installation, the machine needs nothing attached. It boots,
joins the cluster, and gets its configuration from the cluster.

## 1. Download a release

Releases are at [releases.liken.sh](https://releases.liken.sh/).
Each release is a directory with the name of its version, for example
`2026.07.20-001/`. Select a version, then download the toolkit and the
release document:

    curl -fLO https://releases.liken.sh/<version>/liken
    curl -fLO https://releases.liken.sh/<version>/release.yaml

Verify the files that you downloaded. `release.yaml` has a `sha256:`
line for each file in the release, and the release's page on GitHub
gives the digest of `release.yaml` itself:

    sha256sum release.yaml liken

Compare the first digest with the release page. Compare the second
digest with the `liken` entry in `release.yaml`. Then make the toolkit
executable, and download and verify the rest of the release:

    chmod +x liken
    ./liken fetch -digest sha256:<hex> https://releases.liken.sh <version> channel

The `-digest` value is the digest of `release.yaml` from the release
page. [`liken fetch`](https://liken.sh/docs/reference/cli/#liken-fetch) writes the
whole release into `channel/<version>/`, and it checks each byte
against the document. [The release
channel](https://liken.sh/docs/reference/release-channel/) describes the layout and
the trust chain.

The digest proves that the files match the release page. To prove
also that `liken`'s CI signed them, run the check that [Verify a
release or an image](https://liken.sh/docs/guides/verify/) describes. It downloads the
release again:

    ./liken verify release -digest sha256:<hex> <version>

## 2. Describe your cluster

    ./liken new mycluster

[`liken new`](https://liken.sh/docs/reference/cli/#liken-new) asks for the names of
your machines, which machines are leaders, their addresses, and their
disks. Then it writes `mycluster/`:
a `cluster.yaml` file and one manifest for each machine. Each field has
a comment that explains what the field means. Keep `mycluster/` in
version control. That directory is the declaration of your cluster.

If you do not know a machine's disks, its network interface names, or
the extra drivers that it needs, write a guess now. The
hardware report in step 5 boots the machine, examines its hardware, and
writes a corrected manifest.

## 3. Mint the cluster's identity

    ./liken mint mycluster/identity

[`liken mint`](https://liken.sh/docs/reference/cli/#liken-mint) creates the identity:
the set of certificate authorities and the join token that make your
machines into one cluster. The files include private keys. The
scaffold's `.gitignore` keeps them out of version control.

If you already run a k3s cluster, do not run `liken mint`. Use
[`liken adopt`](https://liken.sh/docs/reference/cli/#liken-adopt) instead, to join
machines to that cluster. [Adopt an existing k3s
cluster](https://liken.sh/docs/guides/adopt/) gives the steps.

## 4. Build the install stick

For a replacement or reinstall in a fleet that transferred its
Flux sync objects, follow the [media requirements](https://liken.sh/docs/guides/add-nodes/#3-rebuild-the-install-stick)
before building the stick. An old seed can overwrite the fleet's
sync settings on the first boot.

    ./liken layer mycluster mycluster/identity mycluster/deployment.cpio
    ./liken stick channel/<version> mycluster/deployment.cpio mycluster/install.img

[`liken layer`](https://liken.sh/docs/reference/cli/#liken-layer) packs the layer: the
small archive that contains your manifests and your identity.
[`liken stick`](https://liken.sh/docs/reference/cli/#liken-stick) joins the release
with your layer into one bootable disk image.

For a machine with no screen, name its serial port when you build the
stick:

    ./liken stick -console ttyS0 channel/<version> mycluster/deployment.cpio mycluster/install.img

The boot menu and all the messages then go to that port. So you can
install the machine through a serial cable or a remote console. The
machines keep the setting, so their consoles stay available after the
installation.

Check the device name of your USB stick before the next command. The
command overwrites the device.

    sudo dd if=mycluster/install.img of=/dev/YOUR-STICK bs=4M oflag=direct status=progress

[Write an install stick](https://liken.sh/docs/guides/write-an-install-stick/) checks
the copy before a machine boots from it.

## 5. Boot each machine from the stick

Connect the stick and boot the machine. For the first boot, you may
have to open the firmware's boot-device menu. The stick's menu
appears. It lists each machine once, followed by the hardware report.

    wipe and install as big
    wipe and install as little
    liken hardware report

The stick sets the hardware report as the default and asks the boot
menu to wait for a selection. Check the highlighted entry before
pressing Enter.

### First, run the hardware report

Select `liken hardware report`. This boot makes no changes to the
machine's disks. It loads the drivers for the disks and the network
ports, records the devices that appear, and writes a proposed manifest
to the stick as `hardware-report.yaml`. It prints the full proposal,
then it waits for you:

    liken: wrote this report to the stick as hardware-report.yaml. Press Enter to reboot.

The report loads only storage and network drivers, which a machine
needs to install itself and join a cluster. Other drivers can take
over hardware that the report uses. A display driver, for example,
takes control of the screen that the report prints to. After the
machine joins the cluster, its `Machine` resource lists the rest of
its hardware in `status.hardware.unclaimed`, and
[Load the drivers for a machine's hardware](https://liken.sh/docs/guides/hardware-modules/)
shows how to add their drivers.

Press Enter to reboot the machine. You can run the report again
after you install a disk or connect a cable.

Take the stick to your workstation and read `hardware-report.yaml`. The
file is a valid Machine manifest. Each line has a comment with the data
that the report found. The comments give the drivers that each device
needs in load order, each disk's size, model, and path, and each
interface's name, MAC address, and link state. Copy the `spec.modules`,
`spec.network`, and `spec.storage` sections into this machine's
manifest in `mycluster/`. Edit the parts marked `CHANGE-ME`. Then build
the stick again with step 4, so that it contains the corrected
manifest.

The report sizes the storage roles from the disks it measured, so you
can install with the sizes unchanged. Two roles are worth checking.
`clusterState` holds the k3s database, the TLS files, and the
containerd image store, so the workloads on the node decide how large
it must be. Increase it if this machine runs many images or large
images. Choose the size before you install: `podStorage` comes after
`clusterState` on the disk, so `clusterState` cannot grow after the
installation.
The Cluster's
[`spec.runtime.kubelet.imageGC`](https://liken.sh/docs/reference/cluster/#specruntimekubeletimagegc)
section controls how much of this filesystem the image store may use.
Set `podStorage` to the size that your workloads' volumes need. If the
report had to reduce either size, it says so in the file.

The disk that holds `clusterState` gets a smaller largest request
size than the kernel's, so that etcd's writes do not wait behind
large writes from pods on the same disk.
[Disk settings](https://liken.sh/docs/reference/disks/) explains the default and how
to change it or turn it off with `spec.disks`.

The proposal declares only the network ports that had a cable when the
report ran. It lists the ports with no cable below them, as comments,
with their names and MAC addresses. Remove the comment marks from a
port after you connect its cable. A declared port with no cable delays
each boot, because the machine waits up to thirty seconds for its DHCP
lease.

The report can warn that a disk needs a driver that this image does
not include in its boot modules. You cannot name such a driver in
`spec.modules`, because the machine reads that list only after it
finds its disks. That machine needs an image built with the driver in
its boot modules. The warning names the driver, and the proposal does
not put that disk in the layout.

Run the report on each new machine. It finds the disks, the interface
names, and the drivers that a datasheet does not give.

### Then install the machine

Check the machine name and every disk in its `spec.storage` before
you select `wipe and install as <name>`. Selecting the entry confirms
the wipe. The installer erases each whole disk in that layout, even
if you assigned only part of the disk to a storage role. Back up
anything you need first.

Use the current OS release as well as the current toolkit. Older
installers may start wiping disks before they finish their checks.
Before the first wipe, the current installer locates all the disks,
checks that the layouts fit and verifies the installation payload.
It waits up to 30 seconds for each missing disk to attach.

For a `by-id` or `by-path` name, the installer must find exactly one
match. An error reading another disk's identity can hide a second
match, so the installer stops immediately on that error. It checks
the names again before wiping. If a check fails, use the console
error and the hardware report to verify which disks are attached.

Once the checks pass, the installer clears the partition tables,
creates and formats new partitions, copies the operating system,
registers the boot entries and waits for you.

    liken: installed to slot A. Remove the stick, then press Enter to power off. The next power-on boots from the disk.

Remove the stick, then press Enter to power off. Power on the
machine again to boot from its own disk. If you leave the stick
connected, you may see the install menu again.

On the first boot from disk, the machine saves its initial manifest
after local network setup succeeds. A standalone machine with no
`Cluster` manifest can save it offline. On this first boot there is
no previous configuration to return to, so a network timeout does
not trigger a reboot. Check the console if the machine cannot join.
After a [network change](https://liken.sh/docs/guides/troubleshoot/#a-machine-reverts-a-network-change),
the machine must reach the cluster to keep the new configuration.

If the installation fails, it prints the error, lists the machine's
disks, and waits for you:

    liken: press Enter to power off

If a wipe or a partition table reread fails, the installer stops.
Check the console for the disks it already changed. It cannot undo
those writes. After a failure or power loss, inspect the disks with
rescue media if you need to recover data. Retrying the installation
starts over and wipes every disk in the layout again.

Use the same stick for each machine. Start with the first leader. Each
machine contacts its peers at the addresses that you declared. The
leaders form the control plane, and the followers join it.

### To reinstall a machine that `liken` installed

Use the same `wipe and install as <name>` entry for a new disk or an
existing installation. You lose this node's copy of the k3s database,
its certificates, its unpacked images and its local workload volumes.
The machine returns as a new member with the same name. Data may
remain in unused sectors, so use a separate secure erase procedure
before giving a disk away.

If you replace just the system disk, the installer also wipes any
data disks in `spec.storage`. To preserve data on those disks, stop
and recover it with rescue media before installing. The stick has
no option to repair an installation in place.

If you reinstall with a different storage layout, the `Machine`
resource in the cluster still describes the old one. A storage role
can only grow, so when the reinstall made a partition larger than the
old spec declares, the machine reports `SpecConverged: False` with the
reason `StagingRejected` and gives the size that the partition has
now. To fix it, first let the machine boot and
publish its status. Then edit the `Machine` resource to the new
layout. The API server compares your edit with the sizes that the
machine last booted with, so it accepts the edit only after the
machine has reported them. Change the machine's manifest in
`mycluster/` to the same layout too, because the next stick and the
next reinstall start from that copy.

## 6. Talk to your cluster

    ./liken kubeconfig mycluster

[`liken kubeconfig`](https://liken.sh/docs/reference/cli/#liken-kubeconfig) writes
`mycluster/identity/kubeconfig`, an administrator credential. It points
at the `endpoint:` in your `cluster.yaml`. If your workstation reaches
the cluster at a different address, pass `-server`:

    ./liken kubeconfig -server https://203.0.113.5:6443 mycluster

Then:

    kubectl --kubeconfig mycluster/identity/kubeconfig get nodes

Each machine shows as Ready. The cluster is now an ordinary Kubernetes
cluster, with two more `liken` resources:

    kubectl get clusters      what the fleet is, as one document
    kubectl get machines      each machine, as the OS sees it

Edit those resources to make configuration changes. The
[Machine](https://liken.sh/docs/reference/machine/) and
[Cluster](https://liken.sh/docs/reference/cluster/) pages describe each field. When a
new release is available, [Upgrade the fleet](https://liken.sh/docs/guides/upgrade/)
moves each machine to it with one edit. If a step did not go as this
guide says, [Troubleshoot](https://liken.sh/docs/guides/troubleshoot/) starts from
the symptom.
