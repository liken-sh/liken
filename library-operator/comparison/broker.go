package main

// broker.go is an MQTT 3.1.1 broker that keeps what the programs publish. It
// keeps the retained message of each topic and delivers each message to the
// clients that subscribed to its topic, at quality of service 0.

import (
	"bufio"
	"encoding/binary"
	"io"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
)

type message struct {
	Topic    string
	Payload  string
	Retained bool
}

type broker struct {
	listener net.Listener
	mu       sync.Mutex
	messages []message
	retained map[string]string
	clients  map[net.Conn][]string // the filters of each
	last     time.Time
}

func startBroker(address string, retained map[string]string) (*broker, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	b := &broker{listener: listener, retained: maps.Clone(retained), clients: map[net.Conn][]string{}}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go b.serve(conn)
		}
	}()
	return b, nil
}

func (b *broker) publish(m message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.messages, b.last = append(b.messages, m), time.Now()
	if m.Retained {
		if b.retained[m.Topic] = m.Payload; m.Payload == "" {
			delete(b.retained, m.Topic)
		}
	}
	for conn, filters := range b.clients {
		if slices.ContainsFunc(filters, func(filter string) bool { return topicMatches(filter, m.Topic) }) {
			_, _ = conn.Write(published(0x30, m.Topic, m.Payload))
		}
	}
}

func published(first byte, topic, payload string) []byte {
	body := append(binary.BigEndian.AppendUint16(nil, uint16(len(topic))), topic...)
	body = append(body, payload...)
	return append(binary.AppendUvarint([]byte{first}, uint64(len(body))), body...)
}

// subscribe answers the request and then gives the retained messages.
func (b *broker) subscribe(conn net.Conn, filters []string, answer []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, err := conn.Write(answer); err != nil {
		return err
	}
	b.clients[conn] = append(b.clients[conn], filters...)
	for _, topic := range slices.Sorted(maps.Keys(b.retained)) {
		if slices.ContainsFunc(filters, func(filter string) bool { return topicMatches(filter, topic) }) {
			if _, err := conn.Write(published(0x31, topic, b.retained[topic])); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *broker) take() []message {
	b.mu.Lock()
	defer b.mu.Unlock()
	held := b.messages
	b.messages = nil
	return held
}

// quiet returns how many messages there are, and when the last one came.
func (b *broker) quiet() (int, time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.messages), b.last
}

func (b *broker) serve(conn net.Conn) {
	defer func() {
		b.mu.Lock()
		delete(b.clients, conn)
		b.mu.Unlock()
		_ = conn.Close()
	}()
	in := bufio.NewReader(conn)
	var will *message
	for {
		first, err := in.ReadByte()
		if err != nil {
			break
		}
		length, err := binary.ReadUvarint(in) // the same form as the length of MQTT
		if err != nil || length > 16<<20 {
			break
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(in, body); err != nil {
			break
		}
		fields := packet{rest: body}
		switch first >> 4 {
		case 1: // CONNECT
			fields.text()
			fields.take(1)
			flags := fields.take(1)
			fields.take(2)
			fields.text()
			if len(flags) == 1 && flags[0]&4 != 0 {
				will = &message{Topic: fields.text(), Payload: fields.text(), Retained: flags[0]&0x20 != 0}
			}
			_, err = conn.Write([]byte{0x20, 2, 0, 0})
		case 3: // PUBLISH
			topic := fields.text()
			if quality := first >> 1 & 3; quality > 0 {
				_, err = conn.Write(append([]byte{0x40, 2}, fields.take(2)...))
			}
			b.publish(message{Topic: topic, Payload: string(fields.rest), Retained: first&1 != 0})
		case 8: // SUBSCRIBE
			answer := append([]byte{0x90, 0}, fields.take(2)...)
			var filters []string
			for len(fields.rest) > 0 {
				filters = append(filters, fields.text())
				answer = append(answer, fields.take(1)...)
			}
			answer[1] = byte(len(answer) - 2)
			err = b.subscribe(conn, filters, answer)
		case 10: // UNSUBSCRIBE
			_, err = conn.Write(append([]byte{0xb0, 2}, fields.take(2)...))
		case 12: // PINGREQ
			_, err = conn.Write([]byte{0xd0, 0})
		case 14: // DISCONNECT
			return
		}
		if err != nil {
			break
		}
	}
	// A client that left without a goodbye has a last will.
	if will != nil {
		b.publish(*will)
	}
}

func topicMatches(filter, topic string) bool {
	want, have := strings.Split(filter, "/"), strings.Split(topic, "/")
	for at, part := range want {
		if part == "#" {
			return true
		}
		if at >= len(have) || (part != "+" && part != have[at]) {
			return false
		}
	}
	return len(want) == len(have)
}

type packet struct{ rest []byte }

func (p *packet) take(n int) []byte {
	n = min(n, len(p.rest))
	held := p.rest[:n]
	p.rest = p.rest[n:]
	return held
}

func (p *packet) text() string {
	size := p.take(2)
	if len(size) < 2 {
		return ""
	}
	return string(p.take(int(binary.BigEndian.Uint16(size))))
}
