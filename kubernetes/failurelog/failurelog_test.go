package failurelog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// try is what one attempt returned, and how long the program then waited.
type try struct {
	err  error
	wait time.Duration
}

func repeated(times int, one ...try) []try { return slices.Repeat(one, times) }

func TestTheLinesOfALoop(t *testing.T) {
	refused, full := errors.New("the Role is missing"), errors.New("the quota is used up")
	half := 30 * time.Second
	cases := []struct {
		name  string
		tries []try
		want  []string
	}{
		{"every attempt works", repeated(3, try{nil, time.Second}), nil},
		{"it fails for two hours, and then works", append(repeated(240, try{refused, half}), try{nil, time.Hour}),
			[]string{"operator: the Role is missing", "operator: the Role is missing", "operator: works again, 2h0m0s after the first failure"}},
		{"it works only for a moment", append(repeated(100, try{refused, half}, try{nil, half}), try{nil, time.Hour}),
			[]string{"operator: the Role is missing", "operator: the Role is missing", "operator: works again, 1h39m30s after the first failure"}},
		{"it fails once", []try{{refused, half}, {nil, time.Hour}}, []string{"operator: the Role is missing"}},
		{"it fails once, and again after it worked for a while", []try{{refused, half}, {nil, 5 * time.Minute}, {refused, half}},
			[]string{"operator: the Role is missing", "operator: the Role is missing"}},
		{"another cause comes", []try{{refused, time.Second}, {errors.Join(refused, full), time.Second}, {errors.Join(refused, full), time.Second}},
			[]string{"operator: the Role is missing", "operator: the quota is used up"}},
		{"two causes take turns", repeated(10, try{refused, time.Second}, try{full, time.Second}),
			[]string{"operator: the Role is missing", "operator: the quota is used up"}},
		{"an error in front of two causes", []try{{fmt.Errorf("the room: %w", errors.Join(refused, full)), time.Second}},
			[]string{"operator: the room: the Role is missing\nthe quota is used up"}},
		{"the program stops", []try{{fmt.Errorf("listing: %w", context.Canceled), time.Second}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var got []string
				log := Lines("operator", func(line string) { got = append(got, line) })
				for _, each := range c.tries {
					log.Result(each.err)
					time.Sleep(each.wait)
				}
				synctest.Wait()
				if !slices.Equal(got, c.want) {
					t.Errorf("the log has\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
				}
			})
		})
	}
}

// A pass goes on after the failure of one object, and says at its end that it is
// done.
func TestAPassThatFailsForOneObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got []string
		log := Lines("operator", func(line string) { got = append(got, line) })
		pass := func(broken ...string) {
			for _, name := range broken {
				log.Failedf("writing the Sink %s: %w", name, errors.New("refused"))
			}
			log.Done()
			time.Sleep(10 * time.Second)
		}
		for range 30 {
			pass("desk")
		}
		for range 30 {
			pass("desk", "den")
		}
		for range 12 {
			pass()
		}
		want := []string{"operator: writing the Sink desk: refused", "operator: writing the Sink den: refused", "operator: works again, 10m0s after the first failure"}
		if !slices.Equal(got, want) {
			t.Errorf("the log has %q, want %q", got, want)
		}
	})
}

// Some texts differ at each attempt, and the cause is the same.
func TestATextThatVariesIsOneCause(t *testing.T) {
	cases := []struct{ name, first, second string }{
		{"the port of this end", "read tcp 10.42.0.7:40112->10.43.0.1:443: connection reset by peer", "read tcp 10.42.0.7:40114->10.43.0.1:443: connection reset by peer"},
		{"the time of an expired certificate", "x509: certificate has expired or is not yet valid: current time 2031-05-04T03:02:01Z is after 2031-05-01T00:00:00Z",
			"x509: certificate has expired or is not yet valid: current time 2031-05-04T03:02:31+02:00 is after 2031-05-01T00:00:00Z"},
		{"the HTTP/2 stream", "stream error: stream ID 17; INTERNAL_ERROR; received from peer", "stream error: stream ID 19; INTERNAL_ERROR; received from peer"},
		{"the last HTTP/2 stream", `http2: server sent GOAWAY and closed the connection; LastStreamID=17, ErrCode=NO_ERROR, debug=""`, `http2: server sent GOAWAY and closed the connection; LastStreamID=1999, ErrCode=NO_ERROR, debug=""`},
		{"the resource version", "too old resource version: 17 (1999)", "too old resource version: 18 (2001)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			log := Lines("operator", func(line string) { got = append(got, line) })
			log.Failed(errors.New(c.first))
			log.Failed(errors.New(c.second))
			log.Failed(errors.New("something else"))
			if want := []string{"operator: " + c.first, "operator: something else"}; !slices.Equal(got, want) {
				t.Errorf("the log has %q, want %q", got, want)
			}
		})
	}
}

func TestTheMostLinesOfAnHour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got []string
		log := New(Options{Most: 3,
			Failed: func(cause error, last bool) { got = append(got, fmt.Sprint(cause, " ", last)) },
			Worked: func(time.Duration) { got = append(got, "works") }})
		for attempt := range 5 {
			log.Failed(fmt.Errorf("request %d", attempt))
		}
		log.Worked()
		time.Sleep(2 * time.Minute)
		log.Failed(errors.New("left out"))
		log.Worked()
		time.Sleep(time.Hour)
		log.Failed(errors.New("the next hour"))
		if want := []string{"request 0 false", "request 1 false", "request 2 true", "works", "the next hour false"}; !slices.Equal(got, want) {
			t.Errorf("the log has %q, want %q", got, want)
		}
	})
}

func TestToWritesALine(t *testing.T) {
	var written strings.Builder
	Lines("operator", To(&written)).Result(errors.New("the Role is missing"))
	if got, want := written.String(), "operator: the Role is missing\n"; got != want {
		t.Errorf("the log has %q, want %q", got, want)
	}
}

func TestTheEndNamesTheWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got []string
		log := LinesOf("operator", "writing the status of Receiver den", func(line string) { got = append(got, line) })
		log.Failed(errors.New("writing the status of Receiver den: 403 Forbidden"))
		time.Sleep(2 * time.Minute)
		log.Worked()
		time.Sleep(2 * Steady)
		synctest.Wait()
		want := []string{
			"operator: writing the status of Receiver den: 403 Forbidden",
			"operator: writing the status of Receiver den works again, 2m0s after the first failure",
		}
		if !slices.Equal(got, want) {
			t.Errorf("the log has %q, want %q", got, want)
		}
	})
}
