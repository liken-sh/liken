package main

// The kernel's log buffer has a readable device, /dev/kmsg. Its
// format is the one format that the kernel relays parse. Each
// read(2) call returns exactly one record:
//
//	priority,sequence,timestamp,flags[,caller];message
//	 SUBSYSTEM=...
//	 DEVICE=...
//
// The priority byte packs two syslog facts: facility<<3 | severity.
// Facility separates the machine's two streams that share this
// buffer. Records that the kernel printed carry facility 0. Records
// that userspace wrote through /dev/kmsg, such as init's own lines,
// carry facility 1. Each relay sends one facility, so the pod that a
// line came from answers "which program wrote this", instead of
// matching strings.
//
// The sequence number is the buffer's own ordering. It counts every
// record, regardless of facility. Gaps within one relay's output are
// therefore normal, because the other facility's records consumed
// those numbers. Actual loss is detectable: a reader that has fallen
// behind a wrapping buffer gets EPIPE from read(2), and the relay
// writes a notice into the stream. The timestamp is microseconds
// since boot, on the kernel's approximately monotonic printk clock.
// This file converts the timestamp to wall time by anchoring it
// against the current clocks.
//
// The device blocks a reader that has caught up until the next
// record arrives, so the read loop is also the follow mechanism;
// there is no polling. A new reader starts at the oldest record the
// buffer still holds. This is what makes a fresh pod replay the boot
// from its start. The device cannot seek to a sequence number, so
// resuming from a cursor means reading from the oldest record and
// skipping records until the reader passes the cursor.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

const kmsgPath = "/dev/kmsg"

// kmsgRecord is one parsed record: the header's facts, plus the
// message line, verbatim. Continuation lines, the SUBSYSTEM=/DEVICE=
// dictionary that some records append, are device metadata, not part
// of the message. This code drops them.
type kmsgRecord struct {
	Facility int
	Severity int
	Seq      uint64
	Stamp    time.Duration // since boot
	Message  string
}

func parseKmsgRecord(raw []byte) (kmsgRecord, error) {
	semi := bytes.IndexByte(raw, ';')
	if semi < 0 {
		return kmsgRecord{}, fmt.Errorf("record %q has no semicolon between its header and its message", raw)
	}
	fields := strings.Split(string(raw[:semi]), ",")
	if len(fields) < 4 {
		return kmsgRecord{}, fmt.Errorf("record header %q has %d fields, want at least 4", raw[:semi], len(fields))
	}
	prio, err := strconv.Atoi(fields[0])
	if err != nil || prio < 0 {
		return kmsgRecord{}, fmt.Errorf("priority in record header %q is not a non-negative integer", raw[:semi])
	}
	seq, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return kmsgRecord{}, fmt.Errorf("sequence in record header %q is not an unsigned integer", raw[:semi])
	}
	us, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || us < 0 {
		return kmsgRecord{}, fmt.Errorf("timestamp in record header %q is not a non-negative integer", raw[:semi])
	}
	message := raw[semi+1:]
	if nl := bytes.IndexByte(message, '\n'); nl >= 0 {
		message = message[:nl]
	}
	return kmsgRecord{
		Facility: prio >> 3,
		Severity: prio & 7,
		Seq:      seq,
		Stamp:    time.Duration(us) * time.Microsecond,
		Message:  string(message),
	}, nil
}

// kmsgCursor is the resume point: the last sequence number this
// relay has read. This is the last number read, not the last number
// sent, so a restart does not scan the other facility's records
// again either.
//
// The stamp is the monotonic timestamp of the last record read, and
// it dates the cursor against the boot that wrote it: a stamp larger
// than the current uptime can only have come from an earlier boot.
type kmsgCursor struct {
	Seq   uint64        `json:"seq"`
	Stamp time.Duration `json:"stamp"`
}

// The uptime and the record stamps come from clocks that sample at
// different moments, so the comparison below carries one second of
// slack rather than demanding exact agreement.
const kmsgClockSlack = time.Second

// earlierBoot reports whether the cursor was written by a boot
// before this one. The kernel restarts kmsg sequence numbers at zero
// on every boot, so a cursor that survives a reboot names records
// this kernel never printed, and comparing sequences would silently
// drop the whole new boot's log until the numbers caught up. The
// buffer's records cannot settle it either, because a resumed reader
// starts at the oldest surviving record, whose stamp is legitimately
// far below the cursor's. The uptime can: no record of this boot can
// carry a stamp beyond the time this boot has been running, so a
// cursor stamped past it is from an earlier boot.
func (c kmsgCursor) earlierBoot(uptime time.Duration) bool {
	return c.Stamp > uptime+kmsgClockSlack
}

