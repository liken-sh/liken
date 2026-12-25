package main

// The progress role's half of a recommendation. A person at the media
// browser recommends a title to somebody who is not there, or takes a
// recommendation back, and the browser publishes the press retained on its
// own topic. The role writes it to the progress store, where every screen
// of the namespace reads it.
//
// The bus delivers a press at least once and in no order: a role that
// restarts reads every retained message again, and a withdraw can arrive
// before the press it takes back. So no statement here depends on what
// came before it. A row says that a press happened, the withdrawn column
// goes from 0 to a time and never back, and the row in recommendations,
// which the role writes last, says that the press was recorded. A press
// whose row stands writes no pair again, so a person who was forgotten does
// not come back with a message that is delivered twice.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// What one press does.
const (
	actRecommend = "recommend"
	actWithdraw  = "withdraw"
)

// The kinds of work a press can name. A provider can number its films and
// its series apart, so the aliases alone do not say which one it is.
const (
	recommendedMovie  = "movie"
	recommendedSeries = "series"
)

// recommendationPress is one press as the media browser publishes it. A
// recommend carries the kind, the people on both sides, and the work's
// aliases. A withdraw carries the rows it takes back.
type recommendationPress struct {
	Act     string            `json:"act"`
	Kind    string            `json:"kind"`
	Player  string            `json:"player"`
	From    []string          `json:"from"`
	To      []string          `json:"to"`
	Aliases map[string]string `json:"aliases"`
	Rows    []recommendedPair `json:"rows"`
	At      int64             `json:"at"`
}

// recommendedPair is one row of recommendation_people: who recommended the
// work to whom, in which press.
type recommendedPair struct {
	Recommendation string `json:"recommendation"`
	Recommender    string `json:"recommender"`
	Recipient      string `json:"recipient"`
}

// The branch every recommendation of one namespace is under. The media
// browser takes it in its environment and names each press under it.
func recommendationsBranch(base, namespace string) string {
	return base + "/recommendations/" + namespace
}

// Carries one press. Retained; the media browser publishes it, and the
// progress role clears it once the store has it. The name is the browser's,
// recommend-{player}-{version} or withdraw-{player}-{version}, so every
// press is one topic.
func recommendationTopic(base, namespace, name string) string {
	return recommendationsBranch(base, namespace) + "/" + name
}

// Reaches every press in one namespace.
func recommendationFilter(base, namespace string) string {
	return recommendationsBranch(base, namespace) + "/+"
}

