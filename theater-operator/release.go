package main

import (
	"errors"
	"strings"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// Withdrawing a ready source can send CEC Inactive Source and switch
// the TV away from a picture that survived a change of leader.
func (r room) samePicture() bool {
	b := r.Status.Binding
	p := r.control.Status.Player
	if r.tv.Name == "" || r.Status.ObservedGeneration != r.Generation || b.Session == "" || b.Session == p.Session || p.dark() {
		return false
	}
	b.Session = p.Session
	visible := r.visible()
	previous := r.tv.Status.Sources[r.display.Name]
	return b == r.binding() && (previous.includes(visible.Claim) || previous.includes(visible.AlternateClaim))
}

func (o *operator) release(s cluster, r room, volume *volumeSender, keepSource bool) error {
	// A volume command may still be on its way. Wait for it, so that the
	// read below finds it.
	volume.settle()
	b := r.Status.Binding
	c := s.controls[r.Namespace+"/"+b.Control.Name]
	tv := s.televisions[b.Television.Name]
	a := s.receivers[b.Receiver.Name]
	var err error
	if p := c.Status.Provider; c.UID == b.Control.UID && p != nil && p.Session == b.Session && p.Lease.Name == o.lease.Name && p.Lease.Namespace == o.lease.Namespace {
		// Applying an empty status relinquishes only our atomic provider
		// block. Media's player block has a different field manager.
		err = o.patch("playercontrols", c.Metadata, "/status", fields{"status": fields{}})
	}
	if a.UID == b.Receiver.UID {
		err = errors.Join(err, o.cancelReceiver(r, a.Metadata))
	}
	if tv.UID != "" && tv.UID == b.Television.UID {
		status := r.cancel(tv.Status.Device, "power", "show")
		if _, ok := tv.Status.Sources[b.Display.Name]; ok && !keepSource {
			status["sources"] = fields{b.Display.Name: nil}
		}
		err = errors.Join(err, o.device("televisions", tv.Metadata, status))
	}
	return err
}

// cancelReceiver reads the Receiver again, because the last volume
// command can be newer than the pass's copy. A command left behind could
// change the volume after someone else takes over.
func (o *operator) cancelReceiver(r room, m Metadata) error {
	c := o.watches["receivers"]
	latest, err := memo.ReadFresh[receiver](o.client, c.versions, m.key(), c.path(m.key()))
	if errors.Is(err, apiclient.ErrNotFound) || err == nil && latest.UID != m.UID {
		return nil
	}
	if err != nil {
		return err
	}
	return o.device("receivers", latest.Metadata, r.cancel(latest.Status.Device, "route", "volume"))
}

func (r room) cancel(d Device, kinds ...string) fields {
	status := fields{}
	for _, kind := range kinds {
		if strings.HasPrefix(d.Commands[kind].ID, r.UID+"/") {
			putCommand(status, kind, nil)
		}
	}
	return status
}

func putCommand(status fields, kind string, cmd any) {
	if status["commands"] == nil {
		status["commands"] = fields{}
	}
	status["commands"].(fields)[kind] = cmd
}

func (o *operator) device(kind string, m Metadata, status fields) error {
	if len(status) == 0 {
		return nil
	}
	return o.patch(kind, m, "/status", fields{"status": status})
}
