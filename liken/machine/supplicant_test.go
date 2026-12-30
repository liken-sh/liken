package machine

import (
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/liken-sh/liken/liken/machine/supplicanttest"
)

// statusCompleted is a STATUS reply that wpa_supplicant 2.12 returned
// for an associated radio.
const statusCompleted = `bssid=04:4a:2c:11:22:33
freq=5180
ssid=homenet
id=0
mode=station
wifi_generation=6
pairwise_cipher=CCMP
group_cipher=CCMP
key_mgmt=SAE
wpa_state=COMPLETED
ip_address=10.0.0.12
address=a0:b1:c2:d3:e4:f5
uuid=0f3c1e8a-1f2b-5d4e-9a6b-7c8d9e0f1a2b
`

func TestASupplicantReportsTheAccessPointItIsAssociatedWith(t *testing.T) {
	s := supplicanttest.Start(t, t.TempDir(), "wlan0")
	s.Answer("STATUS", statusCompleted)
	got, err := AskSupplicantAssociation(s.Socket, time.Second)
	if err != nil {
		t.Fatalf("asking the supplicant for its association: %v", err)
	}
	want := SupplicantAssociation{BSSID: "04:4a:2c:11:22:33", Frequency: 5180}
	if got != want {
		t.Errorf("AskSupplicantAssociation = %+v, want %+v", got, want)
	}
}

func TestASupplicantStillJoiningReportsNoAccessPoint(t *testing.T) {
	s := supplicanttest.Start(t, t.TempDir(), "wlan0")
	s.Answer("STATUS", "bssid=04:4a:2c:11:22:33\nfreq=5180\nwpa_state=4WAY_HANDSHAKE\n")
	got, err := AskSupplicantAssociation(s.Socket, time.Second)
	if err != nil {
		t.Fatalf("asking the supplicant for its association: %v", err)
	}
	if got != (SupplicantAssociation{}) {
		t.Errorf("AskSupplicantAssociation = %+v, want no access point before the handshake completes", got)
	}
}

func TestARefusedCommandIsASupplicantRefusal(t *testing.T) {
	for _, reply := range []string{"FAIL", "UNKNOWN COMMAND"} {
		t.Run(reply, func(t *testing.T) {
			s := supplicanttest.Start(t, t.TempDir(), "wlan0")
			s.Answer("SET ps 1", reply+"\n")
			_, err := AskSupplicant(s.Socket, "SET ps 1", time.Second)
			want := SupplicantRefusal{Socket: s.Socket, Command: "SET ps 1", Reply: reply}
			if got, ok := errors.AsType[SupplicantRefusal](err); !ok || got != want {
				t.Errorf("AskSupplicant returned %v, want the refusal %+v", err, want)
			}
		})
	}
}

func TestAMissingSocketIsAnError(t *testing.T) {
	_, err := AskSupplicant(SupplicantSocket(t.TempDir(), "wlan0"), "STATUS", time.Second)
	if err == nil {
		t.Fatal("AskSupplicant returned no error for a socket that does not exist, want an error")
	}
	if _, refused := errors.AsType[SupplicantRefusal](err); refused {
		t.Errorf("AskSupplicant returned the refusal %v, want another error because nothing replied", err)
	}
}

func TestWirelessBandNamesTheBandOfAFrequency(t *testing.T) {
	cases := []struct {
		mhz  int
		want string
	}{
		{2412, "2.4GHz"},
		{2484, "2.4GHz"},
		{5180, "5GHz"},
		{5885, "5GHz"},
		{5955, "6GHz"},
		{7115, "6GHz"},
		{58320, "60GHz"},
		{0, ""},
		{900, ""},
	}
	for _, c := range cases {
		if got := WirelessBand(c.mhz); got != c.want {
			t.Errorf("WirelessBand(%d) = %q, want %q", c.mhz, got, c.want)
		}
	}
}

func TestDisconnectReasonTextNamesAKnownCode(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{4, "reason 4, disassociated because of inactivity"},
		{3, "reason 3, deauthenticated because the sender is leaving"},
		{99, "reason 99"},
	}
	for _, c := range cases {
		if got := DisconnectReasonText(c.code); got != c.want {
			t.Errorf("DisconnectReasonText(%d) = %q, want %q", c.code, got, c.want)
		}
	}
}

func TestStatusCodeTextNamesAKnownCode(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{37, "status 37, the request was declined"},
		{53, "status 53, the PMKID is not valid"},
		{999, "status 999"},
	}
	for _, c := range cases {
		if got := StatusCodeText(c.code); got != c.want {
			t.Errorf("StatusCodeText(%d) = %q, want %q", c.code, got, c.want)
		}
	}
}

// Each request binds an address of its own. A log that compares errors would
// take an address in the text for another cause.
func TestTwoRequestsToASupplicantThatIsGoneFailWithOneText(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	silent := filepath.Join(t.TempDir(), "silent")
	conn, err := net.ListenPacket("unixgram", silent)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, socket := range []string{gone, silent} {
		_, first := AskSupplicant(socket, "STATUS", time.Millisecond)
		_, second := AskSupplicant(socket, "STATUS", time.Millisecond)
		if first == nil || second == nil || first.Error() != second.Error() {
			t.Errorf("two requests to %s failed with %v and %v, want one text", socket, first, second)
		}
	}
}
