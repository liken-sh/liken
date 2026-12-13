package main

import (
	"context"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// A read from ffmpeg's OS pipe would stop the synctest clock. Keep
// the upstream open and let the pipe buffer the few bytes we send.
func watchComposedBody(t *testing.T, begin float64) (context.Context, *io.PipeWriter) {
	t.Helper()
	reader, writer, err := os.Pipe()
	mustSucceed(t, err)
	body, upstream := io.Pipe()
	mark := &atomic.Int64{}
	mark.Store(time.Now().UnixNano())
	go copyToPipe(writer, body, mark, time.Now)

	ctx, cancel := context.WithCancel(t.Context())
	server := &apiServer{}
	stop := server.watchIdle(ctx, cancel, []*atomic.Int64{mark}, captureQuery{HasBegin: true, Begin: begin})
	t.Cleanup(func() {
		stop()
		cancel()
		upstream.Close()
		synctest.Wait()
		reader.Close()
	})
	return ctx, upstream
}

func TestASilentUpstreamHasThirtySecondsFromBegin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, _ := watchComposedBody(t, 60)

		time.Sleep(61 * time.Second)
		synctest.Wait()
		mustSucceed(t, ctx.Err())

		time.Sleep(29 * time.Second)
		synctest.Wait()
		mustSucceed(t, ctx.Err())

		time.Sleep(time.Second)
		synctest.Wait()
		mustMatch(t, ctx.Err(), context.Canceled)
	})
}

func TestEachBodyReadRestartsTheIdleTimeoutAfterBegin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, upstream := watchComposedBody(t, 45)
		time.Sleep(46 * time.Second)
		_, err := upstream.Write([]byte("first"))
		mustSucceed(t, err)
		time.Sleep(20 * time.Second)
		_, err = upstream.Write([]byte("second"))
		mustSucceed(t, err)

		time.Sleep(30 * time.Second)
		synctest.Wait()
		mustSucceed(t, ctx.Err())

		time.Sleep(time.Second)
		synctest.Wait()
		mustMatch(t, ctx.Err(), context.Canceled)
	})
}
