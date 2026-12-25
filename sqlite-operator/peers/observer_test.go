package peers

import (
	"sync"
	"time"
)

type observations struct {
	mu       sync.Mutex
	active   map[string]bool
	queues   map[string]int
	refused  chan string
	expiry   chan time.Time
	attempt6 chan struct{}
}

func newObservations() *observations {
	return &observations{queues: map[string]int{}, active: map[string]bool{}, refused: make(chan string, 64), expiry: make(chan time.Time, 16), attempt6: make(chan struct{}, 8)}
}

func (o *observations) Link(node string, up bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.active[node] = up
}

func (o *observations) up(node string) bool { o.mu.Lock(); defer o.mu.Unlock(); return o.active[node] }

func (o *observations) Bytes(string, int, int) {}

func (o *observations) Refused(reason string) { o.refused <- reason }

func (o *observations) LeafExpires(end time.Time) { o.expiry <- end }

func (o *observations) Queue(node string, n int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.queues[node] = n
}

func (o *observations) queued(node string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.queues[node]
}
