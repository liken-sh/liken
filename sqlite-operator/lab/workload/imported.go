package main

import (
	"fmt"
	"strconv"
	"strings"
)

// The account does not know the rows of an import. So check compares them with
// what the import must have written: the keys from 0 without a gap, one value,
// and one site. How many there must be is for the drill to say.
const importPrefix = "import-"

var importValue = strings.Repeat("0", 100)

func importKey(prefix string, i int) string { return fmt.Sprintf("%s-%d", prefix, i) }

type imported struct {
	site        int64
	count, last int
}

// take reports whether the row is one that an import wrote.
func (all imports) take(r row) bool {
	at := strings.LastIndexByte(r.Key, '-')
	if !strings.HasPrefix(r.Key, importPrefix) || at < len(importPrefix) || r.Dead || r.Extra != 0 || r.Value != importValue {
		return false
	}
	prefix := r.Key[:at]
	i, err := strconv.Atoi(r.Key[at+1:])
	if err != nil || i < 0 || r.Key != importKey(prefix, i) {
		return false
	}
	one, known := all[prefix]
	if !known {
		one = &imported{site: r.Site}
		all[prefix] = one
	}
	one.count++
	one.last = max(one.last, i)
	return one.site == r.Site
}

type imports map[string]*imported

// problem names an import that lacks one of its rows.
func (all imports) problem() string {
	for prefix, one := range all {
		if one.count != one.last+1 {
			return fmt.Sprintf("%d of %d rows of %s", one.count, one.last+1, prefix)
		}
	}
	return ""
}
