package sequencer

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// device is the open sequencer. The tests put a router in memory behind
// it.
type device interface {
	ioctl(request uint32, argument unsafe.Pointer) error
	read(buffer []byte) (int, error)
	write(buffer []byte) (int, error)
	close() error
}

// node is the real device, /dev/snd/seq.
type node struct {
	file *os.File
	conn syscall.RawConn
}

func openNode(path string) (*node, error) {
	// A nonblocking descriptor goes to the runtime's poller. So a read
	// waits without holding a thread, and Close ends it.
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	conn, err := file.SyscallConn()
	if err != nil {
		file.Close()
		return nil, err
	}
	return &node{file: file, conn: conn}, nil
}

// ioctl makes the call with every signal blocked on its thread. The end
// of the last subscription to a hardware port waits for the port's bytes
// to go out, in snd_rawmidi_drain_output, and a signal cuts that wait
// short and drops the bytes. A SIGTERM during the operator's shutdown
// would lose the "all notes off" that the shutdown sends.
func (n *node) ioctl(request uint32, argument unsafe.Pointer) error {
	var result error
	err := n.conn.Control(func(fd uintptr) {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		var every, before unix.Sigset_t
		for i := range every.Val {
			every.Val[i] = ^every.Val[i]
		}
		if result = unix.PthreadSigmask(unix.SIG_SETMASK, &every, &before); result != nil {
			return
		}
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, uintptr(request), uintptr(argument))
		if errno != 0 {
			result = errno
		}
		if err := unix.PthreadSigmask(unix.SIG_SETMASK, &before, nil); err != nil && result == nil {
			result = err
		}
	})
	if err != nil {
		return err
	}
	return result
}

func (n *node) read(buffer []byte) (int, error) {
	return n.file.Read(buffer)
}

// write doesn't use the poller. The kernel hands these events over
// during the call, so EAGAIN means that the receiver's queue is full,
// and the poller only knows about the sender's.
func (n *node) write(buffer []byte) (int, error) {
	var written int
	var result error
	err := n.conn.Control(func(fd uintptr) {
		for {
			written, result = unix.Write(int(fd), buffer)
			if result != unix.EINTR {
				return
			}
		}
	})
	if err != nil {
		return 0, err
	}
	return max(written, 0), result
}

func (n *node) close() error {
	return n.file.Close()
}
