// The comparison is its own Go module, nested inside the operator's. It
// plays the agent of a Database and reads the catalogs, so it needs a build of
// SQLite. The operator needs none, and its go.sum has none.
module github.com/liken-sh/liken/library-operator/comparison

go 1.27.5

// The module is in this repository, and the replace builds against the copy in
// the tree, so no version of it is published.
replace github.com/liken-sh/liken/sqlite-operator => ../../sqlite-operator

require (
	github.com/liken-sh/liken/sqlite-operator v0.0.0
	gopkg.in/yaml.v3 v3.0.1
	modernc.org/sqlite v1.64.0
)

require (
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-sqlite3 v0.39.0 // indirect
	github.com/ncruces/go-sqlite3-wasm/v6 v6.8.35500 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/ncruces/julianday v1.0.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/sys v0.51.0 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)
