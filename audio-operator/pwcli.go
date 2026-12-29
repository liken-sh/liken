package main

// Each write of a PipeWire parameter runs pw-cli set-param once, and each
// command to a node runs pw-cli send-command once, as the graph read in
// pipewire.go runs pw-dump once. A process for each write needs no
// PipeWire client library and keeps no connection open.

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// pwCLITimeout limits one pw-cli run, because a PipeWire that accepts
// the connection and never replies would block it forever.
// pwDumpTimeout limits pw-dump for the same reason.
const pwCLITimeout = 10 * time.Second

// setParam writes the parameter param, such as Props or Route, of the
// PipeWire object with the id object. pod is a SPA POD object in
// pw-cli's input syntax, with each enum value given as its integer id,
// as in { bluetoothAudioCodec: 1 }.
func setParam(ctx context.Context, object int, param, pod string) error {
	ctx, cancel := context.WithTimeout(ctx, pwCLITimeout)
	defer cancel()

	command := exec.CommandContext(ctx, "pw-cli", "set-param", strconv.Itoa(object), param, pod)
	command.WaitDelay = time.Second
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("running pw-cli set-param %d %s %s: %w: %s",
			object, param, pod, err, strings.TrimSpace(string(output)))
	}
	return nil
}

// suspendNode sends the command Suspend to the node with the id object,
// which closes the node's PCM device. PipeWire opens the device again
// when a stream is linked to the node.
//
// pw-cli exits 0 when PipeWire has no object with the id, and reports
// that only in its output, on a line that starts with "Error:".
func suspendNode(ctx context.Context, object int) error {
	ctx, cancel := context.WithTimeout(ctx, pwCLITimeout)
	defer cancel()

	command := exec.CommandContext(ctx, "pw-cli", "send-command", strconv.Itoa(object), "Suspend", "{}")
	command.WaitDelay = time.Second
	raw, err := command.CombinedOutput()
	output := strings.TrimSpace(string(raw))
	if err != nil {
		return fmt.Errorf("running pw-cli send-command %d Suspend: %w: %s", object, err, output)
	}
	if strings.HasPrefix(output, "Error:") || strings.Contains(output, "\nError:") {
		return fmt.Errorf("running pw-cli send-command %d Suspend: %s", object, output)
	}
	return nil
}
