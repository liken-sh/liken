package machine

// A manifest has no field for a Wi-Fi passphrase, because manifests
// are copied onto install sticks and committed to git. The passphrase
// is in the file /etc/liken/psk/<ssid> on the machine.

import (
	"fmt"
	"slices"
	"strings"
)

// WirelessSpec is the network that a radio joins and how it joins it.
// No field is secret, because an SSID goes over the air unencrypted.
type WirelessSpec struct {
	// SSID is the network's name. It is also the name of the
	// passphrase file, so validate refuses an SSID that cannot be a
	// file name.
	SSID string `json:"ssid"`

	// Security is how the radio joins. An unset value means wpa-psk.
	Security WirelessSecurity `json:"security,omitempty"`

	// Hidden makes the radio ask for the network by name, because a
	// hidden network's access points do not broadcast it.
	Hidden bool `json:"hidden,omitempty"`

	// Bands is the set of bands that the radio may join the network
	// on. When it is empty, the radio may use every band.
	Bands []RadioBand `json:"bands,omitempty"`

	// PowerSave lets the radio sleep between packets, which saves
	// power and adds delay. The kernel turns it on by default, and
	// init turns it off unless this is true.
	PowerSave bool `json:"powerSave,omitempty"`
}

// WirelessSecurity is how a machine joins a network. wpa-psk covers
// both WPA2 and WPA3 personal, because the supplicant negotiates the
// protocol with each access point. wpa3-sae refuses WPA2.
type WirelessSecurity string

const (
	WirelessWPAPSK  WirelessSecurity = "wpa-psk"
	WirelessWPA3SAE WirelessSecurity = "wpa3-sae"
	WirelessOpen    WirelessSecurity = "open"
)

// RadioBand is a band that a manifest can name. WirelessBand reports
// the band of an access point in the same words.
type RadioBand string

const (
	Band24GHz RadioBand = "2.4GHz"
	Band5GHz  RadioBand = "5GHz"
	Band6GHz  RadioBand = "6GHz"
)

// RadioBands lists every RadioBand in order of frequency.
var RadioBands = []RadioBand{Band24GHz, Band5GHz, Band6GHz}

// BandNames returns the spec's bands in order of frequency, joined for
// a sentence, such as "2.4GHz and 5GHz". The order that the manifest
// lists them in has no meaning. It returns "" when the spec names none.
func (w WirelessSpec) BandNames() string {
	var names []string
	for _, band := range RadioBands {
		if slices.Contains(w.Bands, band) {
			names = append(names, string(band))
		}
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

// SecurityOrDefault returns the security of the spec, or wpa-psk when
// it is unset. The CRD sets the same default, but a manifest from an
// install stick never passes through the API server.
func (w WirelessSpec) SecurityOrDefault() WirelessSecurity {
	if w.Security == "" {
		return WirelessWPAPSK
	}
	return w.Security
}

// maxSSIDOctets is the largest SSID that the 802.11 SSID element
// allows. It counts octets, not characters.
const maxSSIDOctets = 32

// isControlByte reports whether r is a C0 control character or DEL.
func isControlByte(r rune) bool {
	return r < 0x20 || r == 0x7f
}

func (w WirelessSpec) validate(name string) error {
	// The SSID must name a file in /etc/liken/psk. An empty name, "."
	// and ".." name directories, and a slash names a file outside it.
	switch {
	case w.SSID == "":
		return fmt.Errorf("interface %s declares a wireless network with no ssid, and the ssid is both the network name and the name of its passphrase file in /etc/liken/psk", name)
	case w.SSID == "." || w.SSID == "..":
		return fmt.Errorf("interface %s declares the ssid %q, which is a directory name, so it cannot name a passphrase file in /etc/liken/psk", name, w.SSID)
	case strings.Contains(w.SSID, "/"):
		return fmt.Errorf("interface %s declares the ssid %q, which has a path separator, so it names a file outside /etc/liken/psk", name, w.SSID)
	// 802.11 allows any octet in an SSID, but a newline would split
	// the SSID's line in the facts tree and in the generated
	// supplicant configuration, and a NUL would end the passphrase
	// path early.
	case strings.ContainsFunc(w.SSID, isControlByte):
		return fmt.Errorf("interface %s declares the ssid %q, which has a control byte, and an ssid may hold printable characters only", name, w.SSID)
	}
	if len(w.SSID) > maxSSIDOctets {
		return fmt.Errorf("interface %s declares an ssid of %d octets, and 802.11 allows at most %d",
			name, len(w.SSID), maxSSIDOctets)
	}
	// Init has no supplicant setting for an unknown value, and on the
	// machine the join would fail with no shell to look into it. So
	// validate refuses the value before the spec reaches the machine.
	switch w.Security {
	case "", WirelessWPAPSK, WirelessWPA3SAE, WirelessOpen:
	default:
		return fmt.Errorf("interface %s declares the security %q, and the allowed values are %s, %s, and %s",
			name, w.Security, WirelessWPAPSK, WirelessWPA3SAE, WirelessOpen)
	}
	return w.validateBands(name)
}

func (w WirelessSpec) validateBands(name string) error {
	// A manifest that leaves the field out gives a nil list.
	if w.Bands != nil && len(w.Bands) == 0 {
		return fmt.Errorf("interface %s declares an empty list of bands, which allows no bands, so list one or remove the field to use every band", name)
	}
	for i, band := range w.Bands {
		if !slices.Contains(RadioBands, band) {
			return fmt.Errorf("interface %s declares the band %q, and the allowed values are %s, %s, and %s",
				name, band, Band24GHz, Band5GHz, Band6GHz)
		}
		if slices.Contains(w.Bands[:i], band) {
			return fmt.Errorf("interface %s declares the band %s twice, so remove one of them", name, band)
		}
	}
	// 802.11 does not allow an open network on 6 GHz, so this radio
	// could never join.
	if w.Security == WirelessOpen && slices.Equal(w.Bands, []RadioBand{Band6GHz}) {
		return fmt.Errorf("interface %s declares security %s with %s as its only band, and 802.11 allows no open network on that band, so add another band or set security to %s",
			name, WirelessOpen, Band6GHz, WirelessWPA3SAE)
	}
	return nil
}
