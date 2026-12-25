package main

// cells.go reads the numbers and the named columns out of a row that a
// storeCopy answers. The type of a number depends on how the row arrived. JSON has
// one number type, so an integer that arrives over HTTP is a float64. From a
// SQLite file it is an int64. So every reader of a number goes through this
// file, and takes both.

// cellWhole reads an integer, and false for a cell that holds no number,
// such as SQL NULL.
func cellWhole(cell any) (int64, bool) {
	switch number := cell.(type) {
	case int64:
		return number, true
	case float64:
		return int64(number), true
	}
	return 0, false
}

// cellReal reads a number that can have a fraction, and false for a cell
// that holds no number.
func cellReal(cell any) (float64, bool) {
	switch number := cell.(type) {
	case float64:
		return number, true
	case int64:
		return float64(number), true
	}
	return 0, false
}

// cellNumber reads an integer, and 0 for a cell that holds no number.
func cellNumber(cell any) int64 {
	number, _ := cellWhole(cell)
	return number
}

// cellMillis reads a column that holds milliseconds or SQL NULL, such as an
// edge of a mark.
func cellMillis(cell any) *int64 {
	number, held := cellWhole(cell)
	if !held {
		return nil
	}
	return &number
}

// cellShare reads a column that holds a fraction or SQL NULL, such as the
// confidence of a mark.
func cellShare(cell any) *float64 {
	number, held := cellReal(cell)
	if !held {
		return nil
	}
	return &number
}

// cellNamed reads one named column out of a row.
func cellNamed(columns []string, cells []any, name string) (any, bool) {
	for at, column := range columns {
		if column == name && at < len(cells) {
			return cells[at], true
		}
	}
	return nil, false
}

// namedString reads one named column out of a row as a string.
func namedString(columns []string, cells []any, name string) (string, bool) {
	cell, held := cellNamed(columns, cells, name)
	if !held {
		return "", false
	}
	value, ok := cell.(string)
	return value, ok
}
