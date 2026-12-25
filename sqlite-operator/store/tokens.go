package store

import (
	"slices"
	"strings"
)

// SQLite has no way to read a CHECK or an ON CONFLICT clause back, except
// as the text of the table's statement. So a comparison of two schemas
// splits that text into tokens. It never decides what a token means.

// tokens splits a statement, without its spaces and comments.
func tokens(sql string) (out []string) {
	for i := 0; i < len(sql); {
		size := tokenSize(sql[i:])
		if token := sql[i : i+size]; !blank(token) {
			out = append(out, token)
		}
		i += size
	}
	return out
}

func blank(token string) bool {
	return strings.TrimSpace(token) == "" || strings.HasPrefix(token, "--") || strings.HasPrefix(token, "/*")
}

func tokenSize(sql string) int {
	until := func(end string, from int) int {
		if at := strings.Index(sql[from:], end); at >= 0 {
			return from + at + len(end)
		}
		return len(sql)
	}
	switch c := sql[0]; {
	case strings.HasPrefix(sql, "--"):
		return until("\n", 2)
	case strings.HasPrefix(sql, "/*"):
		return until("*/", 2)
	case c == '[':
		return until("]", 1)
	case c == '\'' || c == '"' || c == '`':
		end := 1
		for {
			end = until(string(c), end)
			if end >= len(sql) || sql[end] != c {
				return end
			}
			end++ // A doubled quote is one quote inside the token.
		}
	case wordByte(c):
		end := 1
		for end < len(sql) && wordByte(sql[end]) {
			end++
		}
		return end
	}
	return 1
}

func wordByte(c byte) bool {
	return c == '_' || c == '$' || c == '.' || c >= 0x80 ||
		'0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// normal gives one form to a name in quotes and the same name without, and
// to each case of a word. A text in single quotes keeps its case.
func normal(token string) string {
	if token[0] == '\'' {
		return token
	}
	return strings.ToUpper(unquoted(token))
}

func unquoted(token string) string {
	if len(token) < 2 {
		return token
	}
	inner := token[1 : len(token)-1]
	switch token[0] {
	case '[':
		return inner
	case '"', '`':
		return strings.ReplaceAll(inner, token[:1]+token[:1], token[:1])
	}
	return token
}

// definition is a CREATE TABLE statement in parts: each column or
// constraint between the outer commas, and the options after the end.
type definition struct {
	items   []item
	options []string
}

type item struct {
	text   string // as the person wrote it
	name   string // the first word, which is the name in the item of a column
	tokens []string
}

func define(sql string) (d definition) {
	depth, start := 0, 0
	var words []string
	finish := func(end int) {
		if len(words) > 0 {
			d.items = append(d.items, item{strings.TrimSpace(sql[start:end]), unquoted(words[0]), normalAll(words)})
		}
		words = nil
	}
	for i := 0; i < len(sql); {
		size := tokenSize(sql[i:])
		token := sql[i : i+size]
		switch {
		case blank(token):
		case token == "(" && depth == 0:
			depth, start = 1, i+1
		case token == ")" && depth == 1:
			finish(i)
			d.options = normalAll(tokens(sql[i+1:]))
			return d
		case token == "," && depth == 1:
			finish(i)
			start = i + 1
		case depth > 0:
			words = append(words, token)
			switch token {
			case "(":
				depth++
			case ")":
				depth--
			}
		}
		i += size
	}
	return d
}

func normalAll(tokens []string) []string {
	out := make([]string, len(tokens))
	for i, t := range tokens {
		out[i] = normal(t)
	}
	return out
}

// without returns the items except those of the named columns. A column's
// item comes before every constraint, so the first with its name is it.
func (d definition) without(columns []string) (rest []item) {
	left := slices.Clone(columns)
	for _, i := range d.items {
		if at := slices.Index(left, i.name); at >= 0 {
			left = slices.Delete(left, at, at+1)
			continue
		}
		rest = append(rest, i)
	}
	return rest
}

func (d definition) column(name string) item {
	at := slices.IndexFunc(d.items, func(i item) bool { return i.name == name })
	return d.items[at]
}
