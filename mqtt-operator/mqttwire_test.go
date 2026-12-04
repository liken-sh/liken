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
