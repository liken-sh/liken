package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// qmp sends commands to the monitor of a QEMU guest, one after the other, and
// stops at the first one that fails.
func qmp(socket string, commands []string) error {
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}
	return converse(conn, commands)
}

func converse(conn io.ReadWriter, commands []string) error {
	answers := json.NewDecoder(conn)
	var greeting struct{ QMP json.RawMessage }
	if err := answers.Decode(&greeting); err != nil || greeting.QMP == nil {
		return errors.Join(errors.New("no greeting of QMP"), err)
	}
	for _, command := range append([]string{`{"execute":"qmp_capabilities"}`}, commands...) {
		if _, err := io.WriteString(conn, command+"\n"); err != nil {
			return err
		}
		for {
			var answer struct {
				Event  string
				Return json.RawMessage
				Error  json.RawMessage
			}
			if err := answers.Decode(&answer); err != nil {
				return err
			}
			if answer.Event != "" {
				continue // It can come at any time.
			}
			if answer.Return == nil {
				return fmt.Errorf("%s: %s", command, answer.Error)
			}
			break
		}
	}
	return nil
}
