package main

// container.go runs one container of a Job: the program in a root directory
// that looks like the image, with the volumes of the container at their paths.
//
// The root is a chroot and not a container of a runtime, so a comparison needs
// root and nothing else, and it also runs in a pod or a CI job. Nothing is
// mounted. A volume is a directory that the comparison moves to the path of
// its mount, so a program could write to a volume that the real pod mounts
// read-only. The comparison of the trees finds such a write.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/liken-sh/liken/library-operator/comparison/clock"
)

// The path where the operator puts the program in a container.
const programPath = "/library-operator-pod"

// program is one of the two that the comparison runs.
type program struct {
	Name      string
	Path      string
	Candidate bool
	// The library that fixes the clock of a program that uses the C library,
	// and nothing for a Go program, which clock.Overlay builds with its clock.
	Preload string
}

// sandbox is the root directory of one side of the comparison, and the
// volumes that are at no path now.
type sandbox struct {
	dir      string // holds root/ and claims/
	programs map[string]string
}

func (s *sandbox) root() string             { return filepath.Join(s.dir, "root") }
func (s *sandbox) at(path string) string    { return filepath.Join(s.root(), path) }
func (s *sandbox) claim(name string) string { return filepath.Join(s.dir, "claims", name) }
func (s *sandbox) toolCalls() string        { return s.at("/comparison/calls") }
func (s *sandbox) catalogDirectory() string { return s.at("/var/lib/library-catalog") }

// The volumes that move, because a Job of franchises has another one at the
// same path. The others stay at their one path.
var movingVolumes = map[string]string{"library": "media", "art": "art"}

// newSandbox makes the files of the image that the programs need.
func newSandbox(dir, hosts string, authority []byte) (*sandbox, error) {
	s := &sandbox{dir: dir, programs: map[string]string{}}
	for _, path := range []string{"/etc/ssl/certs", "/dev", "/bin", "/tmp", "/comparison", "/phases", "/var/lib/library-catalog",
		"/var/cache/liken/datasets", "/var/cache/liken/wikidata", "/var/cache/titles-place"} {
		if err := os.MkdirAll(s.at(path), 0o755); err != nil {
			return nil, err
		}
	}
	for _, claim := range []string{"media", "art"} {
		if err := os.MkdirAll(s.claim(claim), 0o755); err != nil {
			return nil, err
		}
	}
	for path, data := range map[string][]byte{
		"/etc/hosts": []byte(hosts), "/etc/ssl/certs/ca-certificates.crt": authority,
		"/etc/nsswitch.conf": []byte("hosts: files\n"), "/etc/resolv.conf": []byte("nameserver 127.0.0.1\noptions attempts:1 timeout:1\n"),
		"/etc/passwd": []byte("root:x:0:0:root:/:/none\n"),
	} {
		if err := os.WriteFile(s.at(path), data, 0o644); err != nil {
			return nil, err
		}
	}
	if err := os.Chmod(s.at("/tmp"), 0o1777); err != nil {
		return nil, err
	}
	// A program gives /dev/null to the tools that it runs. An empty file does
	// the same for a reader, and needs no permission to make a device.
	if err := os.WriteFile(s.at("/dev/null"), nil, 0o666); err != nil {
		return nil, err
	}
	// The Makefile builds the tool beside this program.
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	stand := filepath.Join(filepath.Dir(self), "tool")
	for _, tool := range []string{"/bin/ffprobe", "/bin/ffmpeg", "/titles", "/comparison/enter"} {
		if err := copyFile(stand, s.at(tool), 0o755); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// copyFile copies a file, which can be a program. Another goroutine that
// starts a program meanwhile would give its child the open file for a moment,
// and the kernel refuses to run a program that somebody has open for writing
// ("text file busy"). So nothing starts until the file is closed.
func copyFile(from, to string, mode os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// install puts a program in the root, with the libraries that it links, and
// returns its path there.
func (s *sandbox) install(p program) (string, error) {
	if path, held := s.programs[p.Name]; held {
		return path, nil
	}
	path := "/comparison/" + strings.ReplaceAll(p.Name, " ", "-")
	if err := copyFile(p.Path, s.at(path), 0o755); err != nil {
		return "", err
	}
	if p.Preload != "" {
		out, err := exec.Command("ldd", p.Path, p.Preload).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%s is a static program, so its clock can't be fixed. Build it without crt-static: %s", p.Path, out)
		}
		for _, library := range regexp.MustCompile(`(/\S+\.so[\d.]*) \(0x`).FindAllStringSubmatch(string(out), -1) {
			if err := copyFile(library[1], s.at(library[1]), 0o755); err != nil {
				return "", err
			}
		}
		if err := copyFile(p.Preload, s.at("/comparison/clock.so"), 0o755); err != nil {
			return "", err
		}
	}
	s.programs[p.Name] = path
	return path, nil
}

// The moment that every run has as its time.
var runClock = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

// ended is how one container ended, and what it used.
type ended struct {
	Code   int
	Output string
	CPU    time.Duration
	Took   time.Duration
	Peak   int64 // the largest resident memory of the program, in bytes
}

// run runs one container to its end. finished, where it is set, returns when
// the container has done all it does, and the program then gets SIGTERM.
func (s *sandbox) run(ctx context.Context, c container, p program, speed int, finished func(context.Context)) (ended, error) {
	path, err := s.install(p)
	if err != nil {
		return ended{}, err
	}
	restore, err := s.place(c)
	if err != nil {
		return ended{}, err
	}
	defer restore()

	cmd := exec.CommandContext(ctx, "/comparison/enter", append([]string{path}, c.Command[1:]...)...)
	cmd.Err = nil // The path is in the root of the program, not in ours.
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Chroot: s.root(), Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOSTNAME=comparison-" + c.Name,
		clock.WallVariable + "=" + strconv.FormatInt(runClock.UnixNano(), 10), clock.SpeedVariable + "=" + strconv.Itoa(speed)}
	if p.Preload != "" {
		cmd.Env = append(cmd.Env, "LD_PRELOAD=/comparison/clock.so")
	}
	var names []string
	for name := range c.Env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cmd.Env = append(cmd.Env, name+"="+c.Env[name])
	}
	var output lockedBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }

	var terminate func(*os.Process)
	if finished != nil {
		waiting, stop := context.WithCancel(ctx)
		defer stop()
		terminate = func(running *os.Process) {
			finished(waiting)
			if waiting.Err() == nil {
				_ = running.Signal(syscall.SIGTERM)
			}
		}
	}
	result, err := measure(cmd, terminate)
	if err != nil {
		return result, fmt.Errorf("running %s: %w", c.Name, err)
	}
	result.Output = output.String()
	return result, ctx.Err()
}

