package main

// The CDI (Container Device Interface) files, which tell the container
// runtime what a claim gives a container: the raw MIDI node of each of
// its cables, and the environment variable that names it.
//
// A file is also the operator's record of a claim. A pod keeps playing
// while the operator restarts, so the new operator reads here which claim
// has which cable. Every driver on the machine has its files in this
// directory, and this one reads and deletes only its own.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	cdiPath   = "/var/run/cdi"
	cdiKind   = domain + "/port"
	cdiPrefix = domain + "-"
	cdiSuffix = ".json"

	// holdAnnotation has the hold of a device as JSON. The runtime refuses
	// a file with a field that isn't in the CDI schema, and an annotation
	// is in it.
	holdAnnotation = domain + "/hold"
)

type cdiSpec struct {
	Version string      `json:"cdiVersion"`
	Kind    string      `json:"kind"`
	Devices []cdiDevice `json:"devices"`
}

type cdiDevice struct {
	Name           string            `json:"name"`
	Annotations    map[string]string `json:"annotations,omitempty"`
	ContainerEdits cdiEdits          `json:"containerEdits"`
}

type cdiEdits struct {
	Env         []string        `json:"env,omitempty"`
	DeviceNodes []cdiDeviceNode `json:"deviceNodes,omitempty"`
}

type cdiDeviceNode struct {
	Path string `json:"path"`

	// FileMode is the mode of the node in the container. Without it, the
	// runtime copies the machine's, 0600, and only the owner can open it.
	FileMode int `json:"fileMode,omitempty"`
}

// everybody lets each user of a container open a node. Nobody outside of
// the container sees its node.
const everybody = 0o666

func cdiFile(directory, claim string) string {
	return filepath.Join(directory, cdiPrefix+claim+cdiSuffix)
}

// cdiName is the name of one device of a claim. A claim can have the same
// port twice, so the name has the place in the claim and not the port.
func cdiName(claim string, index int) string { return fmt.Sprintf("%s-%d", claim, index+1) }

// cdiDevices returns what each hold gives a container.
//
// A request that got several devices has a variable for each one,
// MIDI_DEVICE_<REQUEST>_1 and so on, in the order of the allocation, and
// MIDI_DEVICE_<REQUEST> is the first. A request that got one device has
// both too, so a program that asks for all of them needs no other case.
func cdiDevices(claim string, holds []hold) ([]cdiDevice, error) {
	var devices []cdiDevice
	count := map[string]int{}
	// The program of a Sequencer runs as the user of its image. The runtime
	// makes a node belong to securityContext.runAsUser, and never to that
	// one. Its container names every request of the claim, so each node is
	// in the file once. In another claim, a container can name one request
	// alone, and each device needs its nodes.
	ofSequencer := slices.ContainsFunc(holds, func(h hold) bool { return h.Sequencer != "" })
	listed := map[string]bool{}
	for index, h := range holds {
		record, err := json.Marshal(h)
		if err != nil {
			return nil, err
		}
		variable, node := deviceVariable(h.Request), h.Cable.node()
		count[variable]++
		env := []string{fmt.Sprintf("%s_%d=%s", variable, count[variable], node)}
		if count[variable] == 1 {
			env = append(env, variable+"="+node)
		}
		// alsa-lib opens the control node of a card before it opens a
		// device of the card.
		nodes := []cdiDeviceNode{{Path: node}, {Path: h.Cable.control()}}
		if ofSequencer {
			nodes = slices.DeleteFunc(nodes, func(each cdiDeviceNode) bool { return listed[each.Path] })
			for i := range nodes {
				listed[nodes[i].Path], nodes[i].FileMode = true, everybody
			}
		}
		devices = append(devices, cdiDevice{
			Name:        cdiName(claim, index),
			Annotations: map[string]string{holdAnnotation: string(record)},
			ContainerEdits: cdiEdits{
				Env:         env,
				DeviceNodes: nodes,
			},
		})
	}
	return devices, nil
}

// deviceVariable names the variable of a request. The result of a request
// with alternatives is named <request>/<alternative>. The variable has
// only the request, because the program can't know which one it got.
func deviceVariable(request string) string {
	request, _, _ = strings.Cut(request, "/")
	return "MIDI_DEVICE_" + strings.Map(func(r rune) rune {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return '_'
		}
		return r
	}, strings.ToUpper(request))
}

// writeHolds writes a claim's file. It renames a finished file into
// place, because the runtime can read the directory at any time.
func writeHolds(directory, claim string, holds []hold) error {
	devices, err := cdiDevices(claim, holds)
	if err != nil {
		return err
	}
	body, err := json.Marshal(cdiSpec{Version: "0.6.0", Kind: cdiKind, Devices: devices})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	path := cdiFile(directory, claim)
	if err := os.WriteFile(path+".tmp", body, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func removeHolds(directory, claim string) error {
	err := os.Remove(cdiFile(directory, claim))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// readHolds reads the holds of every claim. A file that can't be read is
// an error, because without it the operator would cut off a pod that is
// playing.
func readHolds(directory string) (map[string][]hold, error) {
	paths, err := filepath.Glob(cdiFile(directory, "*"))
	if err != nil {
		return nil, err
	}
	claims := map[string][]hold{}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading what a claim has: %w", err)
		}
		var spec cdiSpec
		if err := json.Unmarshal(body, &spec); err != nil {
			return nil, fmt.Errorf("reading what a claim has from %s: %w", path, err)
		}
		claim := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), cdiPrefix), cdiSuffix)
		for _, device := range spec.Devices {
			var h hold
			if err := json.Unmarshal([]byte(device.Annotations[holdAnnotation]), &h); err != nil {
				return nil, fmt.Errorf("reading what a claim has from %s: %w", path, err)
			}
			claims[claim] = append(claims[claim], h)
		}
	}
	return claims, nil
}
