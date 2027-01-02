package main

// enter.go starts a program for which a flush to the disk does nothing.
//
// The programs flush each file and each commit, which a power cut needs and a
// comparison does not. On a slow disk the flushes are most of the time of a
// run. The kernel's filter of system calls answers fsync and fdatasync with a
// success, so the program itself does not change.

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// The numbers of linux/prctl.h, linux/seccomp.h, and linux/filter.h.
const (
	setNoNewPrivileges = 38
	setFilter          = 22
	modeFilter         = 2
	loadNumber         = 0x20 // BPF_LD | BPF_W | BPF_ABS, at offset 0 of the call
	jumpIfEqual        = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	answer             = 0x06 // BPF_RET | BPF_K
	allow              = 0x7fff0000
	succeed            = 0x00050000 // SECCOMP_RET_ERRNO with the error 0
)

func enter(arguments []string) error {
	// The filter belongs to one thread, and the exec below keeps that thread.
	runtime.LockOSThread()
	filter := []syscall.SockFilter{
		{Code: loadNumber},
		{Code: jumpIfEqual, Jt: 2, K: syscall.SYS_FSYNC},
		{Code: jumpIfEqual, Jt: 1, K: syscall.SYS_FDATASYNC},
		{Code: answer, K: allow},
		{Code: answer, K: succeed},
	}
	program := syscall.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if _, _, err := syscall.RawSyscall6(syscall.SYS_PRCTL, setNoNewPrivileges, 1, 0, 0, 0, 0); err != 0 {
		return fmt.Errorf("forbidding new privileges: %w", err)
	}
	// The kernel reads the filter through this pointer during the call.
	if _, _, err := syscall.RawSyscall6(syscall.SYS_PRCTL, setFilter, modeFilter, uintptr(unsafe.Pointer(&program)), 0, 0, 0); err != 0 {
		return fmt.Errorf("installing the filter of system calls: %w", err)
	}
	return syscall.Exec(arguments[0], arguments, os.Environ())
}
