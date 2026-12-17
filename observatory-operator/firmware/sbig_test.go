package firmware

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liken-sh/liken/observatory-operator/drivers"
)

var sbigFile = filepath.Join("..", "deploy", "firmware", "sbig.yaml")

func TestTheSBIGFirmwareIsCurrent(t *testing.T) {
	want, err := SBIG()
	if err != nil {
		t.Fatalf("generating the Firmware objects: %v", err)
	}
	if *update {
		if err := os.WriteFile(sbigFile, want, 0o644); err != nil {
			t.Fatalf("writing %s: %v", sbigFile, err)
		}
		return
	}
	got, err := os.ReadFile(sbigFile)
	if err != nil {
		t.Fatalf("reading %s: %v", sbigFile, err)
	}
	if string(got) != string(want) {
		t.Errorf("%s does not match what firmware/sbig.go and drivers/generated.go generate. Run make firmware", sbigFile)
	}
}

// Each object loads the file that SBIG's udev rule names for its chip,
// from the image that drives the camera.
func TestEachSBIGChipGetsTheFirmwareOfItsRule(t *testing.T) {
	image := drivers.Registry + "/indi-sbig:" + drivers.Tag
	want := map[string]string{
		"sbig-0d97-0001": image + " fxload -I /usr/lib/firmware/sbigucam.hex -D $(LIKEN_DEVICE)",
		"sbig-0d97-0002": image + " fxload -I /usr/lib/firmware/sbiglcam.hex -D $(LIKEN_DEVICE)",
		"sbig-0d97-0003": image + " fxload -t fx2 -I /usr/lib/firmware/sbigfcam.hex -D $(LIKEN_DEVICE)",
	}
	got := map[string]string{}
	for _, object := range objectsIn(t, sbigFile) {
		got[object.Metadata.Name] = object.Spec.Upload.Image + " " + strings.Join(object.Spec.Upload.Command, " ")
	}
	if !maps.Equal(got, want) {
		t.Errorf("the objects run %v, want %v", got, want)
	}
}