// measure runs a program to its end, and runs beside it with its process
// where one is given. A program that ends with an error code has ended.
func measure(cmd *exec.Cmd, beside func(*os.Process)) (ended, error) {
	began := time.Now()
	if err := cmd.Start(); err != nil {
		return ended{}, err
	}
	over := make(chan struct{})
	var watching sync.WaitGroup
	var peak int64
	watching.Go(func() { peak = watchMemory(cmd.Process.Pid, over) })
	if beside != nil {
		go beside(cmd.Process)
	}
	err := cmd.Wait()
	close(over)
	watching.Wait()
	result := ended{Code: cmd.ProcessState.ExitCode(), Took: time.Since(began), Peak: peak, CPU: cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return result, nil
	}
	return result, err
}

// place moves the volumes of a container to their paths, and returns what
// moves them back.
func (s *sandbox) place(c container) (func(), error) {
	var moved [][2]string
	restore := func() {
		for _, pair := range moved {
			_ = os.Rename(pair[1], pair[0])
		}
	}
	for _, mount := range c.Mounts {
		claim, moves := movingVolumes[mount.Name]
		if !moves {
			continue
		}
		pair := [2]string{s.claim(claim), s.at(mount.Path)}
		if err := os.Rename(pair[0], pair[1]); err != nil {
			restore()
			return nil, err
		}
		moved = append(moved, pair)
	}
	return restore, nil
}

// watchMemory reads the peak of the program until it ends. The peak that
// wait4 gives is no use here: it starts with the memory of the process that
// started the program.
func watchMemory(pid int, over <-chan struct{}) int64 {
	var peak int64
	every := time.NewTicker(5 * time.Millisecond)
	defer every.Stop()
	for {
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if at := bytes.Index(data, []byte("VmHWM:")); at >= 0 {
			var kilobytes int64
			_, _ = fmt.Sscanf(string(data[at:]), "VmHWM: %d kB", &kilobytes)
			peak = max(peak, kilobytes*1024)
		}
		select {
		case <-over:
			return peak
		case <-every.C:
		}
	}
}

type lockedBuffer struct {
	mu   sync.Mutex
	held bytes.Buffer
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.held.Write(data)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.held.String()
}
