package indi

import (
	"io"
	"unicode/utf8"
)

// xmlText is an io.Reader that replaces with U+FFFD each byte that is
// not part of valid UTF-8, and each character that XML 1.0 forbids.
// encoding/xml fails on both, and a failed decoder would end the
// connection to every device on the server over one stray byte in one
// driver's text, such as a Latin-1 degree sign, or a control character
// from a serial reply. libindi's parser accepts any byte in a text, so
// a driver that sends one works with KStars.
//
// xmlText looks at single characters and not at markup, so some texts
// still make encoding/xml fail and end the connection: a reference to a
// forbidden character such as &#2;, a & that starts no reference that XML
// defines, and a ]]> outside a CDATA section.
type xmlText struct {
	from   io.Reader
	buffer []byte
	// pending holds the leading bytes of a multi-byte character that
	// the end of a read cut off. The next read completes it.
	pending []byte
	out     []byte
	err     error
}

func (v *xmlText) Read(p []byte) (int, error) {
	for len(v.out) == 0 && v.err == nil {
		if v.buffer == nil {
			v.buffer = make([]byte, 32*1024)
		}
		n, err := v.from.Read(v.buffer)
		v.err = err
		data := append(v.pending, v.buffer[:n]...)
		v.pending = nil
		for len(data) > 0 {
			r, size := utf8.DecodeRune(data)
			invalid := r == utf8.RuneError && size == 1
			if invalid && !utf8.FullRune(data) && err == nil {
				v.pending = append([]byte(nil), data...)
				break
			}
			if invalid || !allowedInXML(r) {
				v.out = utf8.AppendRune(v.out, utf8.RuneError)
			} else {
				v.out = append(v.out, data[:size]...)
			}
			data = data[size:]
		}
	}
	if len(v.out) == 0 {
		return 0, v.err
	}
	n := copy(p, v.out)
	v.out = v.out[n:]
	return n, nil
}

// allowedInXML reports whether XML 1.0 allows a character
// (https://www.w3.org/TR/xml/#charsets). DecodeRune never returns a
// surrogate, so the check leaves out that range.
func allowedInXML(r rune) bool {
	return r >= ' ' && r != 0xFFFE && r != 0xFFFF || r == '\t' || r == '\n' || r == '\r'
}
