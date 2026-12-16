package main

import (
	"context"
	"io"
	"reflect"
	"testing"
	"testing/synctest"
)

// The ACL packet carries 512 bytes of data. The events report a
// completed packet and one advertisement with no advertising data.
func aclData() []byte {
	return monitorPacket(4, append([]byte{1, 0, 0, 2}, make([]byte, 512)...)...)
}

func completedPackets() []byte { return hciEvent(0x13, 1, 1, 0, 1, 0) }

func advertisingReport() []byte {
	return hciEvent(hciEvLEMeta, append([]byte{0x02, 1}, make([]byte, 10)...)...)
}

func extendedAdvertisingReport() []byte {
	return hciEvent(hciEvLEMeta, append([]byte{0x0d, 1}, make([]byte, 24)...)...)
}

// With a burst shorter than the queue, the reader can finish before
// the watcher starts. Its last read must not overwrite a queued packet.
func TestMonitorQueuesOnlyPacketsForTheWatcher(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		monitor := newMonitorChannel()
		packets, failed := readPackets(t.Context(), monitor)
		for _, raw := range [][]byte{
			setScanEnable(1), aclData(), completedPackets(), advertisingReport(),
			extendedAdvertisingReport(), monitorPacket(17, 0, 0), // Management API event
			monitorPacket(0xffff), {0}, setScanEnable(0)[:monitorHeaderSize],
			monitorPacket(monitorEvent), monitorPacket(monitorEvent, hciEvLEMeta),
			hciEvent(hciEvLEMeta), commandComplete(hciLESetScanEnable, 0),
			monitorPacket(monitorCloseIndex), monitorPacket(monitorDelIndex),
		} {
			monitor.packets <- raw
		}
		monitor.Close()
		<-failed
		var got []packet
		for len(packets) > 0 {
			got = append(got, <-packets)
		}
		want := []packet{
			{kind: monitorCommand, data: setScanEnable(1)[monitorHeaderSize:]},
			{kind: monitorEvent, data: commandComplete(hciLESetScanEnable, 0)[monitorHeaderSize:]},
			{kind: monitorCloseIndex},
			{kind: monitorDelIndex},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("the watcher received %d packets, want %d with the scan command and its completion intact", len(got), len(want))
		}
	})
}

// monitorReplay returns one synthetic monitor packet per read, cycling
// through the same sequence until it has returned n packets.
type monitorReplay struct {
	sequence [][]byte
	n, read  int
}

func (r *monitorReplay) Read(buffer []byte) (int, error) {
	if r.read == r.n {
		return 0, io.EOF
	}
	raw := r.sequence[r.read%len(r.sequence)]
	r.read++
	return copy(buffer, raw), nil
}

// An uninterrupted stream of ignored packets never reaches the
// cancellation check at the queue.
func TestCancelledReaderStopsEvenWhenEveryPacketIsIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		monitor := &monitorReplay{sequence: [][]byte{aclData()}, n: 10}
		readPackets(ctx, monitor)
		synctest.Wait()
		if monitor.read != 0 {
			t.Fatalf("the reader took %d packets after cancellation, want none", monitor.read)
		}
	})
}

// Each operation is one packet from the monitor, including the packets
// the reader skips. The mixed sequence is synthetic and evenly weighted.
func BenchmarkMonitorReader(b *testing.B) {
	for _, c := range []struct {
		name     string
		sequence [][]byte
	}{
		{"ACL", [][]byte{aclData()}},
		{"Completed", [][]byte{completedPackets()}},
		{"Advertising", [][]byte{advertisingReport(), extendedAdvertisingReport()}},
		{"Scan", [][]byte{setScanEnable(1), commandComplete(hciLESetScanEnable, 0)}},
		{"Mixed", [][]byte{aclData(), completedPackets(), advertisingReport(), setScanEnable(1)}},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			packets, failed := readPackets(b.Context(), &monitorReplay{sequence: c.sequence, n: b.N})
			queued := 0
			for {
				select {
				case <-packets:
					queued++
				case err := <-failed:
					if err != io.EOF {
						b.Fatal(err)
					}
					// The reader has stopped, so the queue holds the rest.
					b.ReportMetric(float64(queued+len(packets))/float64(b.N), "queued/op")
					return
				}
			}
		})
	}
}
