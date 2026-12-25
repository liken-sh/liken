package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestTheClockNeverRepeats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c clock
		first := c.now()
		equal(t, first, time.Now().UnixMilli())
		equal(t, c.now(), first+1)
		time.Sleep(time.Second)
		equal(t, c.now(), first+1000)
	})
}
