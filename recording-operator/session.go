package main

// The session file, which tells the recorder what to record and the
// archive what to write to session.yaml. recorder/README.md documents it,
// and recorder/testdata/session.json is an example. The recorder refuses
// a field that it doesn't know, so a new field here needs a recorder that
// has it.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

type sessionFile struct {
	UID       string             `json:"uid"`
	Name      string             `json:"name"`
	Studio    string             `json:"studio"`
	Directory string             `json:"directory"`
	Tracks    []sessionTrack     `json:"tracks"`
	Wiring    sessionWiring      `json:"wiring"`
	Groups    []recording.Group  `json:"groups"`
	Markers   []recording.Marker `json:"markers"`

	// Instruments is absent when there are none, because a recorder of an
	// earlier release refuses the field.
	Instruments []sessionInstrument `json:"instruments,omitempty"`

	// Tempo is only in the file of a session that had a clock, and only the archive
	// reads it.
	Tempo []recording.TempoChange `json:"tempo,omitempty"`

	// LogClock is only in the file of a session with a song, of either kind, or
	// with a clock. The log then has what places other files beside these.
	LogClock bool `json:"logClock,omitempty"`

	// The others are only in the file of a song (backingsession.go).
	Node     string              `json:"node,omitempty"`
	AlignTo  string              `json:"alignTo,omitempty"`
	KeepFree *keptSpace          `json:"keepFree,omitempty"`
	Model    string              `json:"model,omitempty"`
	Without  []recording.Without `json:"without,omitempty"`

	// Song is only in the file of a session with a song in layers, and only
	// the archive reads it.
	Song *sessionSong `json:"song,omitempty"`
}

// sessionSong is the Song of a session as it was at the end. Its takes are the
// ones that are in the files of this session, without those of a deleted layer.
type sessionSong struct {
	Name           string              `json:"name"`
	Title          string              `json:"title,omitempty"`
	SampleRate     int64               `json:"sampleRate"`
	BeatsPerMinute float64             `json:"beatsPerMinute,omitempty"`
	Beats          int                 `json:"beats,omitempty"`
	Unit           int                 `json:"unit,omitempty"`
	Sections       []recording.Section `json:"sections,omitempty"`
	Takes          []sessionTake       `json:"takes"`
}

type sessionTake struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	// Layer is the id of the layer, and Name what the screen calls it.
	Layer  string   `json:"layer"`
	Name   string   `json:"name"`
	Inputs []string `json:"inputs"`
	From   int64    `json:"from"`
	// Frames is nil for a take that ends with the files.
	Frames *int64 `json:"frames,omitempty"`
	At     int64  `json:"at"`
	Over   string `json:"over,omitempty"`
	Plays  bool   `json:"plays"`
}

// songInSession returns what the session file of this Recording says about a
// song, and nil when no take of the song is in its files.
func songInSession(song *recording.Song, uid string) *sessionSong {
	file := &sessionSong{Name: song.Metadata.Name, Title: song.Spec.Title, SampleRate: song.Spec.SampleRate, Sections: song.Spec.Places(), Takes: []sessionTake{}}
	if grid, click := song.Spec.PlayedTo(), song.Spec.Click; grid != nil {
		file.BeatsPerMinute = grid.BeatsPerMinute
		if click != nil {
			file.Beats, file.Unit = click.Beats, click.Unit
		}
	}
	for _, take := range song.Spec.Takes {
		at := slices.IndexFunc(song.Spec.Layers, func(l recording.Layer) bool { return l.ID == take.Layer })
		if take.Recording.UID != uid || take.ThrownAway || at < 0 || song.Spec.Layers[at].Deleted {
			continue
		}
		held := sessionTake{
			ID: take.ID, Number: take.Number, Layer: take.Layer, Name: song.Spec.Layers[at].Name,
			Inputs: take.Inputs, From: take.From, At: take.At, Over: take.Over, Plays: song.Spec.Layers[at].Take == take.ID,
		}
		if end, known := song.End(&take); known {
			frames := end - take.From
			held.Frames = &frames
		}
		file.Takes = append(file.Takes, held)
	}
	if len(file.Takes) == 0 {
		return nil
	}
	return file
}

type sessionInstrument struct {
	Name    string           `json:"name"`
	Returns []string         `json:"returns"`
	Ports   []sessionPort    `json:"ports"`
	Parts   []recording.Part `json:"parts"`
}

type sessionPort struct {
	Name string `json:"name"`
	Role string `json:"role"`
	// Device is the environment variable that has the path of the raw MIDI
	// device.
	Device string `json:"device"`
}

type sessionTrack struct {
	Name    string `json:"name"`
	Channel int    `json:"channel"`
}

type sessionWiring struct {
	Source   string              `json:"source"`
	Mixer    string              `json:"mixer,omitempty"`
	Channels []recording.Channel `json:"channels"`
}

