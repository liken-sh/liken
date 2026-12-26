//go:build !smallpages

package store

// testPage is the size of the pages in the tests of this package. The tests run with
// `-tags smallpages` too.
const testPage = DefaultPageSize

const firstBrokenLog = 6
