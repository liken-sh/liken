# Every artifact in liken is a plain file with real prerequisites.
# This fact makes GNU Make's model (files, prerequisites, timestamps)
# a natural way to drive the build.
#
# The build gets its inputs in two ways. Most of the system is
# vendored: the build fetches the kernel, k3s, the xtables binaries,
# and the trust store at a pinned version, and verifies each one. The
# Go programs compiled here are liken itself: the init, the two
# operators, and the log relays.
#
# The structure follows the repo's rule to organize by domain. Each
# domain directory (kernel/, k3s/, init/, image/, and so on) has its
# own Makefile. That Makefile owns its rules, and you can run it
# alone with `make -C <domain>`. This Makefile names the
# artifacts that the domains exchange, and it delegates the work of
# producing them.

# A recipe that fails, or a build that is killed during one, leaves its
# target partly written and newer than its inputs. make deletes that
# target, so the next build makes it again and does not take it as
# current.
.DELETE_ON_ERROR:

# liken's own version stamps the binaries. For a release build, the
# stamp is a release name. For every development build, the stamp is
# the git-described commit. version.mk explains the mechanism, and
# the stamp file that lets Make track the version.
include version.mk

# Version pins name the vendored artifacts. This Makefile reads
# these pins too, because downstream rules (the image build, QEMU)
# depend on the real files that the pins name, not on phony targets.
KERNEL_VERSION := $(strip $(file <kernel/VERSION))
KERNEL_DIST := kernel/dist/$(KERNEL_VERSION)
K3S_VERSION := $(strip $(file <k3s/VERSION))
K3S_DIST := k3s/dist/$(K3S_VERSION)
XTABLES_VERSION := $(strip $(file <xtables/VERSION))
XTABLES_DIST := xtables/dist/$(XTABLES_VERSION)
TRUST_VERSION := $(strip $(file <../trust/VERSION))
TRUST_DIST := ../trust/dist/$(TRUST_VERSION)
OPENISCSI_DIST := open-iscsi/dist
SYSTEMDBOOT_VERSION := $(strip $(file <systemd-boot/VERSION))
SYSTEMDBOOT_DIST := systemd-boot/dist/$(SYSTEMDBOOT_VERSION)
GRUB_VERSION := $(strip $(file <grub/VERSION))
GRUB_DIST := grub/dist/$(GRUB_VERSION)
HWDATA_VERSION := $(strip $(file <hwdata/VERSION))
HWDATA_DIST := hwdata/dist/$(HWDATA_VERSION)
LINUXFIRMWARE_VERSION := $(strip $(file <linux-firmware/VERSION))
LINUXFIRMWARE_DIST := linux-firmware/dist/$(LINUXFIRMWARE_VERSION)
MICROCODE_VERSION := $(strip $(file <microcode/VERSION))
MICROCODE_DIST := microcode/dist/$(MICROCODE_VERSION)

# The userland builds its static binaries in the buildroot image that
# toolchains/images.toml names. The table holds every outside image,
# so a change to any entry runs the userland's rule again. The rule
# compares the key of the inputs, which holds the `buildroot` line
# alone, with the key that dist/ was built for, and keeps dist/ when
# they match.
IMAGE_PINS := ../toolchains/images.toml

# The static programs that buildroot builds land in one directory,
# because one buildroot build writes all of them. userland/Makefile
# names the files and their prerequisites.
USERLAND_DIST := userland/dist
USERLAND_OUTPUTS := $(USERLAND_DIST)/sbin/mke2fs $(USERLAND_DIST)/sbin/mount.nfs \
	$(USERLAND_DIST)/sbin/iscsid $(USERLAND_DIST)/sbin/iscsiadm \
	$(USERLAND_DIST)/sbin/wpa_supplicant $(USERLAND_DIST)/zoneinfo/UTC \
	$(USERLAND_DIST)/versions $(USERLAND_DIST)/sbom.cdx.json \
	$(USERLAND_DIST)/evidence/shipped

all: kernel k3s xtables trust userland open-iscsi systemd-boot grub hwdata linux-firmware microcode licensing init mount machine-operator cluster-operator logs cli identity image

# The version is part of the artifact's name. So a pin bump changes
# the target path itself, and Make rebuilds the artifact with no
# extra staleness tracking. The prerequisites here match the
# prerequisites that the kernel domain's own Makefile declares.
$(KERNEL_DIST)/vmlinuz: kernel/VERSION kernel/pin.toml kernel/fetch.sh
	$(MAKE) -C kernel

kernel: $(KERNEL_DIST)/vmlinuz

# k3s packages all of Kubernetes as one pinned, verified download.
# See k3s/fetch.sh.
$(K3S_DIST)/k3s: k3s/VERSION k3s/pin.toml k3s/fetch.sh
	$(MAKE) -C k3s

k3s: $(K3S_DIST)/k3s

# The build vendors the netfilter userspace tools from the same
# project that builds k3s's own bundled copy. See xtables/fetch.sh.
$(XTABLES_DIST)/bin/xtables-legacy-multi: xtables/VERSION xtables/pin.toml xtables/fetch.sh
	$(MAKE) -C xtables

xtables: $(XTABLES_DIST)/bin/xtables-legacy-multi

# These are the CA certificates that the machine trusts. The build
# pins them by snapshot date. See ../trust/fetch.sh: the trust store is
# its own component, which the INDI and other images read too.
$(TRUST_DIST)/cacert.pem: ../trust/VERSION ../trust/pin.toml ../trust/fetch.sh
	$(MAKE) -C ../trust

trust: $(TRUST_DIST)/cacert.pem

# The PCI naming database is the file that lets the unclaimed-hardware
# report name devices in words. See hwdata/fetch.sh.
$(HWDATA_DIST)/pci.ids: hwdata/VERSION hwdata/pin.toml hwdata/fetch.sh
	$(MAKE) -C hwdata

hwdata: $(HWDATA_DIST)/pci.ids

