package reads

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Value gives the JSON form of a value of SQLite: nil, an int64, a float64, a
// string, or a []byte for a blob. A blob, an infinity, and a text that is not
// UTF-8 are an object with their type, in the form that the table liken_lost
// has. A real number always has a decimal point or an exponent, so that it
// does not read as an integer.
func Value(v any) json.RawMessage {
	switch v := v.(type) {
	case int64:
		return strconv.AppendInt(nil, v, 10)
	case float64:
		if math.IsInf(v, 0) {
			return object("real", fmt.Sprint(v))
		}
		text := strconv.FormatFloat(v, 'g', -1, 64)
		if !strings.ContainsAny(text, ".e") {
			text += ".0"
		}
		return json.RawMessage(text)
	case string:
		if !utf8.ValidString(v) {
			return object("text", hex.EncodeToString([]byte(v)))
		}
		return quoted(v)
	case []byte:
		return object("blob", hex.EncodeToString(v))
	}
	return json.RawMessage("null")
}

func object(kind, value string) json.RawMessage {
	return json.RawMessage(`{"` + kind + `":"` + value + `"}`)
}

func quoted(text string) json.RawMessage {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(text) // A string always has a JSON form.
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// Text gives the text of a value from Value for a person, and reports whether
// there is one, because NULL has none. A blob is the literal that SQL has for
// it.
func Text(value json.RawMessage) (text string, some bool, err error) {
	switch {
	case len(value) == 0:
		return "", false, fmt.Errorf("the pod sent an empty value")
	case string(value) == "null":
		return "", false, nil
	case value[0] == '"':
		err = json.Unmarshal(value, &text)
		return text, true, err
	case value[0] != '{':
		return string(value), true, nil
	}
	var typed struct {
		Blob *string `json:"blob"`
		Real string  `json:"real"`
		Text string  `json:"text"`
	}
	if err := json.Unmarshal(value, &typed); err != nil {
		return "", false, err
	}
	switch {
	case typed.Blob != nil:
		return "x'" + *typed.Blob + "'", true, nil
	case typed.Real != "":
		return typed.Real, true, nil
	}
	raw, err := hex.DecodeString(typed.Text)
	return string(raw), true, err
}
