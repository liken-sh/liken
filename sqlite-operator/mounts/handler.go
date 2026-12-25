package mounts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// Handler serves both POSTs. The agent owns the Unix listener and must
// set ReadHeaderTimeout and MaxHeaderBytes on its HTTP server.
func Handler(agent Agent) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/mount", endpoint(agent.Mount, func(r MountRequest) (int64, bool) {
		return r.WaitForDataSeconds, r.Namespace != "" && r.Database != "" && r.PodUID != ""
	}))
	mux.HandleFunc("POST /v1/release", endpoint(agent.Release, func(r ReleaseRequest) (int64, bool) {
		return r.WaitSeconds, r.DatabaseUID != "" && r.WaitSeconds <= int64(MaxRelease/time.Second)
	}))
	return mux
}

func endpoint[Q, A any](call func(context.Context, Q) (A, error), wait func(Q) (int64, bool)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// The body must arrive promptly even when the copy can take minutes.
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(overhead))
		_ = rc.SetWriteDeadline(time.Now().Add(2 * overhead))
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			fail(w, http.StatusRequestEntityTooLarge, err)
			return
		}
		// A live HTTP/1 connection detects cancellation while the agent waits.
		_ = rc.SetReadDeadline(time.Time{})
		var in Q
		if err := json.Unmarshal(body, &in); err != nil {
			fail(w, 400, err)
			return
		}
		seconds, valid := wait(in)
		limit, err := budget(seconds)
		if err != nil || !valid {
			fail(w, 400, errors.New("missing mount fields or invalid wait"))
			return
		}
		_ = rc.SetWriteDeadline(time.Now().Add(limit))
		ctx, cancel := context.WithTimeout(r.Context(), limit)
		defer cancel()
		out, err := call(ctx, in)
		if err != nil {
			var problem *Error
			if errors.As(err, &problem) {
				code := map[string]int{
					NoSuchDatabase:    http.StatusNotFound,
					BeingDeleted:      http.StatusConflict,
					SchemaNotAccepted: http.StatusConflict,
					CopyDamaged:       http.StatusInternalServerError,
					StillFilling:      http.StatusServiceUnavailable,
					StillSafeToRemove: http.StatusServiceUnavailable,
					Unavailable:       http.StatusServiceUnavailable,
				}[problem.Reason]
				if code != 0 {
					w.WriteHeader(code)
					_ = json.NewEncoder(w).Encode(Error{problem.Reason, bounded(problem.Message)})
					return
				}
			}
			fail(w, 503, err)
			return
		}
		data, err := json.Marshal(out)
		if err != nil || len(data) > maxBody {
			fail(w, 500, errors.New("invalid mount response"))
			return
		}
		_, _ = w.Write(data)
	}
}

func fail(w http.ResponseWriter, status int, err error) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Error{Unavailable, bounded(err.Error())})
}

func bounded(message string) string {
	// JSON escaping can expand each byte to six bytes. Leave room for
	// the reason and object syntax even on the error path.
	const limit = (maxBody - 128) / 6
	if len(message) > limit {
		return message[:limit] + "..."
	}
	return message
}