# The driver firmware blobs, derived from the kernel's own module
# tree rather than curated. The vmlinuz prerequisite is load-bearing
# twice: the derivation reads the kernel's modules, and a kernel bump
# must re-derive the set. See linux-firmware/fetch.sh and derive.sh.
$(LINUXFIRMWARE_DIST)/derived.txt: linux-firmware/VERSION linux-firmware/pin.toml \
		linux-firmware/fetch.sh linux-firmware/derive.sh \
		$(KERNEL_DIST)/vmlinuz
	$(MAKE) -C linux-firmware

linux-firmware: $(LINUXFIRMWARE_DIST)/derived.txt

# The CPU microcode early cpio. The linux-firmware prerequisite is
# where the AMD families come from; the Intel half has its own pin
# and fetch. See microcode/fetch.sh.
$(MICROCODE_DIST)/microcode.cpio: microcode/VERSION microcode/pin.toml microcode/fetch.sh \
		$(LINUXFIRMWARE_DIST)/derived.txt
	$(MAKE) -C microcode

microcode: $(MICROCODE_DIST)/microcode.cpio

# The static programs: mke2fs, which init runs to make a filesystem
# on a claimed disk; mount.nfs, the host half of the nfs feature;
# iscsid and iscsiadm, the host half of the iscsi feature;
# wpa_supplicant, which init runs for a wireless spec.network entry;
# and the time zone database, which a CronJob's spec.timeZone names a
# zone of. buildroot builds them from pinned source in a pinned
# container. See userland/build.sh. When the registry holds a build of
# the same inputs, userland/artifact.sh pulls it in place of a build.
# The prerequisites match the ones that userland/Makefile declares.
$(USERLAND_OUTPUTS) &: $(addprefix userland/,VERSION fetch.sh build.sh evidence.sh artifact.sh buildroot.sh \
		common.config os.config external.desc Config.in external.mk versions.mk \
		wpa_supplicant.config) \
		$(shell find userland/patches userland/iscsi -type f) $(IMAGE_PINS)
	$(MAKE) -C userland

userland: $(USERLAND_OUTPUTS)

# The iSCSI initiator's OCI image, which runs iscsid as the iscsi
# feature's DaemonSet. The open-iscsi domain copies iscsid and
# iscsiadm out of the userland and packages the image from the same
# iscsid.
#
# Two rules match the domain's own rules. The binaries depend only on
# the userland's. The image tar also includes the liken version, so
# only the tar goes stale when the version changes.
$(OPENISCSI_DIST)/iscsid $(OPENISCSI_DIST)/iscsiadm &: \
		$(USERLAND_DIST)/sbin/iscsid $(USERLAND_DIST)/sbin/iscsiadm
	$(MAKE) -C open-iscsi

$(OPENISCSI_DIST)/iscsid-image.tar: $(OPENISCSI_DIST)/iscsid \
		image/oci.sh $(LIKEN_VERSION_STAMP)
	$(MAKE) -C open-iscsi

open-iscsi: $(OPENISCSI_DIST)/iscsid-image.tar

# systemd-boot is the boot menu on install media. Its fetch.sh
# explains why the stick needs a boot program when installed machines
# do not.
$(SYSTEMDBOOT_DIST)/systemd-bootx64.efi: systemd-boot/VERSION systemd-boot/pin.toml systemd-boot/fetch.sh
	$(MAKE) -C systemd-boot

systemd-boot: $(SYSTEMDBOOT_DIST)/systemd-bootx64.efi

# grub is the bootloader on BIOS machines. Its fetch.sh explains why
# BIOS machines need one when UEFI machines do not. One make run
# produces both boot-sector artifacts: the fetch step delivers
# grub-boot.img, and the build links the core image beside it.
$(GRUB_DIST)/grub-core.img $(GRUB_DIST)/grub-boot.img &: grub/VERSION grub/pin.toml grub/fetch.sh grub/early.cfg grub/Makefile
	$(MAKE) -C grub

grub: $(GRUB_DIST)/grub-core.img

