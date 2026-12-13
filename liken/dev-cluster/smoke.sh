#!/usr/bin/env bash
#
# The smoke drill. It proves that a machine and blank disks become a
# Ready cluster node, with no person watching. The machine installs
# itself onto a blank disk first, then boots that disk under real
# firmware. The argument picks the firmware dialect: `smoke.sh uefi`
# runs the drill under OVMF, and `smoke.sh bios` runs it under
# SeaBIOS. CI runs both (`make smoke-uefi` and `make smoke-bios` from
# liken/).
#
# The drill has two steps. In step one, the machine installs itself:
# it boots the install image through -kernel, with QEMU as the
# bootloader, claims the blank boot disk, copies the release into
# slot A, and writes the boot chain for its firmware. The drill watches
# the console for the installer's verdict before the guest powers off.
# In step two, the machine boots from that disk with no -kernel help.
# Only the boot chain that the installer wrote can bring the node up.
# This is the arrangement that real machines use: the OS runs from a
# read-only system image on the machine's own disk, and the 1 GB
# memory envelope holds because no copy of the OS sits in RAM.
#
# The two dialects prove two different boot chains. Under UEFI, OVMF
# reads the boot entries that the installer wrote into NVRAM. Each
# entry loads the slot's kernel through its EFI stub, and the stub
# loads the initrd= files that the entry's command line names. Under
# BIOS, SeaBIOS runs the MBR's 440 bytes, those bytes load GRUB's
# core image from the raw biosBoot partition, GRUB reads its config
# from the bootHome filesystem, and the chosen slot's kernel boots. A
# node that reports Ready proves every link in its chain.
#
# The disk boot passes when node-1 reports Ready and the Machine
# and k3s AddOns pass the checks in smoke-status.sh.
#
# kubectl comes from the vendored k3s binary. The same file that the
# image packs as the machine's whole Kubernetes also runs fine on the
# build host, and `k3s kubectl` is a complete kubectl. The credential
# is the admin kubeconfig, minted offline from the deployment's
# identity (../identity/kubeconfig.go); the script never asks the
# machine for one.
#
# The drill starts from nothing: it deletes node-1's disks first,
# because the claim under test includes claiming and formatting blank
# disks. Locally, this is a factory reset of node-1: its cluster
# state, pod storage, and installed system are gone afterward. That
# is what a drill machine is for, but it is worth knowing before you
# run this drill next to state that you care about.

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$here"

FIRMWARE="${1:-}"
case "$FIRMWARE" in
    uefi | bios) ;;
    *)
        echo "usage: smoke.sh <uefi|bios> [drill-label]" >&2
        exit 2
        ;;
esac

# The drill's name. It defaults to the firmware dialect (smoke-uefi,
# smoke-bios), which is what the two firmware drills prove. A caller
# that proves something else passes its own label: the hardware-parity
# drill passes "hardware", so its output and its evidence read
# smoke-hardware.
drill="smoke-${2:-$FIRMWARE}"

# The hardware shape and the install image the drill boots. Both
# default to the paravirtual lab: virtio controllers and the dev
# cluster's own install image. The hardware-parity drill overrides them
# from dev-cluster/Makefile (HARDWARE=metal and the hardware
# deployment's install image) so the same script drives the metal
# shape. HARDWARE passes to every make invocation below; INSTALL_CPIO
# matters only to the install boot, which is the boot that carries an
# initramfs.
#
# REPORT_STICK, when set, is a stick image to drill the hardware
# report against before the install: the drill boots liken.report with
# a copy of this stick attached over USB, and checks the proposal the
# report writes onto it. Empty skips the report step, which is the
# right default for the firmware drills: the report's value is the
# module path, so it proves the most on the metal shape.
HARDWARE="${HARDWARE:-virtio}"
INSTALL_CPIO="${INSTALL_CPIO:-image/install.cpio}"
REPORT_STICK="${REPORT_STICK:-}"

