package recording

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/liken-sh/liken/studio-operator/studio"
)

// The programs in Rust have types of their own for the same objects. The files have an
// object with every field of each CRD (tests/objects/main.rs), and both sides have to
// write what they read.
func TestTheTypesOfBothLanguagesWriteTheSameObject(t *testing.T) {
	studioParts := []string{"spec", "status"} // The Go types of a Studio have less metadata.
	cases := []struct {
		kind  string
		typed any
		parts []string
	}{
		{Kind, &Recording{}, []string{"apiVersion", "kind", "metadata", "spec", "status"}},
		{RecorderKind, &Recorder{}, []string{"apiVersion", "kind", "metadata", "spec", "status"}},
		{SongKind, &Song{}, []string{"apiVersion", "kind", "metadata", "spec", "status"}},
		{studio.StudioKind, &studio.Studio{}, studioParts},
		{studio.MixerKind, &studio.Mixer{}, studioParts},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			example, err := os.ReadFile("testdata/objects/" + c.kind + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var want, got map[string]any
			if err := json.Unmarshal(example, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.NewDecoder(bytes.NewReader(example)).Decode(c.typed); err != nil {
				t.Fatal(err)
			}
			written, err := json.Marshal(c.typed)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(written, &got); err != nil {
				t.Fatal(err)
			}
			for _, part := range c.parts {
				if !reflect.DeepEqual(got[part], want[part]) {
					t.Errorf("the %s of the %s comes out as\n%v\nwant\n%v", part, c.kind, got[part], want[part])
				}
			}
		})
	}
}
