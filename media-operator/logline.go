package main

// Each operation that a person causes, such as a key press, a playback
// request, a volume step, or an edit to a resource, writes one line to
// standard output. The line says what triggered the operation, what was
// sent, and what came back. Background work, such as position reports
// and passes that change nothing, writes no line, so the log is a record
// of what people did. Failures of the program itself, such as a list
// call that failed, go to standard error.

import (
	"fmt"
	"io"
	"os"
)

// logLine writes one formatted line to out, or to standard output when
// out is nil. A test passes its own writer to read the lines.
func logLine(out io.Writer, format string, args ...any) {
	if out == nil {
		out = os.Stdout
	}
	fmt.Fprintf(out, format+"\n", args...)
}