K3S_VERSION="$(<../k3s/VERSION)"
K3S="../k3s/dist/${K3S_VERSION}/k3s"
KUBECONFIG_FILE="identity/kubeconfig"

# Every boot keeps two records, and each boot keeps its own pair. The
# console log is what the machine said over its serial port. The QEMU
# log is what QEMU and make said about the machine, and it is the only
# record of a boot that failed before the machine could speak. The
# drill boots the same guest up to three times, so the pairs carry the
# boot's name: a shared file would let the last boot erase the
# evidence of the boot that actually failed.
CONSOLE_LOG="guests/node-1/console.log"
QEMU_LOG="guests/node-1/qemu.log"
INSTALL_LOG="guests/node-1/install-console.log"
INSTALL_QEMU_LOG="guests/node-1/install-qemu.log"
REPORT_LOG="guests/node-1/report-console.log"
REPORT_QEMU_LOG="guests/node-1/report-qemu.log"

# How long the node gets to become Ready. A KVM boot reaches Ready in
# under half a minute. Two minutes covers a CI runner's slower disks
# and shared CPUs. The install boot gets its own larger bound below;
# this deadline covers only the disk boot. The script catches a guest
# that dies outright immediately, so this deadline sets only how
# long a hung boot can hold up the run. Override this value for
# experiments: SMOKE_DEADLINE=10 gives a quick way to rehearse the
# failure path.
SMOKE_DEADLINE="${SMOKE_DEADLINE:-120}"

# How long each report or install boot gets to print its verdict
# on the console. 180 seconds covers the
# virtio and the metal shapes, whose installs finish in well under a
# minute. The emmc drill overrides it: QEMU's emmc emulation writes
# at about 32 MiB per second, the install formats every storage role
# on the one card, and the lab measured that install at 200 seconds
# of guest time. Like SMOKE_DEADLINE above, this bound only sets how
# long a hung boot can hold up the run; a guest that dies fails the
# drill immediately.
HOLD_DEADLINE="${HOLD_DEADLINE:-180}"

for f in "$K3S" "$KUBECONFIG_FILE" "$INSTALL_CPIO"; do
    [[ -e "$f" ]] || {
        echo "$drill: missing $f. Run \`make $drill\` from liken/," >&2
        echo "which builds the artifacts and mints the kubeconfig first" >&2
        exit 1
    }
done

# A zero duration disables GNU timeout.
for deadline in "$HOLD_DEADLINE" "$SMOKE_DEADLINE"; do
    [[ "$deadline" =~ ^[1-9][0-9]*$ ]] || {
        echo "$drill: expected a positive deadline in seconds, got '$deadline'" >&2
        exit 2
    }
done

command -v pidwait >/dev/null || {
    echo "$drill: install pidwait from procps to wait for QEMU to release its disks" >&2
    exit 1
}

# The factory reset described above.
rm -rf guests/node-1
mkdir -p guests/node-1

# On failure, return the evidence of every boot that ran, in the order
# the drill ran them. The reader gets the whole sequence, because the
# fault often starts in an earlier boot than the one that failed: an
# install that wrote a bad boot entry looks healthy until the disk boot
# cannot find a kernel.
#
# tail_log prints one record if the drill produced it. A boot that
# never ran leaves no file, and a file that is absent is not a fault.
tail_log() {
    local log="$1" lines="$2"
    [[ -e "$log" ]] || return 0
    echo "$drill: the last of $log:" >&2
    tail -n "$lines" "$log" >&2
}

evidence() {
    # The console log gets more lines than the QEMU log, because it
    # carries the machine's own account of the boot. The QEMU log holds
    # the explanation for cases where the machine never got far enough
    # to speak, for example a missing host tool, a bad flag, or missing
    # firmware, and those faults are short.
    tail_log "$REPORT_LOG" 40
    tail_log "$REPORT_QEMU_LOG" 20
    tail_log "$INSTALL_LOG" 40
    tail_log "$INSTALL_QEMU_LOG" 20
    tail_log "$CONSOLE_LOG" 40
    tail_log "$QEMU_LOG" 20
}