// kmsgRelay follows one facility of the kernel buffer. The read
// function reads from /dev/kmsg in production, and from a scripted
// fixture in tests. anchor reports the wall-clock moment of boot,
// based on how the clocks currently stand.
type kmsgRelay struct {
	read      func([]byte) (int, error)
	facility  int
	out       *envelopeWriter
	cursorDir string
	anchor    func() time.Time
	now       func() time.Time
}

func (r *kmsgRelay) run() error {
	var cur kmsgCursor
	resuming := loadCursor(r.cursorDir, &cur)
	// A cursor from an earlier boot is discarded, with a notice, so
	// this boot relays from its first record instead of losing its
	// log to the old boot's sequence numbers (earlierBoot above).
	if resuming && cur.earlierBoot(r.now().Sub(r.anchor())) {
		_ = r.out.notice(r.now(), "info", cur.Seq, &r.facility,
			fmt.Sprintf("the cursor has sequence %d from an earlier boot, so the relay starts at the first record of this boot", cur.Seq))
		cur = kmsgCursor{}
		resuming = false
	}
	if resuming {
		_ = r.out.notice(r.now(), "info", cur.Seq, &r.facility,
			fmt.Sprintf("resuming after sequence %d", cur.Seq))
	}

	var lastCheckpoint time.Time
	// first marks the first record parsed after a resume. This is
	// the only moment when a jump past the cursor reveals expired
	// records.
	first := true
	buf := make([]byte, 8192)
	for {
		n, err := r.read(buf)
		if err != nil {
			// EPIPE is the kernel's overrun signal: the buffer
			// wrapped past this reader's position. The kernel has
			// already moved the read position to the oldest
			// surviving record, so the only job here is to record
			// that a gap happened.
			if errors.Is(err, syscall.EPIPE) {
				_ = r.out.notice(r.now(), "warning", cur.Seq, &r.facility,
					"records were lost to a ring buffer overrun")
				continue
			}
			return err
		}
		rec, err := parseKmsgRecord(buf[:n])
		if err != nil {
			_ = r.out.notice(r.now(), "warning", cur.Seq, &r.facility,
				"discarded a record that does not parse: "+err.Error())
			continue
		}

		if resuming {
			// The buffer may have discarded records past the cursor
			// while the relay was down. This is the same kind of
			// loss as an overrun, and gets the same notice.
			if first && rec.Seq > cur.Seq+1 {
				_ = r.out.notice(r.now(), "warning", cur.Seq, &r.facility,
					"records expired while the relay was down")
			}
			first = false
			if rec.Seq <= cur.Seq {
				continue
			}
			resuming = false
		}

		cur.Seq, cur.Stamp = rec.Seq, rec.Stamp
		if rec.Facility == r.facility {
			if err := r.out.emit(envelope{
				Time:     r.anchor().Add(rec.Stamp).UTC().Format(time.RFC3339Nano),
				Severity: machine.SeverityNames[rec.Severity],
				Facility: &r.facility,
				Seq:      rec.Seq,
				Message:  rec.Message,
			}); err != nil {
				return err
			}
		}

		if now := r.now(); now.Sub(lastCheckpoint) >= checkpointInterval {
			lastCheckpoint = now
			if err := saveCursor(r.cursorDir, cur); err != nil {
				return err
			}
		}
	}
}

// wallAnchor computes the wall-clock time of boot from the current
// clocks: CLOCK_REALTIME minus CLOCK_MONOTONIC. A record's wall time
// is then anchor plus its since-boot stamp. This file samples the
// clocks for every record. The two reads are vDSO calls, so they
// cost almost nothing. Sampling on every record means the conversion
// always uses the clock as it stands now. Because of this, records
// that are read after init's one clock step land on the corrected
// timeline, even those from before it: the step moved CLOCK_REALTIME,
// and the stamps stay monotonic. When the network comes up late, the
// step can come while this relay runs, and the records that it has
// already sent keep the earlier timeline.
func wallAnchor() time.Time {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		// Without the monotonic clock, which cannot really happen on
		// Linux, record times fall back to relay time.
		return time.Now()
	}
	return time.Now().Add(-(time.Duration(ts.Sec)*time.Second + time.Duration(ts.Nsec)))
}

// relayKmsg follows /dev/kmsg, and sends one facility. Opening the
// device requires real privilege. The kernel demands CAP_SYSLOG,
// because CONFIG_SECURITY_DMESG_RESTRICT is set, and the container
// runtime's devices cgroup separately controls the open call. This
// is why the two kmsg containers run privileged (see
// logs/manifests/logs.yaml for that explanation).
func relayKmsg(facility int) error {
	f, err := os.Open(kmsgPath)
	if err != nil {
		return err
	}
	defer f.Close()
	relay := &kmsgRelay{
		read:      f.Read,
		facility:  facility,
		out:       newEnvelopeWriter(os.Stdout),
		cursorDir: cursorDir,
		anchor:    wallAnchor,
		now:       time.Now,
	}
	return relay.run()
}
