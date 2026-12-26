package main

import (
	"reflect"
	"time"
)

// A newer command replaces an unsent choice. A command is never a
// setting to restore after the musician turns the dial.
type selectionRequest struct {
	cmd        selectCommand
	mode       string
	sound      soundChoice
	writes     [][]byte
	expires    time.Time
	sent       bool
	confirming bool
	partRead   bool
}

func (u *instrument) takeCommand() {
	cmd := u.item.Status.Commands.Select
	if r := u.command; r != nil && !reflect.DeepEqual(cmd, &r.cmd) {
		// Drop any remaining writes. Even a mode change alone can
		// invalidate the cache. Finish reading it back before deciding
		// whether the replacement would change the sound.
		if r.sent && !u.blind() {
			r.writes = nil
			return
		}
		u.command = nil
	}
	if cmd == nil || cmd.ID == u.lastID {
		return
	}
	u.command, u.result = nil, nil
	u.lastID = cmd.ID
	if last := u.item.Status.Results.Select; last != nil && last.ID == cmd.ID {
		return
	}
	r := &selectionRequest{cmd: *cmd, mode: "Performance"}
	u.command = r
	at, err := time.Parse(time.RFC3339Nano, cmd.At)
	if err != nil || cmd.ID == "" || (cmd.Patch == nil) == (cmd.Performance == nil) || cmd.Performance != nil && cmd.Part != 0 {
		u.finish("Rejected", "InvalidCommand")
		return
	}
	r.expires = at.Add(5 * time.Second)
	if time.Now().Before(at) || !time.Now().Before(r.expires) {
		u.finish("Rejected", "Expired")
		return
	}
	if u.reason != reasonNoReturnPort && (u.reason != reasonAnswered || !u.cache.Ready() || u.state.Mode == "GM") {
		u.finish("Rejected", "Unreachable")
		return
	}
	if cmd.Performance != nil {
		r.sound = *cmd.Performance
	} else {
		r.sound = *cmd.Patch
		if cmd.Part == 0 {
			r.mode = "Patch"
		}
	}
	r.writes, err = u.cache.Select(r.mode, cmd.Part, r.sound.Group, r.sound.Number)
	if err != nil {
		u.finish("Rejected", "InvalidSelection")
	} else if len(r.writes) == 0 {
		u.finish("Unchanged", "AlreadySet")
	}
}

// Keep the whole request through status conflicts. A client may
// accidentally reuse an ID for a different sound.
type selectionAnswer struct {
	cmd    selectCommand
	result selectResult
}

func (u *instrument) finish(result, reason string) {
	u.result = &selectionAnswer{
		cmd:    u.command.cmd,
		result: selectResult{ID: u.command.cmd.ID, Result: result, Reason: reason},
	}
	u.command = nil
	if result != "Confirmed" || u.cache.Ready() {
		u.publish = time.Now()
	}
}

// Check expiry again before each write. A Performance takes time to
// load, and another command may arrive during the pause.
func (u *instrument) selectSound(b *instruments) {
	r := u.command
	if len(r.writes) == 0 {
		r.confirming = true
		part := 0
		if r.partRead {
			part = r.cmd.Part
		}
		u.request(b, u.cache.Check(part))
		return
	}
	if !time.Now().Before(r.expires) {
		u.finish("Rejected", "Expired")
		if r.sent && !u.blind() {
			u.restart()
		}
		return
	}
	if err := b.router.SendSysEx(u.in, r.writes[0]); err != nil {
		b.report(err.Error())
		u.finish("Failed", "DriverError")
		if r.sent && !u.blind() {
			u.restart()
		}
		return
	}
	r.sent = true
	r.writes = r.writes[1:]
	gap := packetGap
	if r.mode == "Performance" && (len(r.writes) > 0 || r.cmd.Part == 0) {
		gap = loadPerformance
	}
	u.cable.pause(gap)
	if u.blind() && len(r.writes) == 0 {
		u.finish("Sent", "CommandSent")
	}
}

func (u *instrument) confirm() {
	r := u.command
	if r == nil || !r.confirming {
		return
	}
	if r.cmd.Part != 0 && !r.partRead {
		r.partRead = true
		return
	}
	if u.cache.Matches(r.mode, r.cmd.Part, r.sound.Group, r.sound.Number) {
		u.finish("Confirmed", "SelectionConfirmed")
	} else {
		u.finish("Failed", "NotConfirmed")
	}
}