# Each boot and its watcher run in separate process groups. A signal
# to the group reaches QEMU even if make has already exited, and stops
# the console follower or kubectl even if the watcher finished first.
guest=""
watcher=""

# QEMU can still be flushing the disk after make exits. Each pidwait
# blocks until the group members it saw have exited. Check again for
# children they started during shutdown. Zombies hold no disk locks.
wait_group() {
    # shellcheck disable=SC2016 # The child shell expands the arguments.
    timeout "$2" bash -c '
        while true; do
            pidwait -g "$1" -r R,S,D,T,t,I
            case $? in
                0) continue ;;
                1) exit 0 ;;
                *) exit 1 ;;
            esac
        done
    ' bash "$1"
}

stop_group() {
    local leader="$1"
    [[ -n "$leader" ]] || return 0

    # A cancellation can arrive before setsid creates the group.
    kill -TERM -- "-$leader" 2>/dev/null || kill -TERM "$leader" 2>/dev/null || true
    wait_group "$leader" 10s && return 0

    echo "$drill: process group $leader did not exit within 10s, sending SIGKILL" >&2
    kill -KILL -- "-$leader" 2>/dev/null || true
    wait_group "$leader" 2s && return 0

    echo "$drill: could not confirm that process group $leader exited" >&2
    return 1
}

teardown() {
    local status=0
    stop_group "$watcher" || status=1
    watcher=""
    stop_group "$guest" || status=1
    guest=""
    return "$status"
}

trap teardown EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

start_guest() {
    local log="$1" qemu_log="$2"
    shift 2
    # Open the file before either process starts. A follower can now
    # read from the first byte even if QEMU has yet to open its port.
    : > "$log"
    setsid make "$@" NODE=node-1 FIRMWARE="$FIRMWARE" HARDWARE="$HARDWARE" \
        CONSOLE="file:$log" </dev/null >"$qemu_log" 2>&1 &
    guest=$!
}

# A pipeline would wait for tail to write again after grep exits.
# The guest may never write another byte to the console.
follow_console() {
    local log="$1" deadline="$2" pattern="$3"
    # shellcheck disable=SC2016 # The child shell expands the arguments.
    setsid timeout "${deadline}s" bash -c '
        grep -aEq "$2" < <(tail -n +1 -f "$1")
    ' bash "$log" "$pattern" &
    watcher=$!
}

# The installer prints its verdict after syncing the disk. QEMU can
# exit before tail delivers it, so check the final log even when the
# guest exits first.
watch_hold() {
    local log="$1" success="$2" failure="$3" what="$4"
    local finished status=0 boot="$guest"
    follow_console "$log" "$HOLD_DEADLINE" "$success|$failure"
    wait -n -p finished "$guest" "$watcher" || status=$?
    teardown

    # A message written during teardown cannot satisfy the deadline.
    if [[ "$finished" != "$boot" && "$status" == 124 ]]; then
        echo "$drill: $what did not finish within ${HOLD_DEADLINE}s" >&2
    elif grep -aFq "$success" "$log"; then
        return 0
    elif grep -aFq "$failure" "$log"; then
        echo "$drill: $what reported a failure" >&2
    elif [[ "$finished" == "$boot" ]]; then
        echo "$drill: $what exited without completing" >&2
    else
        echo "$drill: could not follow $log" >&2
    fi
    evidence
    exit 1
}