// parseRecommendationTopic reads the namespace and the name of the press
// out of one topic.
func parseRecommendationTopic(base, topic string) (namespace, name string, ok bool) {
	rest, found := strings.CutPrefix(topic, base+"/recommendations/")
	if !found {
		return "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// recordRecommendation writes one press and clears its message. An empty
// payload is the clear itself, which records nothing.
//
// A payload that names nothing to record is cleared at once, because the
// broker would hold it for good. A press the store refused stays on the
// broker, and the next subscription delivers it again.
func (p *progress) recordRecommendation(ctx context.Context, name string, payload []byte) {
	if len(payload) == 0 {
		return
	}
	topic := recommendationTopic(p.topicBase, p.namespace, name)
	press, err := readPress(payload)
	if err != nil {
		p.logf("the recommendation %s names nothing to record, and the role cleared it: %v", name, err)
		p.answer(topic, nil)
		return
	}

	made, err := p.store.copy.apply(ctx, press.statements(name))
	if err != nil {
		p.logf("could not record the recommendation %s: %v", name, err)
		return
	}
	err = p.store.untilDurable(ctx, made, rewrite{
		again: p.store.repeat(press.rewriteStatements(name, made.changed())),
		own:   func(row storeRow) bool { return press.owns(name, row) },
	})
	if err != nil {
		p.logf("kept the recommendation %s, because its rows may not be on another machine yet: %v", name, err)
		return
	}
	pressed := time.Unix(press.At, 0).UTC().Format(time.RFC3339)
	switch press.Act {
	case actWithdraw:
		p.logf("recorded %s, pressed at %s, pairs of people withdrawn: %d", name, pressed, len(press.Rows))
	default:
		p.logf("recorded %s, pressed at %s, pairs of people recommended: %d", name, pressed, len(press.pairs(name)))
	}
	p.clearRecorded("recommendation "+name, topic)
}

// readPress reads one message, and answers an error for one that has no row
// to write.
func readPress(payload []byte) (recommendationPress, error) {
	press := recommendationPress{}
	if err := json.Unmarshal(payload, &press); err != nil {
		return press, err
	}
	// A time of 0 is how the withdrawn column says that a pair stands.
	if press.At <= 0 {
		return press, fmt.Errorf("the time of the press is %d", press.At)
	}
	switch press.Act {
	case actRecommend:
		if press.Kind != recommendedMovie && press.Kind != recommendedSeries {
			return press, fmt.Errorf("the kind is %q, which is neither %s nor %s", press.Kind, recommendedMovie, recommendedSeries)
		}
		if len(press.Aliases) == 0 {
			return press, fmt.Errorf("the work has no alias")
		}
		if len(press.pairs("")) == 0 {
			return press, fmt.Errorf("nobody recommends it to anybody else")
		}
	case actWithdraw:
		if len(press.Rows) == 0 {
			return press, fmt.Errorf("the withdraw names no row")
		}
	default:
		return press, fmt.Errorf("the act is %q, which is neither %s nor %s", press.Act, actRecommend, actWithdraw)
	}
	return press, nil
}

// pairs is every pair a recommend makes: each person who recommends with
// each person they recommend to, and never a person with themselves.
func (r recommendationPress) pairs(name string) []recommendedPair {
	pairs := []recommendedPair{}
	for _, recommender := range r.From {
		for _, recipient := range r.To {
			if recommender != recipient {
				pairs = append(pairs, recommendedPair{Recommendation: name, Recommender: recommender, Recipient: recipient})
			}
		}
	}
	return pairs
}

// statements is the one transaction a press writes.
func (r recommendationPress) statements(name string) []statement {
	if r.Act == actWithdraw {
		return r.withdrawStatements()
	}
	statements := []statement{}
	for _, provider := range slices.Sorted(maps.Keys(r.Aliases)) {
		statements = append(statements, statement{
			sql: `INSERT INTO recommendation_aliases (recommendation, provider, id) SELECT ?, ?, ?` +
				unrecorded,
			params: []any{name, provider, r.Aliases[provider], name},
		})
	}
	for _, pair := range r.pairs(name) {
		statements = append(statements, statement{
			sql: `INSERT INTO recommendation_people (recommendation, recommender, recipient) SELECT ?, ?, ?` +
				unrecorded,
			params: []any{name, pair.Recommender, pair.Recipient, name},
		})
	}
	return append(statements, statement{
		sql: `INSERT INTO recommendations (recommendation, kind, player, at) VALUES (?, ?, ?, ?)` +
			` ON CONFLICT DO NOTHING`,
		params: []any{name, r.Kind, r.Player, r.At},
	})
}

// rewriteStatements write the rows of the press again, also those that have
// their contents already (rewrite). written says that this delivery of the
// press wrote its rows a moment ago, and only then do they put back a pair
// that is gone. After an earlier delivery, a pair is gone because a person in
// it was forgotten. The time that a pair was withdrawn never changes.
func (r recommendationPress) rewriteStatements(name string, written bool) []statement {
	if r.Act == actWithdraw {
		statements := r.withdrawStatements()
		for _, row := range r.Rows {
			statements = append(statements, statement{
				sql: `UPDATE recommendation_people SET withdrawn = withdrawn` +
					` WHERE recommendation = ? AND recommender = ? AND recipient = ?`,
				params: []any{row.Recommendation, row.Recommender, row.Recipient},
			})
		}
		return statements
	}
	if !written {
		return append(r.statements(name),
			statement{sql: `UPDATE recommendation_aliases SET id = id WHERE recommendation = ?`, params: []any{name}},
			statement{sql: `UPDATE recommendation_people SET withdrawn = withdrawn WHERE recommendation = ?`, params: []any{name}},
			statement{sql: `UPDATE recommendations SET at = at WHERE recommendation = ?`, params: []any{name}})
	}
	statements := []statement{}
	for _, provider := range slices.Sorted(maps.Keys(r.Aliases)) {
		statements = append(statements, statement{
			sql: `INSERT INTO recommendation_aliases (recommendation, provider, id) VALUES (?, ?, ?)` +
				` ON CONFLICT DO UPDATE SET id = excluded.id`,
			params: []any{name, provider, r.Aliases[provider]},
		})
	}
	for _, pair := range r.pairs(name) {
		statements = append(statements, statement{
			sql: `INSERT INTO recommendation_people (recommendation, recommender, recipient) VALUES (?, ?, ?)` +
				` ON CONFLICT DO UPDATE SET withdrawn = recommendation_people.withdrawn`,
			params: []any{name, pair.Recommender, pair.Recipient},
		})
	}
	return append(statements, statement{
		sql: `INSERT INTO recommendations (recommendation, kind, player, at) VALUES (?, ?, ?, ?)` +
			` ON CONFLICT DO UPDATE SET kind = excluded.kind, player = excluded.player, at = excluded.at`,
		params: []any{name, r.Kind, r.Player, r.At},
	})
}

// owns says whether a row of the store is one that the press answers for.
func (r recommendationPress) owns(name string, row storeRow) bool {
	if r.Act == actWithdraw {
		return row.table == "recommendation_people" && slices.ContainsFunc(r.Rows, func(pair recommendedPair) bool {
			return slices.Equal(row.key, []string{pair.Recommendation, pair.Recommender, pair.Recipient})
		})
	}
	return slices.Contains([]string{"recommendations", "recommendation_aliases", "recommendation_people"}, row.table) &&
		row.key[0] == name
}

// unrecorded ends the insert of a row that belongs to a press: it writes
// only where the store has no row of the press yet. The last parameter is
// the name of the press.
const unrecorded = ` WHERE NOT EXISTS (SELECT 1 FROM recommendations WHERE recommendation = ?)` +
	` ON CONFLICT DO NOTHING`

// withdrawStatements takes back each row the press names. The insert is for
// a withdraw that arrives before the press it takes back: it writes the
// pair already withdrawn, and the press then leaves that row alone.
func (r recommendationPress) withdrawStatements() []statement {
	statements := []statement{}
	for _, row := range r.Rows {
		statements = append(statements,
			statement{
				sql: `UPDATE recommendation_people SET withdrawn = ?` +
					` WHERE recommendation = ? AND recommender = ? AND recipient = ? AND withdrawn = 0`,
				params: []any{r.At, row.Recommendation, row.Recommender, row.Recipient},
			},
			statement{
				sql: `INSERT INTO recommendation_people (recommendation, recommender, recipient, withdrawn)` +
					` SELECT ?, ?, ?, ?` + unrecorded,
				params: []any{row.Recommendation, row.Recommender, row.Recipient, r.At, row.Recommendation},
			})
	}
	return statements
}
