package client

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// missing returns the name of the first field of an answer's type that the
// text doesn't have, or an empty string. A client and a server of different
// versions can disagree on a field. Without this check, the client would
// read a right ascension that isn't there as 0, and a mount would go there.
//
// A field with the tag `sky:"nullable"` can be null, and has to be there
// too. Every other field needs a value.
func missing(text []byte, answer reflect.Type) (string, error) {
	switch {
	case answer.Kind() == reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(text, &items); err != nil {
			return "", err
		}
		for i, item := range items {
			if name, err := missing(item, answer.Elem()); name != "" || err != nil {
				return fmt.Sprintf("[%d].%s", i, name), err
			}
		}
		return "", nil
	case answer.Kind() != reflect.Struct || answer == reflect.TypeFor[time.Time]():
		return "", nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(text, &fields); err != nil {
		return "", err
	}
	for field := range answer.Fields() {
		// The fields of an embedded struct are in the same JSON object.
		if field.Anonymous {
			if name, err := missing(text, field.Type); name != "" || err != nil {
				return name, err
			}
			continue
		}
		name := field.Tag.Get("json")
		value, there := fields[name]
		null := string(value) == "null"
		if !there || null && field.Tag.Get("sky") != "nullable" {
			return name, nil
		}
		if null {
			continue
		}
		if inner, err := missing(value, field.Type); inner != "" || err != nil {
			return strings.Replace(name+"."+inner, ".[", "[", 1), err
		}
	}
	return "", nil
}