# Step zero, on the drills that carry a stick: the hardware report.
# This is the boot a person runs first on a machine they do not know,
# so the drill runs it first too. The guest boots liken.report with a
# copy of the stick attached over USB, exactly the composition a real
# report boot sees: the report must load the stick's own controller
# driver (usb-storage) to write the proposal, and must then keep both
# that driver and the stick's disk out of the proposal itself.
if [[ -n "$REPORT_STICK" ]]; then
    echo "$drill: booting the hardware report"
    cp "$REPORT_STICK" guests/node-1/stick.img
    start_guest "$REPORT_LOG" "$REPORT_QEMU_LOG" run BOOT=kernel \
        INITRD="$INSTALL_CPIO" LIKEN_BOOT_ARGS=liken.report \
        QEMU_EXIT_ON_REBOOT=-no-reboot \
        QEMU_EXTRA="-device qemu-xhci -drive file=guests/node-1/stick.img,format=raw,if=none,id=stick -device usb-storage,drive=stick"
    watch_hold "$REPORT_LOG" \
        "liken: wrote this report to the stick" \
        "to the stick failed" \
        "the report boot"

    # The proposal's proof, read straight from the stick image. The
    # drill searches the raw image rather than mounting it, because a
    # mount needs root and the FAT clusters of one small, fresh file
    # are contiguous in practice. Every marker is a concrete observed
    # value that exists nowhere else on the stick: a bare phrase from
    # the proposal's own template would also match the template string
    # inside the liken binaries the stick carries, and a plain module
    # name would also match the deployment layer.
    proposal_carries() {
        grep -a -q -- "$1" guests/node-1/stick.img || {
            echo "$drill: the proposal on the stick is missing \"$1\"" >&2
            evidence
            exit 1
        }
    }
    proposal_carries "): e1000"      # the NIC evidence names the driver
    proposal_carries "MAC 52:54:00:" # the interface evidence carries real MACs
    proposal_carries "#   /dev/sda"  # the disk evidence lists the AHCI disks
    proposal_carries "(/dev/sdd is the install stick" # named in evidence, not proposed
    for stickism in "): usb-storage" "- usb-storage" "): uas" "- uas" "device: /dev/sdd"; do
        if grep -a -q -- "$stickism" guests/node-1/stick.img; then
            echo "$drill: the proposal put the installation stick in the manifest (\"$stickism\")" >&2
            evidence
            exit 1
        fi
    done
    echo "$drill: the report wrote a sound proposal to the stick"
fi

# Step one: the install.
echo "$drill: installing node-1 ($FIRMWARE, $HARDWARE)"
start_guest "$INSTALL_LOG" "$INSTALL_QEMU_LOG" install INSTALL_CPIO="$INSTALL_CPIO"
watch_hold "$INSTALL_LOG" \
    "liken: installed to slot" \
    "liken: the install did not finish" \
    "the install boot"
# The lab and release binaries can share a version stamp. Check the
# name the installer read from release.yaml before booting the disk.
if [[ -n ${EXPECTED_RELEASE:-} ]] && ! grep -aFq "liken: install: installing release $EXPECTED_RELEASE," "$INSTALL_LOG"; then
    echo "$drill: the installer did not report the expected release $EXPECTED_RELEASE" >&2
    evidence
    exit 1
fi
echo "$drill: install complete; booting the installed disk"

# Step two. The guest must stay up through all of the API checks.
wait_for_check() {
    local finished status=0
    wait -n -p finished "$guest" "$watcher" || status=$?
    if [[ "$finished" == "$guest" ]]; then
        echo "$drill: the guest exited before the disk boot checks finished" >&2
    elif (( status == 0 )); then
        stop_group "$watcher"
        watcher=""
        return 0
    elif (( status == 124 )); then
        echo "$drill: k3s did not report ready within ${SMOKE_DEADLINE}s" >&2
    fi
    teardown
    evidence
    exit 1
}

# init logs READY=1 from the k3s process it started. That tells us
# when to open the API watch. The Node must still report Ready within
# the same deadline.
started=$SECONDS
start_guest "$CONSOLE_LOG" "$QEMU_LOG" run BOOT=disk
echo "$drill: waiting up to ${SMOKE_DEADLINE}s for Ready"
follow_console "$CONSOLE_LOG" "$SMOKE_DEADLINE" 'liken: k3s \(pid [0-9]+\) is ready'
wait_for_check
setsid bash ./smoke-status.sh "$drill" "$FIRMWARE" "$HARDWARE" "$SMOKE_DEADLINE" \
    "$((SECONDS - started))" &
watcher=$!
wait_for_check
teardown
