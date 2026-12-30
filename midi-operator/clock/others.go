package clock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// An other is an input beside the clock, such as a keyboard.
type other struct {
	name    string
	from    Input
	receive func(at time.Time, b byte)
}

// An arrival is what one read of an input brought.
type arrival struct {
	at      time.Time
	data    []byte
	receive func(at time.Time, b byte)
}

// Listen gives receive every byte of one more input, in the goroutine that
// follows the clock, and then wakes the part. Call it before Play.
func (f *Follower) Listen(name string, from Input, receive func(at time.Time, b byte)) {
	f.others = append(f.others, other{name, from, receive})
}

// listen reads the other inputs until the function that it returns is called.
func (f *Follower) listen(clock Input) (end func()) {
	ctx, cancel := context.WithCancel(context.Background())
	var reading sync.WaitGroup
	for _, each := range f.others {
		reading.Go(func() {
			input := make([]byte, 256)
			for {
				n, err := each.from.Read(input)
				if ctx.Err() != nil {
					return
				}
				f.lock.Lock()
				if n > 0 {
					f.arrived = append(f.arrived, arrival{time.Now(), append([]byte(nil), input[:n]...), each.receive})
				}
				if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
					f.broken = fmt.Errorf("reading the %s: %w", each.name, err)
				}
				f.lock.Unlock()
				clock.SetReadDeadline(time.Now())
				if err != nil {
					return
				}
			}
		})
	}
	return func() {
		cancel()
		for _, each := range f.others {
			each.from.SetReadDeadline(time.Now())
		}
		reading.Wait()
	}
}

// hear gives the part what came from the other inputs, if anything did.
func (f *Follower) hear() (heard bool, err error) {
	if len(f.others) == 0 {
		return false, nil
	}
	f.lock.Lock()
	arrived, broken := f.arrived, f.broken
	f.arrived = nil
	f.lock.Unlock()
	if broken != nil || len(arrived) == 0 {
		return false, broken
	}
	for _, each := range arrived {
		for _, b := range each.data {
			each.receive(each.at, b)
		}
	}
	f.Now = time.Now()
	if f.Running {
		f.part.Wake()
	}
	return true, nil
}
