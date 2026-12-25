package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"sync/atomic"
	"time"
)

// The UDP backends carry Ethernet frames. Classify the inner packet
// too, because the Service can address pods on the flannel overlay.
func tcpPorts(b []byte, inner bool) (uint16, uint16) {
	if len(b) < 34 || binary.BigEndian.Uint16(b[12:]) != 0x0800 || b[14]>>4 != 4 {
		return 0, 0
	}
	start := 14 + 4*int(b[14]&15)
	if start < 34 || len(b) < start+4 {
		return 0, 0
	}
	dest := binary.BigEndian.Uint16(b[start+2:])
	if b[23] == 6 {
		return binary.BigEndian.Uint16(b[start:]), dest
	}
	if !inner && b[23] == 17 && dest == 8472 && len(b) >= start+16 {
		return tcpPorts(b[start+16:], true)
	}
	return 0, 0
}

type link struct {
	Mode        string
	Left, Right []int
	matched     atomic.Int64
}

func (l *link) between(a, b int) bool {
	return slices.Contains(l.Left, a) && slices.Contains(l.Right, b) || slices.Contains(l.Left, b) && slices.Contains(l.Right, a)
}
func (l *link) drop(a, b int, frame []byte) bool {
	if !l.between(a, b) {
		return false
	}
	src, dst := tcpPorts(frame, false)
	return l.Mode == "peers" && (src == 8443 || dst == 8443) || l.Mode == "api" && (src == 6443 || dst == 6443)
}

type segment struct{ rule atomic.Pointer[link] }

func (s *segment) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		var l link
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512))
		if err != nil || json.Unmarshal(b, &l) != nil || !slices.Contains([]string{"clear", "api", "peers", "slow"}, l.Mode) {
			http.Error(w, "invalid link", 400)
			return
		}
		s.rule.Store(&l)
	}
	json.NewEncoder(w).Encode(s.rule.Load().matched.Load())
}

func (s *segment) run() error {
	s.rule.Store(&link{})
	loop := net.IPv4(127, 0, 0, 1)
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: loop, Port: 19570})
	if err != nil {
		return err
	}
	defer c.Close()
	// The management socket is outside the network being partitioned.
	ctl, err := net.Listen("unix", "state/link.sock")
	if err != nil {
		return err
	}
	defer ctl.Close()
	go func() { _ = serve(ctl, s); c.Close() }()
	queue := make(chan struct{}, 2048)
	buf := make([]byte, 65536)
	for {
		n, src, err := c.ReadFromUDP(buf)
		if err != nil {
			return err
		}
		from := src.Port - 19570
		if !src.IP.Equal(loop) || from < 1 || from > 5 || n < 14 {
			continue
		}
		l := s.rule.Load()
		for to := 1; to <= 5; to++ {
			if from == to || buf[0]&1 == 0 && int(buf[5]) != to {
				continue
			}
			addr := &net.UDPAddr{IP: loop, Port: 19570 + to}
			if l.drop(from, to, buf[:n]) {
				l.matched.Add(1)
				continue
			}
			if l.Mode == "slow" && l.between(from, to) {
				if l.matched.Add(1)%10 == 0 {
					continue
				}
				select {
				case queue <- struct{}{}:
					packet := slices.Clone(buf[:n])
					// Model 120 ms one-way propagation with a finite queue.
					time.AfterFunc(120*time.Millisecond, func() { _, _ = c.WriteToUDP(packet, addr); <-queue })
				default:
				}
				continue
			}
			if _, err = c.WriteToUDP(buf[:n], addr); err != nil && !errors.Is(err, net.ErrClosed) {
				return err
			}
		}
	}
}
