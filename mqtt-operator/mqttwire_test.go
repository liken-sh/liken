package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestConnectEncodesTheCredentials(t *testing.T) {
	got := connectPacket("op", "house", "secret", 60)
	want := []byte{0x10, 29, 0, 4, 'M', 'Q', 'T', 'T', 4, 0xc2, 0, 60, 0, 2, 'o', 'p',
		0, 5, 'h', 'o', 'u', 's', 'e', 0, 6, 's', 'e', 'c', 'r', 'e', 't'}
	if !bytes.Equal(got, want) {
		t.Errorf("connectPacket = %x, want %x", got, want)
	}
}

func TestRemainingLengthUsesSevenBitsInEachByte(t *testing.T) {
	cases := []struct {
		length int
		want   []byte
	}{{0, []byte{0}}, {127, []byte{0x7f}}, {128, []byte{0x80, 1}}, {16383, []byte{0xff, 0x7f}}, {16384, []byte{0x80, 0x80, 1}}}
	for _, c := range cases {
		if got := remainingLength(c.length); !bytes.Equal(got, c.want) {
			t.Errorf("remainingLength(%d) = %x, want %x", c.length, got, c.want)
		}
	}
}

func TestReadPacketRefusesAMalformedLength(t *testing.T) {
	cases := []struct {
		name  string
		bytes []byte
		want  string
	}{
		{"five length bytes", []byte{0x20, 0x80, 0x80, 0x80, 0x80, 0x01}, "more than four bytes"},
		{"a packet over 64 KiB", []byte{0x20, 0x80, 0x80, 0x10}, "at most 65536"},
		{"a body that ends early", []byte{0x20, 2, 0}, "EOF"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := readPacket(bufio.NewReader(bytes.NewReader(c.bytes)))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("readPacket answered %v, want an error with %q", err, c.want)
			}
		})
	}
}

func TestConnackRefusalNamesTheReturnCode(t *testing.T) {
	cases := []struct {
		name   string
		packet packet
		want   string
	}{
		{"an accepted connection", packet{kind: packetConnack, body: []byte{0, 0}}, ""},
		{"bad credentials", packet{kind: packetConnack, body: []byte{0, 4}}, "username or the password (CONNACK return code 4)"},
		{"an unknown code", packet{kind: packetConnack, body: []byte{0, 9}}, "return code 9"},
		{"another packet", packet{kind: packetPingresp}, "not a CONNACK"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := connackRefusal(c.packet)
			if (c.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.want) {
				t.Errorf("connackRefusal = %v, want %q", err, c.want)
			}
		})
	}
}

func TestPublishOfReadsTheTopicAndThePayload(t *testing.T) {
	cases := []struct {
		name    string
		packet  packet
		topic   string
		payload string
		wantErr bool
	}{
		{"QoS 0", packet{kind: packetPublish, flags: 0x01, body: []byte{0, 3, 'a', '/', 'b', '1'}}, "a/b", "1", false},
		{"QoS 1, with a packet identifier", packet{kind: packetPublish, flags: 0x02, body: []byte{0, 1, 'a', 0, 9, '0'}}, "a", "0", false},
		{"a body shorter than the topic's length", packet{kind: packetPublish, body: []byte{0}}, "", "", true},
		{"a topic longer than the body", packet{kind: packetPublish, body: []byte{0, 9, 'a'}}, "", "", true},
		{"QoS 1 with no packet identifier", packet{kind: packetPublish, flags: 0x02, body: []byte{0, 1, 'a', 0}}, "", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			topic, payload, err := publishOf(c.packet)
			if (err != nil) != c.wantErr || topic != c.topic || string(payload) != c.payload {
				t.Errorf("publishOf = %q, %q, %v, want %q, %q, an error: %t", topic, payload, err, c.topic, c.payload, c.wantErr)
			}
		})
	}
}

func TestSubackRefusalReadsTheReturnCode(t *testing.T) {
	cases := []struct {
		name    string
		packet  packet
		wantErr bool
	}{
		{"granted at QoS 0", packet{kind: packetSuback, body: []byte{0, 1, 0}}, false},
		{"refused", packet{kind: packetSuback, body: []byte{0, 1, 0x80}}, true},
		{"another packet", packet{kind: packetConnack, body: []byte{0, 0}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := subackRefusal(c.packet); (err != nil) != c.wantErr {
				t.Errorf("subackRefusal = %v, want an error: %t", err, c.wantErr)
			}
		})
	}
}

func TestSubscribeAsksForOneFilterAtQoS0(t *testing.T) {
	got := subscribePacket("a/+")
	want := []byte{0x82, 8, 0, 1, 0, 3, 'a', '/', '+', 0}
	if !bytes.Equal(got, want) {
		t.Errorf("subscribePacket = %x, want %x", got, want)
	}
}