# Every release bundles third-party notices beside its binaries.
# Several artifacts carry GPL- and LGPL-licensed components, and the
# terms of those licenses require the notices to travel with the
# bytes. See licensing/Makefile, which also owns the
# corresponding-source mirror that the release workflow publishes.
licensing/dist/LICENSES.md: licensing/NOTICES.md licensing/Makefile LICENSE $(wildcard licensing/texts/*.txt) \
		$(MICROCODE_DIST)/microcode.cpio
	$(MAKE) -C licensing

licensing: licensing/dist/LICENSES.md

# The rules that follow build liken's own programs. Each one names
# the shared packages that its binary reads, so a change to a shared
# package rebuilds every binary that reads it. A missing name leaves
# a stale binary that Make treats as current, and the program then
# runs against a version of the API it was never compiled with.
# `go list -deps ./init` is the authority on the real set; check a
# rule against it when the imports change. Each domain's own Makefile
# carries the same list from its side of the directory boundary, so
# change the two together.

# This is liken itself, the Go program that boots as PID 1. See
# init/main.go's header comment.
init/dist/liken: $(wildcard init/*.go) go.mod go.sum \
		$(wildcard api/*.go) $(wildcard cluster/*.go) \
		$(wildcard machine/*.go) $(wildcard disks/*.go) \
		$(wildcard hardware/*.go) \
		$(wildcard ../kubernetes/conditions/*.go) ../kubernetes/go.mod \
		$(LIKEN_VERSION_STAMP)
	$(MAKE) -C init

init: init/dist/liken

# This is mount(8), the one program here that exists because another
# program calls it by name. The kubelet mounts a pod's volumes by
# running `mount`, so the OS has to have one, and mount/main.go's
# header comment explains what the command really does. It shares no
# package with anything else, so its only inputs are its own sources.
mount/dist/mount: $(wildcard mount/*.go) go.mod go.sum
	$(MAKE) -C mount

mount: mount/dist/mount

# The machine operator is the node-local half of operating the OS
# through the cluster's API. The cluster operator is the fleet-level
# half: one pod per machine, versus one pod per fleet. Each main.go's
# header comment explains this difference. The build packages both as
# hand-assembled OCI images, using image/oci.sh, the recipe that
# every in-cluster binary shares. Both share the kubernetes package,
# liken's resources over the raw API client, and the shared module
# kubernetes/ at the top of the repository, which holds the client,
# the watch, and the cache. So both rebuild when either one changes.
machine-operator/dist/liken-machine-operator-image.tar: $(wildcard machine-operator/*.go) \
		go.mod go.sum image/oci.sh \
		$(wildcard api/*.go) $(wildcard cluster/*.go) \
		$(wildcard machine/*.go) $(wildcard kubernetes/*.go) $(wildcard kubernetes/*/*.go) \
		$(wildcard ../kubernetes/*/*.go) ../kubernetes/go.mod $(wildcard hardware/*.go) \
		$(HWDATA_DIST)/pci.ids $(LIKEN_VERSION_STAMP)
	$(MAKE) -C machine-operator

machine-operator: machine-operator/dist/liken-machine-operator-image.tar

cluster-operator/dist/liken-cluster-operator-image.tar: flux/VERSION flux/pin.toml flux/fetch.sh \
		$(wildcard cluster-operator/*.go) \
		go.mod go.sum image/oci.sh \
		$(wildcard api/*.go) $(wildcard cluster/*.go) \
		$(wildcard machine/*.go) $(wildcard kubernetes/*.go) $(wildcard kubernetes/*/*.go) \
		$(wildcard ../kubernetes/*/*.go) ../kubernetes/go.mod $(LIKEN_VERSION_STAMP)
	$(MAKE) -C cluster-operator

cluster-operator: cluster-operator/dist/liken-cluster-operator-image.tar

# The log relays carry the machine's host-level log streams (the
# kernel's, init's, k3s's, and containerd's) into the cluster as pod
# logs. The build packages the relays exactly like the operator: one
# static binary in a hand-assembled OCI image. See logs/main.go and
# image/oci.sh.
logs/dist/liken-logs-image.tar: $(wildcard logs/*.go) \
		go.mod go.sum image/oci.sh \
		$(wildcard api/*.go) $(wildcard machine/*.go) $(LIKEN_VERSION_STAMP)
	$(MAKE) -C logs

logs: logs/dist/liken-logs-image.tar

# The liken CLI is the toolkit that produces and operates deployments.
# See cli/main.go. It runs on the operator's workstation, not inside
# a machine, and public releases ship it. In this repo, the build
# also uses the CLI to mint the dev cluster's identity, below.
cli/dist/liken: $(wildcard cli/*.go) go.mod go.sum \
		$(wildcard api/*.go) $(wildcard cluster/*.go) \
		$(wildcard identity/*.go) $(wildcard machine/*.go) \
		$(wildcard kubernetes/*.go) $(wildcard ../kubernetes/*/*.go) ../kubernetes/go.mod \
		$(wildcard image/*.go) $(wildcard releases/*.go) \
		$(wildcard disks/*.go) $(wildcard scaffold/*.go) \
		$(wildcard scaffold/*.tmpl) $(wildcard verify/*.go) verify/trusted_root.json \
		$(wildcard releases/sbom/schema/*.go) $(wildcard releases/sbom/schema/*.json) \
		$(LIKEN_VERSION_STAMP)
	$(MAKE) -C cli

cli: cli/dist/liken

# The cluster's identity is a set of certificate authorities and the
# join token. The build mints it before any machine boots. See
# identity/mint.go. The token can exist this early because the CA it
# hashes already exists.
#
# An identity belongs to a deployment, not to the OS. So the toolkit
# takes the output directory as an argument, and this Makefile
# points that argument at the repo's own deployment, the same way the
# image build gets the dev cluster's manifests. The keys are
# gitignored, and the artifacts carry no version. If you lose or
# remake them, the next boot just gets a new identity. Minting keeps
# every artifact that already exists, so an adopted identity (`liken
# adopt`) is not changed by this rule.
IDENTITY_DIR := dev-cluster/identity

# The toolkit is an order-only prerequisite (after the |). Minting
# needs the CLI to exist, but the identity deliberately does not
# depend on the CLI's bytes. A rebuilt toolkit must never make Make
# treat the cluster's identity as stale.
$(IDENTITY_DIR)/tls/server-ca.crt $(IDENTITY_DIR)/token &: | cli/dist/liken
	cli/dist/liken mint $(IDENTITY_DIR)

identity: $(IDENTITY_DIR)/tls/server-ca.crt $(IDENTITY_DIR)/token

# This is an operator's admin credential, computed offline from the
# client CA. The machine never has to provide it. The command reads
# the endpoint from dev-cluster/cluster.yaml by default, but that
# endpoint is the lab's own segment, 10.10.0.1:6443, which the host
# cannot reach. -server points the kubeconfig at 16443 instead, the
# port dev-cluster/Makefile forwards from the founding leader. Name
# this kubeconfig file explicitly in commands, so you never touch a
# kubeconfig you already have:
#
#   kubectl --kubeconfig dev-cluster/identity/kubeconfig get nodes
kubeconfig: $(IDENTITY_DIR)/tls/server-ca.crt cli/dist/liken
	cli/dist/liken kubeconfig -server https://127.0.0.1:16443 dev-cluster

# This is where the OS build meets this repo's own deployment. The
# dev cluster's composed artifacts land beside its manifests and
# identity.
SYSTEM_IMAGE := image/dist/liken.sqfs
BOOT_ARCHIVE := image/dist/boot.cpio
IMAGE_DIR := dev-cluster/image

# The generic system build produces two artifacts from one build:
# liken.sqfs, the whole OS as a read-only filesystem image that init
# mounts as the root, and boot.cpio, the small initramfs that the
# boot loader stages. Neither artifact contains anything about any
# one deployment. They are the OS's own artifacts, so they land in
# the image domain's dist/.
# The prerequisites here match the prerequisites that image/Makefile's
# own rule declares, from its side of the directory boundary. When
# you change either list, change the other list to match.
$(SYSTEM_IMAGE) $(BOOT_ARCHIVE) &: init/dist/liken mount/dist/mount \
		$(KERNEL_DIST)/vmlinuz $(K3S_DIST)/k3s \
		$(XTABLES_DIST)/bin/xtables-legacy-multi \
		$(TRUST_DIST)/cacert.pem \
		$(USERLAND_OUTPUTS) \
		$(OPENISCSI_DIST)/iscsid $(OPENISCSI_DIST)/iscsiadm \
		$(OPENISCSI_DIST)/iscsid-image.tar \
		$(wildcard open-iscsi/manifests/*.yaml) \
		open-iscsi/modules.conf open-iscsi/iscsid.conf \
		nfs-utils/modules.conf \
		$(wildcard flux/manifests/*.yaml) \
		machine-operator/dist/liken-machine-operator-image.tar \
		$(wildcard machine-operator/manifests/*.yaml) \
		cluster-operator/dist/liken-cluster-operator-image.tar \
		$(wildcard cluster-operator/manifests/*.yaml) \
		$(wildcard machine/manifests/*.yaml) \
		$(wildcard cluster/manifests/*.yaml) \
		$(wildcard kubernetes/manifests/*.yaml) \
		logs/dist/liken-logs-image.tar \
		$(wildcard logs/manifests/*.yaml) \
		image/build.sh image/boot-modules.conf \
		$(HWDATA_DIST)/pci.ids \
		$(LINUXFIRMWARE_DIST)/derived.txt \
		$(shell find image/etc -type f) image/Makefile
	$(MAKE) -C image

image: $(SYSTEM_IMAGE) $(BOOT_ARCHIVE)

# The deployment layer is the small archive that turns the generic
# image into the dev cluster's image. It carries the dev cluster's
# manifests and its identity. image/layer.go explains the contents.
$(IMAGE_DIR)/deployment.cpio: cli/dist/liken \
		dev-cluster/cluster.yaml $(wildcard dev-cluster/machines/*.yaml) \
		$(IDENTITY_DIR)/tls/server-ca.crt $(IDENTITY_DIR)/token
	@mkdir -p $(IMAGE_DIR)
	cli/dist/liken layer dev-cluster $(IDENTITY_DIR) $@

# The dev cluster's -kernel boot initrd concatenates four parts: the
# microcode early cpio, which must come first because the kernel
# scans the very start of its initrd for microcode before it
# decompresses anything; the boot archive; the system image, wrapped
# in a bare cpio so the kernel unpacks it into rootfs as a file (init
# loop-mounts it from there, the from-RAM path that rootimage.go
# describes); and the deployment layer.
#
# The kernel's initramfs unpacker processes concatenated cpio
# archives in order into one filesystem. So this build joins the
# parts instead of rebuilding them: the system image is never opened,
# only wrapped and joined. Installed boots (BOOT=disk) do not use
# this file. Their slots carry the same artifacts unwrapped, and
# their boot entries pass each one as its own initrd, in this same
# order.
$(IMAGE_DIR)/initrd.cpio: $(MICROCODE_DIST)/microcode.cpio $(BOOT_ARCHIVE) $(SYSTEM_IMAGE) $(IMAGE_DIR)/deployment.cpio
	cat $(MICROCODE_DIST)/microcode.cpio $(BOOT_ARCHIVE) > $@
	(cd image/dist && echo liken.sqfs | cpio --quiet -o -H newc -R +0:+0) >> $@
	cat $(IMAGE_DIR)/deployment.cpio >> $@

# This target boots the dev cluster's machines. The dev cluster's
# Makefile documents the virtual hardware and every QEMU flag. These
# QEMU guests are used in place of the physical and cloud machines
# that liken really targets.
#
# NODE picks which machine runs in this terminal. To run the whole
# cluster, start one `make run` for the founding leader. Then start a
# `make run NODE=node-N` for each remaining machine, each in its own
# terminal.
#
# A guest reboot resets the VM in place. So the console shows a
# staged spec or a release upgrade applied end to end, with the
# shutdown and the next boot in one continuous log. As with every
# target here, this Makefile only makes sure the artifacts exist,
# in order, before it hands off to dev-cluster's own Makefile.
run: $(KERNEL_DIST)/vmlinuz $(IMAGE_DIR)/initrd.cpio
	$(MAKE) -C dev-cluster run

# The lab's storage server (dev-cluster/storage) is the guest that
# the iscsi and nfs features are tested against. It runs stock
# Debian, not liken, so it needs no OS artifacts built first. This
# target only exists so you can run everything from the root, for
# convenience.
storage:
	$(MAKE) -C dev-cluster storage

# The lab's container registry (dev-cluster/Makefile explains it)
# runs on the laptop and needs no OS artifacts either. These targets
# start and remove it from the root. dev-cluster/registry/push.sh
# fills it.
registry:
	$(MAKE) -C dev-cluster registry

registry-stop:
	$(MAKE) -C dev-cluster registry-stop

# One-shot boots are for debugging and automation. The liken.oneshot
# flag tells init not to restart k3s. When k3s first exits, the
# machine powers off, QEMU exits, and the console log becomes a
# complete, bounded record of the boot.
run-once: $(KERNEL_DIST)/vmlinuz $(IMAGE_DIR)/initrd.cpio
	$(MAKE) -C dev-cluster run-once

# The smoke drills boot node-1 unattended from blank disks: the
# machine installs itself, boots the installed disk under real
# firmware, and must report Ready over the cluster's API. See
# dev-cluster/smoke.sh. CI runs both drills after building
# everything. The UEFI drill proves the NVRAM boot-entry chain under
# OVMF, and the BIOS drill proves the MBR-and-GRUB chain under
# SeaBIOS. Each drill needs the install image and the admin
# kubeconfig that the readiness watch uses to authenticate.
smoke-uefi: $(KERNEL_DIST)/vmlinuz $(IMAGE_DIR)/install.cpio kubeconfig
	$(MAKE) -C dev-cluster smoke-uefi

smoke-bios: $(KERNEL_DIST)/vmlinuz $(IMAGE_DIR)/install.cpio kubeconfig
	$(MAKE) -C dev-cluster smoke-bios

# Both drills use node-1's disks, so run them in order even under -j.
# Repack the installer on every run so media checks the digests of
# the files we are about to publish, even on a retry of the same version.
RELEASE_DIR := releases/dist/$(VERSION)
RELEASE_MEDIA := $(IMAGE_DIR)/release
RELEASE_BOOT := VMLINUZ=../$(RELEASE_DIR)/vmlinuz \
		INSTALL_CPIO=../$(RELEASE_MEDIA)/install.cpio EXPECTED_RELEASE=$(VERSION)

smoke-release:
	@test -n "$(VERSION)" || { echo "usage: make smoke-release VERSION=yyyy.mm.dd-nnn"; exit 1; }
	chmod +x $(RELEASE_DIR)/liken
	$(RELEASE_DIR)/liken mint $(IDENTITY_DIR)
	$(RELEASE_DIR)/liken kubeconfig -server https://127.0.0.1:16443 dev-cluster
	mkdir -p $(RELEASE_MEDIA)
	$(RELEASE_DIR)/liken layer dev-cluster $(IDENTITY_DIR) $(RELEASE_MEDIA)/deployment.cpio
	$(RELEASE_DIR)/liken media $(RELEASE_DIR) $(RELEASE_MEDIA)/deployment.cpio $(RELEASE_MEDIA)/install.cpio
	$(MAKE) -C dev-cluster smoke-uefi $(RELEASE_BOOT)
	$(MAKE) -C dev-cluster smoke-bios $(RELEASE_BOOT)

# The lab's release-shaped channel bundles the current tree the way a
# published release is laid out. A real deployment downloads this
# directory from the release channel. The lab produces its own
# version, so the media targets below assemble it by the exact path a
# deployment would use.
#
# The bundle needs a name in the release grammar. So the lab uses
# today's date with serial 000, a serial that no published release
# ever carries (published releases start at 001). This serial marks
# the bundle as the lab's substitute, and it sorts below any real
# release cut the same day. The build removes yesterday's substitute
# first, so the channel only ever holds one.
#
# The substitute's SBOM lists what the pins' manifests and buildroot
# name, with no syft scan, so a rebuild of the lab stays quick.
# releases/sbom/scan.sh gives the difference.
LAB_VERSION := $(shell date +%Y.%m.%d)-000

$(IMAGE_DIR)/channel/$(LAB_VERSION)/release.yaml: $(SYSTEM_IMAGE) $(BOOT_ARCHIVE) \
		$(KERNEL_DIST)/vmlinuz $(MICROCODE_DIST)/microcode.cpio \
		cli/dist/liken $(LIKEN_VERSION_STAMP) \
		$(SYSTEMDBOOT_DIST)/systemd-bootx64.efi \
		$(GRUB_DIST)/grub-boot.img $(GRUB_DIST)/grub-core.img \
		licensing/dist/LICENSES.md \
		$(USERLAND_DIST)/sbom.cdx.json $(USERLAND_DIST)/evidence/shipped $(wildcard */pin.toml) ../trust/pin.toml \
		releases/sbom/scan.sh $(wildcard releases/sbom/*.go releases/sbom/schema/*.json)
	rm -rf $(IMAGE_DIR)/channel
	releases/sbom/scan.sh $(LAB_VERSION) $(IMAGE_DIR)/sbom.cdx.json
	cli/dist/liken bundle $(KERNEL_DIST)/vmlinuz $(SYSTEM_IMAGE) $(BOOT_ARCHIVE) \
		$(MICROCODE_DIST)/microcode.cpio \
		cli/dist/liken $(SYSTEMDBOOT_DIST)/systemd-bootx64.efi \
		$(GRUB_DIST)/grub-boot.img $(GRUB_DIST)/grub-core.img \
		licensing/dist/LICENSES.md $(IMAGE_DIR)/sbom.cdx.json \
		$(IMAGE_DIR)/channel $(LAB_VERSION)

# The install image is for the lab's fast -kernel boots. It composes
# the release with the lab's deployment layer, and it carries the
# payload that the installer verifies and copies onto a machine's own
# disk.
$(IMAGE_DIR)/install.cpio: $(IMAGE_DIR)/channel/$(LAB_VERSION)/release.yaml \
		$(IMAGE_DIR)/deployment.cpio cli/dist/liken
	cli/dist/liken media $(IMAGE_DIR)/channel/$(LAB_VERSION) $(IMAGE_DIR)/deployment.cpio $@

# The hardware-parity deployment (dev-cluster/hardware) boots the dev
# cluster on the shape a real machine has: the disks on an AHCI SATA
# controller and the network cards e1000, the controllers the kernel
# ships as modules. It reuses the dev cluster's cluster document (its
# cluster.yaml is a symlink to the dev cluster's) and the same
# identity, so its node-1 is the same founding leader and the same
# admin kubeconfig authenticates the readiness watch. Only the machine
# manifest differs, so only the layer and the install image differ.
# These rules mirror the dev cluster's own layer and install rules
# above, and share the one release channel. See
# dev-cluster/hardware/README.md.
HW_DIR := dev-cluster/hardware
HW_IMAGE_DIR := dev-cluster/hardware/image

$(HW_IMAGE_DIR)/deployment.cpio: cli/dist/liken \
		$(HW_DIR)/cluster.yaml $(wildcard $(HW_DIR)/machines/*.yaml) \
		$(IDENTITY_DIR)/tls/server-ca.crt $(IDENTITY_DIR)/token
	@mkdir -p $(HW_IMAGE_DIR)
	cli/dist/liken layer $(HW_DIR) $(IDENTITY_DIR) $@

$(HW_IMAGE_DIR)/install.cpio: $(IMAGE_DIR)/channel/$(LAB_VERSION)/release.yaml \
		$(HW_IMAGE_DIR)/deployment.cpio cli/dist/liken
	cli/dist/liken media $(IMAGE_DIR)/channel/$(LAB_VERSION) $(HW_IMAGE_DIR)/deployment.cpio $@

# The parity deployment's install stick, the same composition as the
# dev cluster's stick above. The parity smoke's report step needs a
# real stick: the hardware report writes its proposal onto the stick's
# filesystem, and it finds the stick by the GPT name the stick image
# carries, so no other medium can stand in for it.
$(HW_IMAGE_DIR)/stick.img: $(IMAGE_DIR)/channel/$(LAB_VERSION)/release.yaml \
		$(HW_IMAGE_DIR)/deployment.cpio cli/dist/liken
	cli/dist/liken stick -console ttyS0 $(IMAGE_DIR)/channel/$(LAB_VERSION) $(HW_IMAGE_DIR)/deployment.cpio $@

# The parity smoke walks the whole first-machine flow on the metal
# shape, from blank disks: boot the hardware report and check the
# proposal it writes to the stick, install, boot the installed disk,
# and wait for Ready, the same verdict as smoke-uefi. It proves the
# storage and network module paths a virtio guest never walks. This
# target sits beside the dev cluster's smoke targets in spirit; it
# lives here because it needs the hardware install image and stick
# defined just above.
smoke-hardware: $(KERNEL_DIST)/vmlinuz $(HW_IMAGE_DIR)/install.cpio \
		$(HW_IMAGE_DIR)/stick.img kubeconfig
	$(MAKE) -C dev-cluster smoke-hardware

# The eMMC deployment (dev-cluster/emmc) boots the dev cluster on a
# machine whose only disk is an eMMC card behind an sdhci-pci
# controller. Like the parity deployment above, it reuses the dev
# cluster's cluster document and identity, so its node-1 is the same
# founding leader and the same admin kubeconfig authenticates the
# readiness watch. Only the machine manifest differs, so only the
# layer and the install image differ, and one release channel serves
# all three deployments. It needs no install stick, because its
# drill runs no report boot. dev-cluster/emmc/README.md tells the
# story.
EMMC_DIR := dev-cluster/emmc
EMMC_IMAGE_DIR := dev-cluster/emmc/image

$(EMMC_IMAGE_DIR)/deployment.cpio: cli/dist/liken \
		$(EMMC_DIR)/cluster.yaml $(wildcard $(EMMC_DIR)/machines/*.yaml) \
		$(IDENTITY_DIR)/tls/server-ca.crt $(IDENTITY_DIR)/token
	@mkdir -p $(EMMC_IMAGE_DIR)
	cli/dist/liken layer $(EMMC_DIR) $(IDENTITY_DIR) $@

$(EMMC_IMAGE_DIR)/install.cpio: $(IMAGE_DIR)/channel/$(LAB_VERSION)/release.yaml \
		$(EMMC_IMAGE_DIR)/deployment.cpio cli/dist/liken
	cli/dist/liken media $(IMAGE_DIR)/channel/$(LAB_VERSION) $(EMMC_IMAGE_DIR)/deployment.cpio $@

# The eMMC smoke installs node-1 onto a blank card and boots the
# installed card under OVMF, the same two steps and the same Ready
# verdict as smoke-uefi. It proves the boot archive's eMMC modules,
# the disk walk's skip of the card's boot and RPMB areas, and a
# one-disk machine claiming every storage role on the one disk.
# Run it locally with QEMU 9.1 or later for the emmc device.
smoke-emmc: $(KERNEL_DIST)/vmlinuz $(EMMC_IMAGE_DIR)/install.cpio kubeconfig
	$(MAKE) -C dev-cluster smoke-emmc

# The install stick holds the same release and layer as a bootable
# disk image, with the machine menu. This is the medium that real
# hardware uses. The lab sets console=ttyS0 so the menu and every
# installed machine stay on the serial console that QEMU shows.
$(IMAGE_DIR)/stick.img: $(IMAGE_DIR)/channel/$(LAB_VERSION)/release.yaml \
		$(IMAGE_DIR)/deployment.cpio cli/dist/liken
	cli/dist/liken stick -console ttyS0 $(IMAGE_DIR)/channel/$(LAB_VERSION) $(IMAGE_DIR)/deployment.cpio $@

# To install a machine, boot it once from the "USB stick" (the
# install image, loaded via -kernel). The machine wipes every declared
# disk, including its state disk, then writes this release
# onto its own system slots, then powers off. After that,
# `make run NODE=x` boots the machine from that disk.
install: $(IMAGE_DIR)/install.cpio
	$(MAKE) -C dev-cluster install

# This target installs a machine through the real stick, under real
# firmware. OVMF's removable-media path boots systemd-boot's menu on
# the serial console, and a person picks the machine. This drill
# matches what real hardware does. Daily lab installs use the
# unattended target above instead.
install-stick: $(IMAGE_DIR)/stick.img
	$(MAKE) -C dev-cluster install-stick

# The GitOps lab (gitops-cluster/) is the repo's second deployment:
# a one-leader fleet whose declared state lives in a git repository,
# kept for developing the GitOps feature. Its own Makefile explains
# what it is and how it differs from the dev cluster. The rules here
# mirror the dev cluster's composition rules above, against this
# lab's manifests and identity. The release channel bundle is
# shared on purpose: a channel carries no deployment, so the one
# bundle above serves both labs.
GITOPS_IDENTITY_DIR := gitops-cluster/identity
GITOPS_IMAGE_DIR := gitops-cluster/image

$(GITOPS_IDENTITY_DIR)/tls/server-ca.crt $(GITOPS_IDENTITY_DIR)/token &: | cli/dist/liken
	cli/dist/liken mint $(GITOPS_IDENTITY_DIR)

# Same caveat as the dev cluster's kubeconfig target above: the
# endpoint in gitops-cluster/cluster.yaml is the lab's own segment,
# unreachable from the host. This lab's leader forwards 17443, one
# above the dev cluster's 16443, so -server points there instead.
kubeconfig-gitops: $(GITOPS_IDENTITY_DIR)/tls/server-ca.crt cli/dist/liken
	cli/dist/liken kubeconfig -server https://127.0.0.1:17443 gitops-cluster

$(GITOPS_IMAGE_DIR)/deployment.cpio: cli/dist/liken \
		gitops-cluster/cluster.yaml $(wildcard gitops-cluster/machines/*.yaml) \
		$(GITOPS_IDENTITY_DIR)/tls/server-ca.crt $(GITOPS_IDENTITY_DIR)/token
	@mkdir -p $(GITOPS_IMAGE_DIR)
	cli/dist/liken layer gitops-cluster $(GITOPS_IDENTITY_DIR) $@

$(GITOPS_IMAGE_DIR)/initrd.cpio: $(MICROCODE_DIST)/microcode.cpio $(BOOT_ARCHIVE) $(SYSTEM_IMAGE) $(GITOPS_IMAGE_DIR)/deployment.cpio
	cat $(MICROCODE_DIST)/microcode.cpio $(BOOT_ARCHIVE) > $@
	(cd image/dist && echo liken.sqfs | cpio --quiet -o -H newc -R +0:+0) >> $@
	cat $(GITOPS_IMAGE_DIR)/deployment.cpio >> $@

$(GITOPS_IMAGE_DIR)/install.cpio: $(IMAGE_DIR)/channel/$(LAB_VERSION)/release.yaml \
		$(GITOPS_IMAGE_DIR)/deployment.cpio cli/dist/liken
	cli/dist/liken media $(IMAGE_DIR)/channel/$(LAB_VERSION) $(GITOPS_IMAGE_DIR)/deployment.cpio $@

run-gitops: $(KERNEL_DIST)/vmlinuz $(GITOPS_IMAGE_DIR)/initrd.cpio
	$(MAKE) -C gitops-cluster run

install-gitops: $(GITOPS_IMAGE_DIR)/install.cpio
	$(MAKE) -C gitops-cluster install

# This target produces a release: the same system, rebuilt under a
# different version stamp and bundled into releases/dist/ the way a
# release webserver lays it out. The releases Makefile explains the
# shape.
#
# This Makefile's contribution is the vendored inputs. A release
# rebuilds init, the operators, and the image, but the kernel, k3s,
# and the other vendored artifacts are pinned by their own domains
# and shared by every release. A release contains no deployment and
# no per-deployment channel. The lab's machines upgrade from this
# bundle directly, and they carry their own deployment layer between
# slots.
release: kernel k3s xtables trust userland open-iscsi hwdata linux-firmware microcode
	$(MAKE) -C releases release

# This target scans what `make all` built for known vulnerabilities,
# so a finding that a bump can clear shows on the commit that built
# it, and not only after a release. It writes the SBOM of the staged
# root filesystem and the toolkit with the syft scan that a release
# runs, because the lab's SBOM leaves that scan out, and most findings
# are in the Go modules that only syft lists. Then grype matches the
# SBOM. releases/sbom/vulnerabilities.sh gives the scan, and SARIF
# names the file that CI uploads to code scanning. A finding does not
# fail the target.
SARIF ?= image/dist/vulnerabilities.sarif
vulnerabilities: image cli
	releases/sbom/scan.sh $(LAB_VERSION) image/dist/sbom.cdx.json image/dist/root cli/dist/liken
	releases/sbom/vulnerabilities.sh image/dist/sbom.cdx.json $(SARIF)

# This target serves the release channel to the lab over HTTP. The
# guests reach it at http://10.0.2.2:8017, the source URL that the
# dev cluster's Cluster document declares. This is the lab's
# substitute for the public channel at releases.liken.sh.
serve:
	$(MAKE) -C releases serve

# The website: the front page and the manual, built as static files
# (docs/README.md tells the whole story). The site is not an OS
# artifact, so `all` does not build it and a release does not bundle
# it. It ships on its own path: CI deploys the built tree to GitHub
# Pages when a push touches the docs domain.
docs:
	$(MAKE) -C docs

# `make test` runs every check CI runs, in the same commands, so a
# change that passes here passes there.
test: test-go test-docs

# One run of the tests gives both the race check and the coverage
# profile, because -race with -covermode=atomic does both.
#
# go-test-coverage is a pinned tool dependency (the `tool` directive
# in go.mod), so the gate needs nothing installed beyond the Go
# toolchain. Its thresholds live in .testcoverage.yml, which explains
# how they are chosen. The profile itself is gitignored.

# liken's programs are one Go module (see liken/go.mod). So
# every check is a single invocation of ./.... This covers Go files in
# any domain directory, present or future, without listing them. The
# one exception is docs/, a nested module that exists to keep Hugo's
# dependency graph out of the root go.sum; ./... does not descend into
# it, and test-docs below runs the same checks against that module.
#
# gofmt is not here. It is its own pre-commit hook, because that hook
# rewrites the files it finds with the toolchain's own gofmt, and a
# make target could only report them. vet, staticcheck, and the tidy
# check run both in this target and as pre-commit hooks.
#
# A package with no test file writes no rows to the profile, so the
# gate never counts it: its number is not low, it is missing. This
# lists such packages, and test-go fails on the first one.
UNTESTED_PACKAGES := go list -f '{{if not (or .TestGoFiles .XTestGoFiles)}}{{.ImportPath}}{{end}}' ./...

# init is PID 1 and sits in the boot archive, so every byte it links
# costs every boot. It links no net/http, because nothing in the boot
# speaks HTTP, and nothing of the shared kubernetes module, which brings
# net/http and client-go. It reads the machine and cluster packages,
# which answer the module's metadata type with no import of it
# (api.Meta). The one exception is the module's conditions package,
# which declares the condition type of every status and imports only
# time. This list finds each import that breaks the rule.
INIT_HEAVY := go list -deps ./init | grep -E '^(net/http|github\.com/liken-sh/liken/kubernetes)(/|$$)' | grep -vx 'github\.com/liken-sh/liken/kubernetes/conditions'

# The machine operator runs on every machine, and it never elects a
# leader, so it must not link the packages that only an electing
# operator needs: client-go's leader election, the typed clientset, the
# informer factories, and the shared module's election package. Together
# they add over 13 MB to the binary on every machine. It reads and
# watches through the dynamic client and the shared informer package,
# and this list finds each import that breaks the rule.
MACHINE_OPERATOR_HEAVY := go list -deps ./machine-operator | grep -E '^(k8s\.io/client-go/(kubernetes|informers|tools/leaderelection)|github\.com/liken-sh/liken/kubernetes/election)(/|$$)'

test-go:
	test -z "$$($(UNTESTED_PACKAGES))" || { echo 'packages with no test file:'; $(UNTESTED_PACKAGES); exit 1; }
	test -z "$$($(INIT_HEAVY))" || { echo 'init links net/http or the shared kubernetes module:'; $(INIT_HEAVY); exit 1; }
	test -z "$$($(MACHINE_OPERATOR_HEAVY))" || { echo 'machine-operator links leader election, the typed clientset, or the informer factories:'; $(MACHINE_OPERATOR_HEAVY); exit 1; }
	go mod tidy -diff
	go vet ./...
	go tool staticcheck ./...
	$(MAKE) coverage-profile
	go tool go-test-coverage --config=.testcoverage.yml

# The profile is the one run of the tests, and test-go runs it. A
# release tag runs only the checks that its changes reach, so the
# publish job often has no profile from a check job of its own run.
# releases/publish.sh then takes the profile that the site serves, and
# runs this target only when that profile does not describe the tag.
#
# The cluster operator embeds the flux engine seed, which the flux
# domain renders and no checkout holds. Two tests read the real seed,
# to catch a Flux bump that adds a kind the operator does not map, and
# they skip when it is absent. So the seed is a prerequisite of the
# tests, and CI's go job tests the seed that a release ships.
coverage-profile: seed
	go test -race -covermode=atomic -coverprofile=coverage.out ./...

.PHONY: seed
seed:
	$(MAKE) -C cluster-operator seed/gotk-components.yaml

# The coverage report is the profile as a page: one HTML file that
# names every package's number and colors every line of source. The
# gate above decides whether the tree passes; this target only shows
# what the same profile holds, so `test` does not depend on it and a
# report is never a verdict.
#
# The renderer is a tool dependency of the docs module, beside Hugo
# and crdref, because the report is published with the site. So the
# command runs from docs/, and the paths cross back to the root: the
# profile test-go wrote, and the source tree the profile names.
#
# test-go writes that profile as a side effect, not as a named
# artifact, so this target takes it as it finds it. Run it after any
# `make test`, or after `make coverage-profile`.
coverage-report:
	cd docs && go tool coverage -title liken -label Go \
		-root .. -out ../coverage.html ../coverage.out

test-docs:
# The reference pages are generated and committed, so a checkout
# carries them. make decides that a page is current by comparing file
# times, and a fresh checkout gives each file the time that git wrote
# it. So in CI, make cannot be trusted to rebuild a page, and a change
# to a generator in brand/ can leave a stale page that the site
# publishes. The check runs the generate target with -B, which
# regenerates every page whatever the times say. It fails when the
# result differs from what git has staged, or adds an untracked file,
# as the skills check below does.
	$(MAKE) -C docs -B generate
	git diff --quiet -- docs/content/docs/reference \
		&& test -z "$$(git ls-files --others --exclude-standard -- docs/content/docs/reference)" \
		|| { git status --short -- docs/content/docs/reference; exit 1; }
	$(MAKE) -C docs test
# skills/ is generated from the guides and committed, so a checkout
# carries it. The check regenerates it and fails when the result differs
# from what git has staged, or adds an untracked file, which means a
# guide changed and nobody ran `make -C docs skills`. The comparison is
# with the index, not with the last commit, so a commit that stages a
# guide and its regenerated skill together passes.
	$(MAKE) -C docs skills
	git diff --quiet -- skills && test -z "$$(git ls-files --others --exclude-standard -- skills)" \
		|| { git status --short -- skills; exit 1; }
	$(MAKE) -C docs build

# The pin report covers the whole repository, so it lives in the
# Makefile at the top. This target runs it from here too, because the
# OS holds most of the pins.
versions:
	@$(MAKE) --no-print-directory -C .. versions

# Cleaning includes the dev cluster's disks. If the build removed
# every domain's artifacts but left the machine state behind, the
# next boot would still carry the old cluster's state. That would not
# be a clean boot.
clean:
	$(MAKE) -C docs clean
	$(MAKE) -C releases clean
	$(MAKE) -C dev-cluster clean
	$(MAKE) -C gitops-cluster clean
	$(MAKE) -C kernel clean
	$(MAKE) -C k3s clean
	$(MAKE) -C xtables clean
	$(MAKE) -C ../trust clean
	$(MAKE) -C userland clean
	$(MAKE) -C open-iscsi clean
	$(MAKE) -C systemd-boot clean
	$(MAKE) -C grub clean
	$(MAKE) -C licensing clean
	$(MAKE) -C init clean
	$(MAKE) -C mount clean
	$(MAKE) -C machine-operator clean
	$(MAKE) -C cluster-operator clean
	$(MAKE) -C logs clean
	$(MAKE) -C cli clean
	rm -rf $(IDENTITY_DIR)
	$(MAKE) -C image clean
	rm -rf $(IMAGE_DIR)
	rm -rf $(HW_IMAGE_DIR)
	rm -rf $(EMMC_IMAGE_DIR)

.PHONY: versions all kernel k3s xtables trust userland open-iscsi systemd-boot grub hwdata linux-firmware microcode licensing init mount machine-operator cluster-operator logs cli identity kubeconfig kubeconfig-gitops image run run-once run-gitops smoke-uefi smoke-bios smoke-release smoke-hardware smoke-emmc install install-stick install-gitops storage registry registry-stop release vulnerabilities serve docs test test-go coverage-profile coverage-report test-docs clean
