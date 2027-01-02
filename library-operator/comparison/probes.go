package main

// probes.go writes the records of videos that an earlier Job probed.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var videoExtensions = []string{".mkv", ".mp4", ".avi", ".m4v"}

func videosIn(folder string) ([]fs.FileInfo, error) {
	entries, err := os.ReadDir(folder)
	var videos []fs.FileInfo
	for _, entry := range entries {
		if entry.Type().IsRegular() && slices.Contains(videoExtensions, filepath.Ext(entry.Name())) {
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			videos = append(videos, info)
		}
	}
	return videos, err
}

// placeProbes makes the file probe.yaml in four of five folders with videos.
// The file is empty until the videos have their times, which a record has.
func (v *volume) placeProbes() {
	count := 0
	v.fail(filepath.WalkDir(v.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		if strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "#") {
			return fs.SkipDir
		}
		videos, err := videosIn(path)
		if err != nil || len(videos) == 0 {
			return err
		}
		if count++; count%5 != 0 {
			v.probed = append(v.probed, path)
			v.text(strings.TrimPrefix(path, v.root)+"/.liken/probe.yaml", "")
		}
		return nil
	}))
}

// writeProbes fills the probe.yaml of a folder, and keeps the file's time.
func writeProbes(folder string) error {
	videos, err := videosIn(folder)
	if err != nil {
		return err
	}
	var records, attempts strings.Builder
	for _, video := range videos {
		fmt.Fprintf(&records, "    - path: %q\n      at: 2026-09-02T14:00:00Z\n      modified: %d\n      size: %d\n      container: mkv\n      duration: 1800.277\n      bitrate: 2289836\n",
			video.Name(), video.ModTime().Unix(), video.Size())
		records.WriteString("      streams:\n        - {kind: video, codec: h264, profile: High, width: 1920, height: 1080, depth: 8, frameRate: 24000/1001, color: {primaries: bt709, transfer: bt709, space: bt709}, default: true}\n" +
			"        - {kind: audio, codec: ac3, channels: 6, layout: 5.1(side), sampleRate: 48000, bitrate: 448000, language: eng, default: true}\n" +
			"      counted: true\n      measured: true\n      measurement: 2\n      activeAreaMeasurement: 1\n")
		fmt.Fprintf(&attempts, "    - path: %q\n      at: 2026-09-02T14:00:00Z\n      result: found\n", video.Name())
	}
	path := filepath.Join(folder, ".liken", "probe.yaml")
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte("probes:\n"+records.String()+"attempts:\n"+attempts.String()), info.Mode()); err != nil {
		return err
	}
	return os.Chtimes(path, info.ModTime(), info.ModTime())
}
