package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/liken-sh/liken/sqlite-operator/reads"
)

// supersededHint is for a lost edit whose row has a later version of the same copy,
// and that one was built on the edit. The row then usually has what the program wanted.
const supersededHint = "This copy wrote a later version of the row itself, so this is probably not a loss."

// shadowKeys has the tables with the version of each row, and the columns of their
// keys in the order of the key.
const shadowKeys = `SELECT m.name, p.name FROM sqlite_schema AS m, pragma_table_info(m.name) AS p
	WHERE m.type = 'table' AND substr(m.name, 1, 11) = 'liken_sync_' AND p.pk > 0 ORDER BY m.name, p.pk`

// edit names an edit in every copy.
type edit struct{ table, key, site, n string }

func (e lostEdit) edit() edit { return edit{e.Table, e.Key, e.Site, strconv.FormatInt(e.N, 10)} }

// findSuperseded marks the lost edits of these tables that the present row of the copy
// was built on.
func (l *lostEdits) findSuperseded(ctx context.Context, c *cluster, at place, tables map[string]bool) error {
	if len(tables) == 0 {
		return nil
	}
	var keys, versions rows
	if err := c.query(ctx, at, reads.Request{Query: shadowKeys}, &keys); err != nil {
		return err
	}
	query := versionsOfLostRows(keys.all, tables)
	if query == "" {
		return nil
	}
	if err := c.query(ctx, at, reads.Request{Query: query}, &versions); err != nil {
		return err
	}
	for _, r := range versions.all {
		if len(r) != 7 {
			return fmt.Errorf("the pod %s sent the version of a row with %d values", at.Pod, len(r))
		}
		e := edit{r[0], r[1], r[2], r[3]}
		if slices.ContainsFunc(append(strings.Split(r[6], ";"), e.site+" "+r[4]+" "+r[5]), e.isIn) {
			l.superseded[e] = true
		}
	}
	return nil
}

// versionsOfLostRows joins the lost edits with the present version of their rows, when
// the same site made both. A key with a blob matches nothing, and gets no hint.
func versionsOfLostRows(keys [][]string, tables map[string]bool) string {
	quote := func(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
	var selects []string
	for start := 0; start < len(keys); {
		shadow, end := keys[start][0], start
		var same []string
		for ; end < len(keys) && keys[end][0] == shadow; end++ {
			same = append(same, fmt.Sprintf("s.%s = json_extract(l.key, '$[%d]')", quote(keys[end][1]), end-start))
		}
		start = end
		table := strings.TrimPrefix(shadow, "liken_sync_")
		if !tables[table] {
			continue
		}
		selects = append(selects, fmt.Sprintf(`SELECT l.table_name, l.key, CAST(l.site AS TEXT), CAST(l.n AS TEXT), CAST(s.liken_lo AS TEXT), CAST(s.liken_n AS TEXT), s.liken_past
			FROM liken_lost AS l JOIN %s AS s ON %s AND s.liken_site = l.site
			WHERE l.table_name = '%s' AND l.at >= 0 AND s.liken_at >= 0 AND json_valid(l.key)`,
			quote(shadow), strings.Join(same, " AND "), strings.ReplaceAll(table, "'", "''")))
	}
	return strings.Join(selects, " UNION ALL ")
}

// isIn is whether the edit is in a run of edits, which is a site, and the first and
// the last number.
func (e edit) isIn(run string) bool {
	fields := strings.Fields(run)
	if len(fields) != 3 || fields[0] != e.site {
		return false
	}
	var numbers [3]int64
	for i, text := range []string{fields[1], e.n, fields[2]} {
		number, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return false
		}
		numbers[i] = number
	}
	return numbers[0] <= numbers[1] && numbers[1] <= numbers[2]
}
