package sequencer

import (
	"testing"
	"unsafe"
)

// The numbers come from a C program that printed sizeof and offsetof for
// include/uapi/sound/asequencer.h on amd64.
func TestStructsHaveTheKernelsLayout(t *testing.T) {
	var client clientInfo
	var port portInfo
	var subscribe portSubscribe
	var query querySubs
	var pool clientPool
	cases := []struct {
		field string
		got   uintptr
		want  uintptr
	}{
		{"snd_seq_client_info", unsafe.Sizeof(client), 188},
		{"snd_seq_client_info.type", unsafe.Offsetof(client.kind), 4},
		{"snd_seq_client_info.name", unsafe.Offsetof(client.name), 8},
		{"snd_seq_client_info.filter", unsafe.Offsetof(client.filter), 72},
		{"snd_seq_client_info.event_filter", unsafe.Offsetof(client.eventFilter), 84},
		{"snd_seq_client_info.num_ports", unsafe.Offsetof(client.numPorts), 116},
		{"snd_seq_client_info.card", unsafe.Offsetof(client.card), 124},
		{"snd_seq_client_info.pid", unsafe.Offsetof(client.pid), 128},
		{"snd_seq_client_info.midi_version", unsafe.Offsetof(client.midiVersion), 132},
		{"snd_seq_port_info", unsafe.Sizeof(port), 168},
		{"snd_seq_port_info.name", unsafe.Offsetof(port.name), 2},
		{"snd_seq_port_info.capability", unsafe.Offsetof(port.capability), 68},
		{"snd_seq_port_info.type", unsafe.Offsetof(port.kind), 72},
		{"snd_seq_port_info.midi_channels", unsafe.Offsetof(port.midiChannels), 76},
		{"snd_seq_port_info.kernel", unsafe.Offsetof(port.kernel), 96},
		{"snd_seq_port_info.flags", unsafe.Offsetof(port.flags), 104},
		{"snd_seq_port_info.time_queue", unsafe.Offsetof(port.timeQueue), 108},
		{"snd_seq_port_info.ump_group", unsafe.Offsetof(port.umpGroup), 110},
		{"snd_seq_port_subscribe", unsafe.Sizeof(subscribe), 80},
		{"snd_seq_port_subscribe.dest", unsafe.Offsetof(subscribe.destination), 2},
		{"snd_seq_port_subscribe.voices", unsafe.Offsetof(subscribe.voices), 4},
		{"snd_seq_port_subscribe.flags", unsafe.Offsetof(subscribe.flags), 8},
		{"snd_seq_port_subscribe.queue", unsafe.Offsetof(subscribe.queue), 12},
		{"snd_seq_client_pool", unsafe.Sizeof(pool), 88},
		{"snd_seq_client_pool.input_pool", unsafe.Offsetof(pool.inputPool), 8},
		{"snd_seq_query_subs", unsafe.Sizeof(query), 88},
		{"snd_seq_query_subs.type", unsafe.Offsetof(query.kind), 4},
		{"snd_seq_query_subs.index", unsafe.Offsetof(query.index), 8},
		{"snd_seq_query_subs.num_subs", unsafe.Offsetof(query.numSubs), 12},
		{"snd_seq_query_subs.addr", unsafe.Offsetof(query.address), 16},
		{"snd_seq_query_subs.queue", unsafe.Offsetof(query.queue), 18},
		{"snd_seq_query_subs.flags", unsafe.Offsetof(query.flags), 20},
	}
	for _, c := range cases {
		t.Run(c.field, func(t *testing.T) {
			if c.got != c.want {
				t.Errorf("got %d, want %d", c.got, c.want)
			}
		})
	}
}

// The numbers come from the same C program.
func TestRequestNumbersMatchTheHeader(t *testing.T) {
	cases := []struct {
		request string
		got     uint32
		want    uint32
	}{
		{"PVERSION", ioctlProtocolVersion, 0x80045300},
		{"CLIENT_ID", ioctlClientID, 0x80045301},
		{"GET_CLIENT_INFO", ioctlGetClientInfo, 0xc0bc5310},
		{"SET_CLIENT_INFO", ioctlSetClientInfo, 0x40bc5311},
		{"CREATE_PORT", ioctlCreatePort, 0xc0a85320},
		{"SUBSCRIBE_PORT", ioctlSubscribe, 0x40505330},
		{"UNSUBSCRIBE_PORT", ioctlUnsubscribe, 0x40505331},
		{"SET_CLIENT_POOL", ioctlSetClientPool, 0x4058534c},
		{"QUERY_SUBS", ioctlQuerySubs, 0xc058534f},
		{"GET_SUBSCRIPTION", ioctlGetSubscription, 0xc0505350},
		{"QUERY_NEXT_CLIENT", ioctlQueryNextClient, 0xc0bc5351},
		{"QUERY_NEXT_PORT", ioctlQueryNextPort, 0xc0a85352},
	}
	for _, c := range cases {
		t.Run(c.request, func(t *testing.T) {
			if c.got != c.want {
				t.Errorf("got %#x, want %#x", c.got, c.want)
			}
		})
	}
}
