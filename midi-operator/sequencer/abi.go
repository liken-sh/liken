package sequencer

import "unsafe"

// The kernel's side of the ALSA sequencer: the structs and request
// numbers of include/uapi/sound/asequencer.h. The Go structs have the
// same layout as the C ones on a 64-bit machine, and abi_test.go checks
// each against the header.

// protocolVersion is SNDRV_SEQ_VERSION, the version of the header that
// these structs come from.
const protocolVersion = 1<<16 | 0<<8 | 5

const (
	nameLength = 64

	filterUseEvent = 1 << 31

	clientTypeUser   = 1
	clientTypeKernel = 2

	querySubsRead = 0

	queueDirect = 253

	systemClient       = 0
	systemAnnouncePort = 1
)

type clientInfo struct {
	client          int32
	kind            int32
	name            [nameLength]byte
	filter          uint32
	multicastFilter [8]byte
	eventFilter     [32]byte
	numPorts        int32
	eventLost       int32
	card            int32
	pid             int32
	midiVersion     uint32
	groupFilter     uint32
	_               [48]byte
}

type portInfo struct {
	address      Address
	name         [nameLength]byte
	capability   uint32
	kind         uint32
	midiChannels int32
	midiVoices   int32
	synthVoices  int32
	readUse      int32
	writeUse     int32
	kernel       uintptr
	flags        uint32
	timeQueue    uint8
	direction    uint8
	umpGroup     uint8
	_            [57]byte
}

type portSubscribe struct {
	sender      Address
	destination Address
	voices      uint32
	flags       uint32
	queue       uint8
	_           [3]byte
	_           [64]byte
}

// clientPool has how many events the kernel keeps for a client in each
// direction. The kernel ignores a size of 0.
type clientPool struct {
	client     int32
	outputPool int32
	inputPool  int32
	outputRoom int32
	outputFree int32
	inputFree  int32
	_          [64]byte
}

type querySubs struct {
	root    Address
	kind    int32
	index   int32
	numSubs int32
	address Address
	queue   uint8
	flags   uint32
	_       [64]byte
}

const (
	iocWrite = 1
	iocRead  = 2
)

// ioc packs a request number as the kernel's _IOC macro does. Every
// request of the sequencer has the letter S.
func ioc(direction, number uint32, size uintptr) uint32 {
	return direction<<30 | uint32(size)<<16 | 'S'<<8 | number
}

var (
	ioctlProtocolVersion = ioc(iocRead, 0x00, unsafe.Sizeof(int32(0)))
	ioctlClientID        = ioc(iocRead, 0x01, unsafe.Sizeof(int32(0)))
	ioctlGetClientInfo   = ioc(iocRead|iocWrite, 0x10, unsafe.Sizeof(clientInfo{}))
	ioctlSetClientInfo   = ioc(iocWrite, 0x11, unsafe.Sizeof(clientInfo{}))
	ioctlCreatePort      = ioc(iocRead|iocWrite, 0x20, unsafe.Sizeof(portInfo{}))
	ioctlSubscribe       = ioc(iocWrite, 0x30, unsafe.Sizeof(portSubscribe{}))
	ioctlUnsubscribe     = ioc(iocWrite, 0x31, unsafe.Sizeof(portSubscribe{}))
	ioctlSetClientPool   = ioc(iocWrite, 0x4c, unsafe.Sizeof(clientPool{}))
	ioctlQuerySubs       = ioc(iocRead|iocWrite, 0x4f, unsafe.Sizeof(querySubs{}))
	ioctlGetSubscription = ioc(iocRead|iocWrite, 0x50, unsafe.Sizeof(portSubscribe{}))
	ioctlQueryNextClient = ioc(iocRead|iocWrite, 0x51, unsafe.Sizeof(clientInfo{}))
	ioctlQueryNextPort   = ioc(iocRead|iocWrite, 0x52, unsafe.Sizeof(portInfo{}))
)
