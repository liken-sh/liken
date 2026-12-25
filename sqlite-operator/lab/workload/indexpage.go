package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
)

// indexOffset finds the only place of a key in the pages of one index. The
// file must have no log. The table has the same key in pages of its own, and
// a search of the whole file finds those too.
func indexOffset(path, index, key string) (int64, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var size int64
	if err := db.QueryRow("PRAGMA page_size").Scan(&size); err != nil {
		return 0, err
	}
	pages, err := db.Query("SELECT pageno FROM dbstat WHERE name=?", index)
	if err != nil {
		return 0, err
	}
	defer pages.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var found []int64
	for pages.Next() {
		var page int64
		if err := pages.Scan(&page); err != nil {
			return 0, err
		}
		start := (page - 1) * size
		if start < 0 || start+size > int64(len(data)) {
			return 0, fmt.Errorf("page %d is not in the file", page)
		}
		if at := bytes.Index(data[start:start+size], []byte(key)); at >= 0 {
			found = append(found, start+int64(at))
		}
	}
	if err := pages.Err(); err != nil {
		return 0, err
	}
	if len(found) != 1 {
		return 0, fmt.Errorf("the key is in %d pages of the index %s", len(found), index)
	}
	return found[0], nil
}
