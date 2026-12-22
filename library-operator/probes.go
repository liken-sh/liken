package main

// probes.go is the probe ledger as the walk reads it. The probe fact writes
// one record per file into .liken/probe.yaml. The walk reads that record
// into the technical columns of the file row and into one stream row per
// stream. The walk never writes the ledger, because the scan Job mounts the
// volume read-only.

import (
	"math"
	"path/filepath"
)

// The records of one ledger, keyed by the entry path the probe fact wrote
// each of them under.
type folderProbes map[string]probedFile

// One ledger per folder, read on the first request and held after that.
// Two passes of one scan read the same folder, and the volume is a network
// mount, so the second pass must not read the file again.
type probeLedgers struct {
	kind string
	held map[string]folderProbes
}

func newProbeLedgers(kind string) *probeLedgers {
	return &probeLedgers{kind: kind, held: map[string]folderProbes{}}
}

// The records that name the files of one directory. For a movie's extras
// folder, they are the title folder's records. A ledger that cannot be read
// is an error: the caller marks the pass incomplete, and the folder reads as
// one with no records for that pass.
func (l *probeLedgers) of(dir string) (folderProbes, error) {
	folder := likenFolderOf(l.kind, dir)
	if probes, read := l.held[folder]; read {
		return probes, nil
	}
	ledger, err := readLikenLedger(folder, factProbe)
	probes := folderProbes{}
	for _, record := range ledger.Probes {
		probes[record.Path] = record
	}
	l.held[folder] = probes
	return probes, err
}

// fill writes the technical columns of one file row from the record the
// ledger holds for it, and returns one stream row per stream. A file with no
// record keeps what the .nfo file and the name gave it. The file's identity
// against the record goes into identities, where the folder read settles
// its facts.
//
// A record whose modified stamp is not the file's own describes an earlier
// state of the file. It fills only the probed column. The probe gap compares
// probed with modified and reads the difference as work to do.
//
// A record whose size is not the file's own describes an earlier file. The
// row takes nothing from it, and nothing from the .nfo stream details, which
// the probe or another tool wrote for that file. So the probed column is
// unread, which opens the probe gap whatever the modified time says, and the
// length is zero until the probe measures the new file, which holds the
// phases that need the length until then.
//
// A record that lacks a fact the probe now writes fills every column and
// stream row as a current record does, because what it holds is still true
// of the file. Such a record holds a subtitle track and predates the event
// counts, holds an image subtitle stream and predates the current
// measurement, or holds a video stream and predates the measurement of its
// active area. Its probed column is unread, which opens the probe gap, and
// settleFacts drops its found attempt, so the next probe run reads the file
// again and records the missing fact. The image blocks that an earlier
// measurement wrote are the exception: they can be wrong, so the stream rows
// leave them out, and the player draws each such track where the disc
// placed it until the probe measures it again.
func (p folderProbes) fill(row *fileRow, entry, absolute string, identities fileIdentities) []streamRow {
	record, held := p[entry]
	if !held {
		row.Probed = unread(row.Modified)
		return nil
	}
	identity := identityOf(record, row.SizeBytes, row.Modified, lazyChangeTime(absolute))
	if identities != nil {
		identities[row.Path] = identity
	}
	if identity.sizeChanged {
		row.Probed, row.Bitrate = unread(row.Modified), 0
		row.Container, row.VideoCodec, row.AudioCodec, row.Width, row.Height, row.DurationMs =
			fileAttributes(filepath.Base(absolute), nil)
		return nil
	}
	row.Probed = record.Modified
	if record.Modified != row.Modified {
		return nil
	}
	if identity.incomplete {
		row.Probed = unread(row.Modified)
	}
	row.Bitrate = record.Bitrate
	row.DurationMs = probeMilliseconds(record.Duration)
	video := record.first(fileTypeVideo)
	row.VideoCodec, row.Width, row.Height = video.Codec, video.Width, video.Height
	row.AudioCodec = record.first(fileTypeAudio).Codec
	row.CreditsChapterMs = record.creditsChapter()
	intro := record.introChapter()
	row.IntroChapterStartMs, row.IntroChapterEndMs = intro.Start, intro.End
	if record.Dialogue != nil {
		row.Dialogue = record.Dialogue.column()
	}
	row.Events = record.Events
	earlierImages := record.earlierImages()
	rows := make([]streamRow, len(record.Streams))
	for ordinal, stream := range record.Streams {
		if earlierImages {
			stream.Image = nil
		}
		rows[ordinal] = stream.row(row.Library, row.Path, ordinal)
	}
	return rows
}

// The probed column of a file that needs a probe. The probe gap is every file
// whose probed column differs from its modified time, so the value has to
// differ from the file's own. It is zero, except for a file whose modified
// time is the Unix epoch, which some release groups set. With zero there, the
// two columns would agree and no probe would ever read the file.
func unread(modified int64) int64 {
	if modified == 0 {
		return -1
	}
	return 0
}

// The first stream of one kind, or an empty stream when the record holds
// none of that kind.
func (p probedFile) first(kind string) probedStream {
	for _, stream := range p.Streams {
		if stream.Kind == kind {
			return stream
		}
	}
	return probedStream{}
}

// One stream as the catalog holds it, at its own position in the container.
func (s probedStream) row(library, path string, ordinal int) streamRow {
	row := streamRow{
		Library:        library,
		Path:           path,
		Ordinal:        ordinal,
		Kind:           s.Kind,
		Codec:          s.Codec,
		Profile:        s.Profile,
		Width:          s.Width,
		Height:         s.Height,
		Depth:          s.Depth,
		FrameRate:      s.FrameRate,
		ColorPrimaries: s.Color.Primaries,
		ColorTransfer:  s.Color.Transfer,
		ColorSpace:     s.Color.Space,
		DolbyVision:    s.DolbyVision,
		Channels:       s.Channels,
		Layout:         s.Layout,
		SampleRate:     s.SampleRate,
		Bitrate:        s.Bitrate,
		Language:       s.Language,
		Title:          s.Title,
		Default:        s.Default,
		Forced:         s.Forced,
		Present:        true,
		Events:         s.Events,
	}
	if s.Image != nil {
		row.ImageCanvasHeight = &s.Image.CanvasHeight
		row.ImageLineHeight = &s.Image.LineHeight
		row.ImageInkBottom = &s.Image.InkBottom
	}
	if s.ActiveArea != nil {
		row.ActiveLeft, row.ActiveTop = &s.ActiveArea.Left, &s.ActiveArea.Top
		row.ActiveWidth, row.ActiveHeight = &s.ActiveArea.Width, &s.ActiveArea.Height
	}
	return row
}

// A duration ffprobe gives in seconds, in the milliseconds the catalog holds.
func probeMilliseconds(duration float64) int64 {
	return int64(math.Round(duration * 1000))
}
