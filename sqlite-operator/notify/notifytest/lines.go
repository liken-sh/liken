package notifytest

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/liken-sh/liken/sqlite-operator/notify"
)

// The limits of the real agent.
const (
	maxLine     = 16 << 10
	maxClients  = 256
	maxRequests = 64
	maxID       = 64
)

// waitingForSchema is the reason why a copy is not ready when rows of another
// node have a table or a column that it does not have yet.
const waitingForSchema = "WaitingForSchema"

// question is a request of a program. The types of the lines are written out
// here and not shared with the client, so that a wrong name in one of them
// fails a test.
type question struct {
	ID   string `json:"id"`
	Wait *struct {
		Site    string `json:"site"`
		From    int64  `json:"from"`
		Through int64  `json:"through"`
	} `json:"wait"`
	Ready   *struct{} `json:"ready"`
	CatchUp *struct{} `json:"catchUp"`
	Seal    *struct{} `json:"seal"`
}

func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // Only strings, numbers, and booleans get here.
	}
	return append(b, '\n')
}

func changed(s notify.State) []byte {
	return encode(struct {
		Changed int64  `json:"changed"`
		Site    string `json:"site"`
	}{s.Seq, strconv.FormatInt(s.Site, 10)})
}

// failure leaves out a through of 0, as the agent does.
func failure(id, reason, message string, through int64) []byte {
	type refusal struct {
		Reason  string `json:"reason"`
		Message string `json:"message"`
		Through int64  `json:"through,omitempty"`
	}
	return encode(struct {
		ID    string  `json:"id,omitempty"`
		Error refusal `json:"error"`
	}{id, refusal{reason, message, through}})
}

func siteChanged(id string, e notify.Edits, now notify.State) []byte {
	return failure(id, notify.SiteChanged, fmt.Sprintf("waiting for changes of the site %d: the copy has another site, %d", e.Site, now.Site), e.Through)
}

// refuse gives the error for a wait that the copy cannot do, or nil.
func refuse(id string, e notify.Edits, now notify.State) []byte {
	switch {
	case e.Site != now.Site:
		return siteChanged(id, e, now)
	case e.From < 0 || e.From > e.Through || e.Through > now.Seq:
		return failure(id, "InvalidRequest", fmt.Sprintf("waiting for the changes %d to %d: want two values of the change counter, the smaller one first and none over %d", e.From, e.Through, now.Seq), e.Through)
	}
	return nil
}

func ready(id, reason, message string) []byte {
	return encode(struct {
		ID      string `json:"id,omitempty"`
		Ready   bool   `json:"ready"`
		Reason  string `json:"reason,omitempty"`
		Message string `json:"message,omitempty"`
	}{id, reason == "", reason, message})
}

func caughtUp(id string) []byte {
	return encode(struct {
		ID       string `json:"id,omitempty"`
		CaughtUp bool   `json:"caughtUp"`
	}{id, true})
}

// durable names as many rows as fit into a line, and counts the others.
func durable(id string, through int64, rows []notify.Row, unnamed int, replaced bool) []byte {
	size := len(encode(id))
	for i, row := range rows {
		if size += len(encode(row)); size > maxLine-256 {
			unnamed += len(rows) - i
			rows = rows[:i]
			break
		}
	}
	return encode(struct {
		ID          string       `json:"id,omitempty"`
		Durable     int64        `json:"durable"`
		Overwritten []notify.Row `json:"overwritten"`
		Unnamed     int          `json:"unnamed,omitempty"`
		Replaced    bool         `json:"replaced,omitempty"`
	}{id, through, rows, unnamed, replaced})
}
