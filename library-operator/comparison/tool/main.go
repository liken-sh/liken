// Command tool stands in for ffprobe, ffmpeg, and the program that places end
// titles, by the name that it is started with. The comparison is about the
// programs that call them, so each tool answers at once from what the
// generated files hold, and writes down how it was called.
//
// As enter it starts a program of the comparison (enter.go).
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The file that each call adds a line to, in the root of the program.
const toolCallsPath = "/comparison/calls"

func main() {
	name, arguments := filepath.Base(os.Args[0]), os.Args[1:]
	if name == "enter" {
		fmt.Fprintln(os.Stderr, "enter:", enter(arguments))
		os.Exit(127)
	}
	tools := map[string]func([]string) int{"ffprobe": probeTool, "ffmpeg": transcodeTool, "titles": titlesTool}
	tool, held := tools[name]
	if !held {
		fmt.Fprintln(os.Stderr, "start this program as ffprobe, ffmpeg, or titles")
		os.Exit(2)
	}
	line, _ := json.Marshal(append([]string{name}, arguments...))
	if file, err := os.OpenFile(toolCallsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		_, _ = file.Write(append(line, '\n'))
		_ = file.Close()
	}
	os.Exit(tool(arguments))
}

// The line before the answer in a file. The generator writes it
// (comparison/video.go).
var probeMark = []byte("\ncomparison-probe:")

// storedAnswer is what the generator put at the end of a video.
func storedAnswer(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	at := bytes.LastIndex(data, probeMark)
	if at < 0 {
		return nil, fmt.Errorf("%s: Invalid data found when processing input", path)
	}
	return data[at+len(probeMark):], nil
}

func probeTool(arguments []string) int {
	path := strings.TrimPrefix(arguments[len(arguments)-1], "file:")
	answer, err := storedAnswer(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	joined := strings.Join(arguments, " ")
	if strings.Contains(joined, "-show_packets") || strings.Contains(joined, "-show_entries packet") {
		fmt.Println(`{"packets":[{"pts_time":"61.000000","duration_time":"2.000000","size":"900"},{"pts_time":"75.500000","duration_time":"1.500000","size":"40"}]}`)
		return 0
	}
	fmt.Printf("%s\n", answer)
	return 0
}

func after(arguments []string, flag string) string {
	for at, one := range arguments[:len(arguments)-1] {
		if one == flag {
			return arguments[at+1]
		}
	}
	return ""
}

func transcodeTool(arguments []string) int {
	from, to := strings.TrimPrefix(after(arguments, "-i"), "file:"), arguments[len(arguments)-1]
	answer, err := storedAnswer(from)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if strings.Contains(strings.Join(arguments, " "), "cropdetect") {
		var held struct {
			Bars int `json:"bars"`
		}
		_ = json.Unmarshal(answer, &held)
		crop := []string{"1920:1080:0:0", "1920:800:0:140", "1440:1080:240:0"}[held.Bars]
		for at := range 12 {
			fmt.Fprintf(os.Stderr, "[Parsed_cropdetect_0 @ 0x5581] x1:0 x2:1919 y1:0 y2:1079 w:1920 h:1080 x:0 y:0 pts:%d t:%d.000000 limit:0.094118 crop=%s\n", at*1000, at, crop)
		}
		return 0
	}
	if to == "-" {
		return 0
	}
	data, err := os.ReadFile(from)
	if err == nil {
		err = os.WriteFile(strings.TrimPrefix(to, "file:"), append([]byte("remuxed\n"), data...), 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// titlesTool places the end titles of each video in the list at a time that
// comes from the name of the video.
func titlesTool(arguments []string) int {
	list, err := os.ReadFile(after(arguments, "--videos"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	for _, video := range strings.FieldsFunc(string(list), func(r rune) bool { return r == '\n' || r == 0 }) {
		chance := len(filepath.Base(video)) % 10
		line, _ := json.Marshal(map[string]any{"video": video, "start": 1000 + chance, "confidence": float64(chance) / 10})
		fmt.Printf("%s\n", line)
	}
	return 0
}
