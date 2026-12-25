package main

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

// The pod and the library operator publish independently. A report can
// arrive before the audience that identifies its pod. Keep the newest
// report until the operator confirms the attempt, even across a status
// clear during shutdown. Only the bus reader touches these maps.
type playbackAttempt struct {
	playUID string
	number  int64
	pod     string
}

func (p *progress) acceptReport(play string, report mediaPlayStatus) bool {
	if report.Attempt == 0 {
		return true
	}
	current := p.attempts[play]
	if current == (playbackAttempt{report.PlayUID, report.Attempt, report.Pod}) && current.pod != "" {
		return true
	}
	if current.playUID == report.PlayUID && current.number >= report.Attempt && current.pod != "" {
		return false
	}
	if report.Pod == "" || report.PlayUID == "" || report.Attempt < 1 {
		return false
	}
	candidates := p.waiting[play]
	if candidates == nil {
		candidates = make(map[playbackAttempt]mediaPlayStatus)
		p.waiting[play] = candidates
	}
	key := playbackAttempt{report.PlayUID, report.Attempt, report.Pod}
	if candidates[key].PositionVersion < report.PositionVersion {
		candidates[key] = report
	}
	return false
}

func (p *progress) confirmAttempt(ctx context.Context, play string, a playAudience) {
	if a.Attempt == 0 {
		return
	}
	current := playbackAttempt{a.PlayUID, a.Attempt, a.Pod}
	p.attempts[play] = current
	for key, report := range p.waiting[play] {
		if key.playUID == current.playUID && (key.number < current.number || key.number == current.number && current.pod != "") {
			delete(p.waiting[play], key)
			if current == key {
				p.saveReport(ctx, play, report)
			}
		}
	}
}

// A position and its version travel together. The terminal phase belongs
// to the Play, so closing a row cannot advance its position clock.
func sampleUpdate(play string, status mediaPlayStatus, position, duration int) statement {
	return statement{
		sql: `UPDATE plays SET item=?, position=?, duration=?, recorded=?, position_version=?,
 phase=CASE WHEN ended=0 THEN 'Running' ELSE phase END
 WHERE play=? AND position_version<? AND play_uid=? AND attempt=? AND (pod_uid=? OR ?='')`,
		params: []any{status.Item, position, duration, progressclock.Time(status.PositionVersion).Unix(), status.PositionVersion,
			play, status.PositionVersion, status.PlayUID, status.Attempt, status.Pod, status.Pod},
	}
}

// Only a closing write or a report that raced the close needs to
// read the winner back. The live path still takes one transaction.
//
// made and statements are the write. The operator deletes the Play once it
// reads that the row has ended, and nothing sends the last position again
// then. So the role says that only when the row is safe on another machine.
func (p *progress) acknowledge(ctx context.Context, play string, made writeMade, statements []statement) {
	saved, err := p.saved(ctx, play)
	if err == nil && saved.Ended {
		err = p.store.untilDurable(ctx, made, rewrite{
			again: p.store.repeat(append(slices.Clip(statements), rewritePlay(play))),
			own:   func(row storeRow) bool { return row.table == "plays" && row.key[0] == play },
		})
		if err != nil {
			p.logf("did not say that %s has ended, because its row may not be on another machine yet: %v", playNamed(p.namespace, play), err)
			return
		}
		// A repeat, or another machine, can have changed the row in the wait.
		saved, err = p.saved(ctx, play)
	}
	if err != nil {
		p.logf("could not read the saved position of %s: %v", playNamed(p.namespace, play), err)
		return
	}
	p.publishRecorded(play, saved)
}

// saved is what the row of a Play holds.
func (p *progress) saved(ctx context.Context, play string) (playRecorded, error) {
	cells, err := p.store.row(ctx, `SELECT item,position,duration,position_version,ended,play_uid,attempt FROM plays WHERE play=? LIMIT 1`, []any{play})
	if err != nil {
		return playRecorded{}, err
	}
	if len(cells) != 7 {
		return playRecorded{}, fmt.Errorf("%d cells for the 7 columns of the row", len(cells))
	}
	version, _ := cells[3].(string)
	uid, _ := cells[5].(string)
	return playRecorded{
		Item: int(cellNumber(cells[0])), Position: formatPosition(int(cellNumber(cells[1]))),
		Duration: formatPosition(int(cellNumber(cells[2]))), PositionVersion: version,
		Ended: cellNumber(cells[4]) != 0, PlayUID: uid, Attempt: cellNumber(cells[6]),
	}, nil
}

