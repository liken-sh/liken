package store

const testFrame = frameHeader + testPage

func init() { unstatedPageSize = testPage }

// hurt is a frame behind the first block, which has the header of the log.
const hurt = 1 + (blockSize+testFrame-1)/testFrame

func frameAt(number int64) int64 { return pageSize(testPage).frameAt(number) }