// sessionFor returns the session file of a Recording that has a snapshot.
func sessionFor(r *recording.Recording, directory string, markers []recording.Marker) sessionFile {
	held := r.Status.Snapshot
	file := sessionFile{
		UID: r.Metadata.UID, Name: r.Metadata.Name, Studio: r.Spec.Studio, Directory: directory,
		Tracks: []sessionTrack{}, Groups: []recording.Group{}, Markers: list(markers),
		Wiring: sessionWiring{Source: held.Source, Mixer: held.Mixer, Channels: list(held.Channels)},
	}
	for _, track := range held.Tracks {
		file.Tracks = append(file.Tracks, sessionTrack{Name: track.Name, Channel: track.Number})
	}
	for _, group := range held.Groups {
		file.Groups = append(file.Groups, recording.Group{Name: group.Name, Members: list(group.Members)})
	}
	return file
}

// sessionRoles has the recorder's words for the roles of a port.
var sessionRoles = map[string]string{string(studio.RolePlayedFrom): "playedFrom", string(studio.RoleOut): "out"}

// dnsLabel is what the recorder accepts as the name of an instrument or a
// port.
var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// with returns the file with each instrument that has one of the ports. The
// recorder refuses a whole file for one wrong field, and then no audio
// starts. So this leaves out what the recorder would refuse, although the
// kinds of the Studio and the Synthesizer already exclude it.
func (s sessionFile) with(instruments []recording.Instrument, ports []recording.Port) sessionFile {
	for _, instrument := range instruments {
		held := sessionInstrument{Name: instrument.Name, Returns: list(instrument.Returns), Parts: []recording.Part{}}
		if !dnsLabel.MatchString(instrument.Name) || slices.ContainsFunc(s.Instruments, func(i sessionInstrument) bool { return i.Name == instrument.Name }) {
			continue
		}
		for _, part := range instrument.Parts {
			if part.Channel >= 1 && part.Channel <= 16 && part.Number >= 0 {
				held.Parts = append(held.Parts, part)
			}
		}
		for _, port := range instrument.Ports {
			device := deviceVariable(port.Request)
			repeated := slices.ContainsFunc(held.Ports, func(p sessionPort) bool { return p.Name == port.Name || p.Device == device })
			if slices.Contains(ports, port) && dnsLabel.MatchString(port.Name) && !repeated && sessionRoles[port.Role] != "" {
				held.Ports = append(held.Ports, sessionPort{Name: port.Name, Role: sessionRoles[port.Role], Device: device})
			}
		}
		if len(held.Ports) > 0 {
			s.Instruments = append(s.Instruments, held)
		}
	}
	return s
}

// list returns an empty list for a nil one. encoding/json writes a nil
// slice as null, and the recorder refuses the whole file for that.
func list[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

// recorderSession returns the file for the recorder's pod. The recorder
// uses only the uid and the tracks. The directory isn't chosen while the
// session lasts, but the program refuses a file without one, so this one
// names the Recording. The instruments have only the ports that the pod
// claims.
func recorderSession(r *recording.Recording, ports []recording.Port) sessionFile {
	file := sessionFor(r, r.Spec.Studio+"/"+shorten(r.Metadata.Name, maxDirectoryName), nil).with(r.Status.Snapshot.Instruments, ports)
	file.LogClock = hasBacking(r) || r.Spec.Song != "" || r.Spec.Clock != nil
	return file
}

// archiveSession returns the file for the archive Job. It has every port
// of the snapshot, because each pod of the session can have had other
// ones.
func archiveSession(r *recording.Recording) sessionFile {
	var ports []recording.Port
	for _, instrument := range r.Status.Snapshot.Instruments {
		ports = append(ports, instrument.Ports...)
	}
	file := sessionFor(r, r.Status.Archive.Directory, r.Spec.Markers).with(r.Status.Snapshot.Instruments, ports)
	if !leavesOutTempo(r) {
		file.Tempo = r.Status.Tempo
	}
	return file
}

// sessionKey is the key of the session file in its ConfigMap. The volume
// mounts the ConfigMap at /etc/recorder, where the recorder looks for
// session.json by default.
const (
	sessionKey       = "session.json"
	sessionMountPath = "/etc/recorder"
)

// configMap returns the ConfigMap with the file. Its name has a hash of
// the content, and it is immutable. The kubelet updates the files of a
// changed ConfigMap up to minutes later, so a Job that read a ConfigMap
// with a fixed name could write the markers from before an edit.
func (s sessionFile) configMap(r *recording.Recording) *corev1.ConfigMap {
	body, _ := json.MarshalIndent(s, "", "  ")
	immutable := true
	object := &corev1.ConfigMap{Data: map[string]string{sessionKey: string(body)}, Immutable: &immutable}
	object.APIVersion, object.Kind = "v1", "ConfigMap"
	object.ObjectMeta = childMeta(r, "session-"+digest(body)[:10], componentSession)
	return object
}

// markersHash identifies the markers of a session. An archive with a
// successful Job needs another one only when the markers change, because
// everything else in the session file is fixed by then. The hash doesn't
// cover the whole file, because a later release of the operator could
// write the same file differently, and would then run a Job again for
// every old session.
func markersHash(markers []recording.Marker) string {
	body, _ := json.Marshal(list(markers))
	return digest(body)
}

func digest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