func (p *progress) saveVersioned(ctx context.Context, play string, status mediaPlayStatus, position, duration int) error {
	// An older operator gives the sidecar no matching assignment.
	if status.Attempt == 0 {
		status.Pod, status.PlayUID = "", ""
	}
	update := sampleUpdate(play, status, position, duration)
	live := update
	live.sql += " AND ended=0"
	statements := []statement{live}
	if status.Attempt == 0 {
		statements = append([]statement{startPlay(play, time.Now())}, live)
	}
	changed, err := p.store.applyRows(ctx, statements)
	if err != nil {
		return err
	}
	if changed > 0 {
		p.publishRecorded(play, playRecorded{Item: status.Item, Position: status.Position, Duration: status.Duration, PositionVersion: status.PositionVersion, PlayUID: status.PlayUID, Attempt: status.Attempt})
		return nil
	}
	update.sql += " AND ended<>0"
	late := []statement{update}
	made, err := p.store.copy.apply(ctx, late)
	if err == nil {
		p.acknowledge(ctx, play, made, late)
	}
	return err
}

// A final can be the first evidence of a pod after a recorder restart.
// Never let a retained message from an earlier attempt take its place.
// A repeat of the attempt that the row holds changes nothing.
func startAttempt(play string, at time.Time, uid string, attempt int64, pod string) statement {
	return statement{
		sql: `INSERT INTO plays (play,started,play_uid,attempt,pod_uid) VALUES (?,?,?,?,?)
 ON CONFLICT(play) DO UPDATE SET play_uid=excluded.play_uid,attempt=excluded.attempt,pod_uid=excluded.pod_uid
 WHERE (plays.play_uid='' OR plays.play_uid=excluded.play_uid)
 AND (plays.attempt<excluded.attempt OR plays.attempt=excluded.attempt AND plays.pod_uid=''
 AND (plays.play_uid<>excluded.play_uid OR excluded.pod_uid<>''))`,
		params: []any{play, at.Unix(), uid, attempt, pod},
	}
}

func versionedFinal(play string, final playFinal, position, duration int, at time.Time) ([]statement, error) {
	if final.PositionVersion != "" && !progressclock.Acceptable(final.PositionVersion, at) {
		return nil, fmt.Errorf("invalid final position version")
	}
	first := startAttempt(play, at, final.PlayUID, final.Attempt, final.Pod)
	// An old final can follow the new audience before its first assignment.
	first.sql += " AND NOT EXISTS (SELECT 1 FROM plays WHERE play=?)"
	first.params = append(first.params, play+":"+final.PlayUID)
	statements := []statement{first}
	if _, valid := parsePosition(final.Position); valid && final.PositionVersion != "" && final.Position != "" {
		status := mediaPlayStatus{Item: final.Item, PositionVersion: final.PositionVersion, PlayUID: final.PlayUID, Attempt: final.Attempt, Pod: final.Pod}
		statements = append(statements, sampleUpdate(play, status, position, duration))
	}
	return append(statements, statement{
		sql:    `UPDATE plays SET phase=?,ended=? WHERE play=? AND ended=0 AND play_uid=? AND attempt=? AND (pod_uid=? OR ?='')`,
		params: []any{final.Phase, at.Unix(), play, final.PlayUID, final.Attempt, final.Pod, final.Pod},
	}), nil
}

// A colon cannot occur in a Kubernetes name. Copy the previous viewing
// and its joins together before the new audience replaces them.
func archivePreviousPlay(play, uid string) []statement {
	const older = " FROM plays WHERE play=? AND ended<>0 AND play_uid<>'' AND play_uid<>?"
	return []statement{
		{sql: `INSERT OR IGNORE INTO play_people (play,person)
 SELECT play || ':' || play_uid,person FROM plays JOIN play_people USING(play)
 WHERE play=? AND ended<>0 AND play_uid<>'' AND play_uid<>?`, params: []any{play, uid}},
		{sql: `INSERT OR IGNORE INTO play_aliases (play,provider,id)
 SELECT play || ':' || play_uid,provider,id FROM plays JOIN play_aliases USING(play)
 WHERE play=? AND ended<>0 AND play_uid<>'' AND play_uid<>?`, params: []any{play, uid}},
		{sql: `INSERT OR IGNORE INTO plays (play,player,library,started,ended,item,position,duration,
 phase,season,episode,recorded,position_version,play_uid,attempt,pod_uid)
 SELECT play || ':' || play_uid,player,library,started,ended,item,position,duration,
 phase,season,episode,recorded,position_version,play_uid,attempt,pod_uid` + older, params: []any{play, uid}},
		{sql: "DELETE" + older, params: []any{play, uid}},
	}
}
