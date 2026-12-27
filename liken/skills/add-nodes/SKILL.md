---
name: add-nodes
description: "Add one declared machine to a running liken cluster: write its manifest, rebuild the install stick, boot the machine from it, and watch it join. Use when a cluster needs another node."
---

This skill is the guide at https://liken.sh/docs/guides/add-nodes/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Add machines to a cluster

You add one machine at a time. Describe the new machine, build the
install stick again, and boot the machine from it. A new follower does
not change the running machines. A new leader reboots every machine,
one at a time, as step 2 explains.

## 1. Describe the new machine

Add a manifest file to your deployment directory, with the manifests
that `liken new` wrote. Copy an existing machine's file and change the
name, the addresses, and the storage for the new hardware. The comments
in the file describe each field.

Reserve a fixed address on the DHCP server if other machines need to
know this machine's address before it starts. A change to the node
address restarts k3s. A renewal that keeps the address leaves k3s
running. [If a lease expires](https://liken.sh/docs/guides/troubleshoot/#a-dhcp-lease-expires),
the machine can get a new address even while the API is unreachable.

### A machine on a wireless network

If the machine joins over wifi, give its interface a
[`wireless`](https://liken.sh/docs/reference/machine/#specnetworkinterfaceswireless)
entry. The SSID, which is the network's name, is the only field that it
needs:

```yaml
interfaces:
  - name: wlan0
    wireless:
      ssid: mynetwork
    address: 10.0.0.30/24
    gateway: 10.0.0.1
```

Do not put the passphrase in the manifest, because copies of the
manifest are on sticks and in git. Write it as one line to a file in
your identity directory, with the same name as the network:

    mkdir -p mycluster/identity/psk
    echo 'the-passphrase' > mycluster/identity/psk/mynetwork

`liken layer` packs this file onto the stick beside the join token,
and the machine reads it at boot. If a manifest has a network with no
passphrase file, `liken layer` fails and prints the path of the file
to create. A network with `security: open` needs no file.

The other fields are optional. Set one when the network or the machine
needs it:

```yaml
network:
  country: US
  interfaces:
    - name: wlan0
      wireless:
        ssid: mynetwork
        security: wpa3-sae
        hidden: true
        bands: [2.4GHz, 5GHz]
        powerSave: true
```

* `security` is `wpa-psk` by default, which joins with WPA2 or WPA3,
  whichever the access point offers. Use `wpa3-sae` to refuse WPA2. An
  access point that offers only WPA2 is then ignored. Use `open` for a
  network with no passphrase.
* `hidden: true` is for a network that does not broadcast its name. The
  radio cannot find such a network without it.
* `bands` limits the radio to the bands that you list: `2.4GHz`, `5GHz`,
  and `6GHz`. By default the radio uses every band, and picks the access
  point with the best signal and rate. List the bands that work when the
  radio keeps losing its link on another one. A lower band reaches
  farther and goes through walls better, and a higher band is faster.
* `powerSave: true` lets the radio sleep between packets. Use it on a
  machine that runs from a battery. By default the machine turns power
  save off, because a sleeping radio delays the packets sent to it.
* `country` is the machine's country, as an ISO 3166 code of two capital
  letters. Each country allows different channels and transmit power, and
  Linux uses its most restrictive rules until something names one. Set it
  when the radio cannot find an access point that other devices use, or
  uses `6GHz`. It is a field of `network`, because Linux keeps one
  country for the whole machine. Some radios, many Intel ones among them,
  choose their own country and ignore it.

An edit to any of these fields takes effect at the next boot, like the
rest of `spec.network`. If the machine then cannot reach its cluster, it
[returns to its previous configuration](https://liken.sh/docs/guides/troubleshoot/#a-machine-reverts-a-network-change).
It does that only for a new edit. When the edit has worked once and the
access points on your listed bands go away later, the machine stays
offline until one of them returns, even if the network still answers on
another band. The same is true of `wpa3-sae` when the access points stop
offering WPA3. So keep more than one band in the list where you can.

A machine with a working wired interface does not wait for its radio.
It boots on the wired interface and joins the wifi in the background.
Until the join finishes, the `WirelessJoined` condition is `False` with
the reason `Joining`, and the machine stays `Ready`. A wrong passphrase
appears in that condition while the machine can still reach the API.

If the radio is the only way to reach the cluster, check the console.
The machine cannot report a failed join to the API over that radio.
On the first boot it waits for the radio to join. The supplicant keeps
retrying, and the machine configures the address when the radio joins.
On a later boot, [a change to the network settings](https://liken.sh/docs/guides/troubleshoot/#a-machine-reverts-a-network-change)
can cause the machine to return to its previous configuration.

A network can have several access points with the same SSID. The
machine scans for a stronger one every 30 seconds while the signal is
below -70 dBm, and once an hour above that, and moves when a scan
finds one. An access point controller can also tell the radio to
move, with an 802.11v BSS transition request, and the radio moves. When the
access points support 802.11r fast transition, the radio uses it, so a
move does not repeat the full handshake. To see which access point a
machine is associated with, read
[`status.network.interfaces[].wireless`](https://liken.sh/docs/reference/machine/#statusnetworkinterfaceswireless).
Its `bssid`, `frequency`, and `band` identify the access point, and
`kubectl describe machine` lists a `Roamed` or `Associated` `Event`
for each move. When the radio loses its access point, `WirelessJoined`
is `False` with the reason `Joining` until the supplicant joins again,
and the message gives the 802.11 reason code. Some access point
controllers refuse a client for a minute or two after they disconnect
it. During that time the machine tries every access point of the
network at least every 30 seconds, and the console shows each access
point that refused it, with the 802.11 status code that it sent.
The signal level is the metric `liken_wireless_signal_dbm`
([Metrics](https://liken.sh/docs/reference/metrics/#the-radios)).

## 2. If the new machine is a leader

If the new machine will run a control plane, add its name to
[`spec.leaders`](https://liken.sh/docs/reference/cluster/#spec) in two places:

* On the live cluster, with `kubectl edit cluster`. Each machine reads
  the live Cluster to find its role.
* In your `mycluster/cluster.yaml`. A new machine reads this file
  to learn its role before it can reach the cluster.

Make the live edit before you install the machine. Keep an odd number
of leaders, so that the datastore can always reach a majority.

A change to `spec.leaders` reboots every machine, one at a time,
because each machine reads the leaders only when it boots. A follower
uses the leaders as its time sources, and each leader joins the
datastore at the address of the founding leader, the first name in the
list. When a
machine's `rebootPolicy` is `Manual`, its `ClusterConverged` condition
reports the reason `RebootPending`, and the APPROVED column of
`kubectl get disruptions` is `False` for its request. Approve each one
with
[`liken approve-reboot`](https://liken.sh/docs/reference/cli/#liken-approve-reboot), as
in [Upgrade the fleet](https://liken.sh/docs/guides/upgrade/).

## 3. Rebuild the install stick

If you transferred the Flux sync objects, wait for the transfer to
finish before changing membership. Copy the approved
`spec.fluxSyncTransfer` unchanged into the seed `cluster.yaml`.
Keep the original participants even for a replacement with the
same name. Use a [compatible release](https://liken.sh/docs/guides/rollback/#flux-sync-transfer)
and declare `machineState` on disk. The installer writes both
system slots so the machine can retire the local file before its
first k3s starts.

A change to the deployment layer needs new install media. Use the
release that your fleet runs, which `kubectl get clusters` shows in the
VERSION column. Pack the layer and the stick again with
[`liken layer`](https://liken.sh/docs/reference/cli/#liken-layer) and
[`liken stick`](https://liken.sh/docs/reference/cli/#liken-stick):

    ./liken layer mycluster mycluster/identity mycluster/deployment.cpio
    ./liken stick channel/<version> mycluster/deployment.cpio mycluster/install.img

Check the device name before the next command. The command
overwrites the device.

    sudo dd if=mycluster/install.img of=/dev/YOUR-STICK bs=4M oflag=direct status=progress

[Write an install stick](https://liken.sh/docs/guides/write-an-install-stick/) checks
the copy before a machine boots from it.

## 4. Boot the new machine from the stick

The stick's menu now lists the new machine. If this is
hardware you have not used with `liken` before, boot
`liken hardware report` first. It writes
`hardware-report.yaml` to the stick, so you can correct the machine's
disks, interfaces, and drivers before you install. [Install a
cluster](https://liken.sh/docs/guides/install/#5-boot-each-machine-from-the-stick)
describes the report and each console message that waits for you to
press Enter.

Check the machine name and back up anything you need from the disks
in its `spec.storage`. Selecting `wipe and install as <name>` erases
each of those disks without another prompt. The machine installs
itself and waits at the console.

    liken: installed to slot A. Remove the stick, then press Enter to power off. The next power-on boots from the disk.

Remove the stick, then press Enter. The machine powers off. Power it on
again, and it boots from its own disk.

## 5. Watch it join

    kubectl get machines

The new machine appears in the list, and its STATUS becomes `Ready`. It also
appears in `kubectl get nodes`. The rows of the other machines do not
change.
