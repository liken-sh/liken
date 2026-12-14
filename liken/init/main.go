// liken is the first and only program that the kernel starts. The
// kernel unpacks the initramfs into an in-memory root filesystem and
// runs this program as process ID 1, because the kernel command line
// has rdinit=/liken. The program starts with a bare environment, any
// boot parameters the kernel did not recognize as arguments, no other
// processes, and almost no filesystem, so it sets up everything else
// itself.
//
// The kernel treats PID 1 differently from every other process, and
// that shapes this program:
//
//   - If PID 1 exits, the kernel panics.
//
//   - The kernel re-parents every orphaned process to PID 1, which
//     must reap its exit status. Otherwise the process stays in the
//     process table as a zombie.
//
//   - The kernel delivers a signal to PID 1 only when PID 1 has
//     installed a handler for it. SIGKILL cannot have a handler, so a
//     stray kill -9 cannot kill init and panic the machine.
//
// liken is not a service manager. It sets up the minimum environment
// that k3s needs, starts k3s, and keeps it running, and Kubernetes
// manages every other service. The few loops that k3s depends on run
// in init as goroutines, which the code calls the machine plane.
// components.go gives the rule for what runs in the machine plane and
// what runs in the cluster. An uninstalled image without k3s runs a
// self-test: mount the essential filesystems, read the Machine
// manifest, join the network, check the connection with a DNS lookup,
// and power off.
package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

func main() {
	// The kernel opened /dev/console as file descriptors 0, 1, and 2
	// before it started init. With console=ttyS0 on the kernel command
	// line, that is the serial port.
	fmt.Println("liken: hello from userspace")

	// The panic fault runs before init mounts anything, so the recovery
	// that fault.go describes involves only the kernel and the firmware.
	if fault == "panic" {
		panic("liken: fault injection: this release panics at startup")
	}

	// Run as any other process, for example from a shell on a
	// development machine, the code below would mount filesystems over
	// the host's system paths.
	if os.Getpid() != 1 {
		fmt.Fprintln(os.Stderr, "liken must run as PID 1 and this process is not PID 1, so it did not start")
		os.Exit(1)
	}

	// maybeSwitchRoot replaces the initramfs root with a real root
	// filesystem before any mount or child process exists. When it
	// switches, it executes init again from the new root and main starts
	// over, so the console shows the hello line twice (switchroot.go).
	if err := maybeSwitchRoot(); err != nil {
		stopOnRootFailure(err)
	}

	mountEssentials()

	// Once /proc and /dev are mounted, init writes its output to
	// /dev/kmsg (console.go). main replaces os.Stdout and os.Stderr
	// here, while no other goroutine uses them.
	redirectToKmsg()

	// The reaper starts before any child process exists, so no exit
	// status is missed. Nothing above this line forks.
	plane.start("the reaper", reap)

	// efivarfs holds the firmware's boot entries and boot order, on a
	// machine with UEFI firmware. The world report and the facts tree
	// both read it (efi.go).
	mountEFIVars()

	// loadModules loads the OS's own list of kernel modules. It runs
	// before settleStorage because the system slots are FAT32, and
	// mounting vfat needs the nls_iso8859-1 character table, which
	// Ubuntu's kernel config builds as a module. The rest of the list is
	// for k3s. The modules that the manifest declares load later, in a
	// second pass, because settleStorage chooses the manifest.
	loadModules()

	path := chooseBootPath()
	settled, err := prepareBoot(path, cluster.ClusterManifestPath, machine.MachineManifestDir)
	if err != nil {
		if path == ordinaryBoot {
			recoverEarlyTrial(err)
		}
		failBoot(err)
	}
	switch path {
	case reportBoot:
		runHardwareReport()
	case installBoot:
		runInstaller(settled.choice.m.Metadata.Name, settled.storage)
	case ordinaryBoot:
		if host := prepareHost(settled); host != nil {
			host.supervise()
		}
	}
}

// powerOff makes every disk read-only, which records that the machine
// stopped cleanly (quiesce.go), flushes the logs and the disks, and
// powers the machine off. The installer calls it with the slots that
// it wrote still mounted. PID 1 must not exit, so this is the only
// way for init to stop.
func powerOff() {
	stopSupplicants()
	quiesceDisks()
	syncLogs()
	unix.Sync()
	if err := unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF); err != nil {
		fmt.Fprintf(os.Stderr, "liken: powering off: %v\n", err)
	}
}

// failBoot prints the error and the reason for the power-off, and
// powers the machine off. Each step of the boot returns what it could
// not do, and main decides which failures stop the boot:
//
//   - identity: the machine cannot tell which manifest, or which
//     role, is its own. A guess could join the wrong cluster, start a
//     second control plane, or claim another machine's disks.
//   - storage: a declared storage role cannot be satisfied, and a
//     machine declared to have persistent state must not start with
//     its state in memory.
//
// A machine that is off can be fixed and booted again. A machine that
// runs with the wrong configuration can do damage that a reboot does
// not undo.
func failBoot(err error) {
	rationale := "storage: a declared storage role cannot be satisfied, and a machine declared to have persistent state must not start with its state in memory. Powering off"
	if errors.Is(err, errLegacyInstall) {
		rationale = "Powering off"
	} else if errors.Is(err, errIdentity) {
		rationale = "identity: one image boots many machines, and a machine that cannot tell which configuration is its own must not guess. Powering off"
	}
	fmt.Fprintf(os.Stderr, "liken: %v\n", err)
	fmt.Fprintf(os.Stderr, "liken: %s\n", rationale)
	// Nothing records the console of a boot that never started k3s, so
	// the reason is also written to machineState for the next boot to
	// report (failstop.go).
	recordFailStop(machine.MachineStateDir, err.Error(), time.Now().UTC())
	// On an install boot, holdInstallerConsole shows the disks and, when
	// a person chose this boot from the menu, waits for them
	// (attended.go). An install that nobody chose powers off without a
	// prompt.
	if installing() {
		holdInstallerConsole("liken: press Enter to power off", true)
	}
	powerOff()
	// powerOff returns only when the power-off failed. PID 1 must not
	// exit, so the machine stays up for a person to investigate.
	for {
		time.Sleep(time.Hour)
	}
}
