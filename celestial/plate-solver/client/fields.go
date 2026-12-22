package client

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// missing returns the name of the first field of an answer's type that the
// text doesn't have, or an empty string. A client and a server of different
// versions can disagree on a field. Without this check, the client would
// read a right ascension that isn't there as 0, and a mount would go there.
//
// A field with the tag `solver:"nullable"` can be null, and has to be there
// too. A field with the tag `when:"solved=true"` has to be there when the
// text has that value for the field solved. Every other field needs a
// value.
func missing(text []byte, answer reflect.Type) (string, error) {
	if answer.Kind() == reflect.Pointer {
		return missing(text, answer.Elem())
	}
	switch answer.Kind() {
	case reflect.Slice:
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
	case reflect.Struct:
	default:
		return "", nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(text, &fields); err != nil {
		return "", err
	}
	for field := range answer.Fields() {
		if other, want, only := strings.Cut(field.Tag.Get("when"), "="); only && string(fields[other]) != want {
			continue
		}
		// The fields of an embedded struct are in the same JSON object.
		if field.Anonymous {
			if name, err := missing(text, field.Type); name != "" || err != nil {
				return name, err
			}
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		value, there := fields[name]
		null := string(value) == "null"
		if !there || null && field.Tag.Get("solver") != "nullable" {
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
