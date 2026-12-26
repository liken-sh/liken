package main

// The volumes a screen pod has beside its libraries: the two Databases, and the
// art its browser scaled. The art is on a claim of the screen's own in a
// namespace with one Catalog, and on an emptyDir in a namespace with none.

import (
	"strconv"
	"strings"
)

// The browser keeps the art it scaled and the index of the dialogue search on
// the node's local disk, in two directories of the volume of this name.
const (
	artCacheVolumeName = "art-cache"
	artCacheMountPath  = "/var/cache/media-browser"
	artCachePath       = artCacheMountPath + "/art"
	dialogueIndexPath  = artCacheMountPath + "/index/dialogue.db"
	// The cap on the emptyDir a screen with no Catalog holds: the
	// browser's own 512 MiB default with room for an atomic write.
	artCacheSizeLimit = "640Mi"
)

// artCacheHeadroom is the part of the volume that the art leaves free: for the
// index, which is there twice while the browser builds a new one, and for the
// temporary file of an atomic write.
const artCacheHeadroom = 1 << 30

// The volume the scaled art is on, which a claim keeps for a screen that
// restarts.
func screenArtVolume(player *Player, catalog *NamespaceCatalog) Volume {
	if catalog == nil {
		return Volume{Name: artCacheVolumeName, EmptyDir: &EmptyDirVolumeSource{
			SizeLimit: artCacheSizeLimit,
		}}
	}
	return Volume{Name: artCacheVolumeName, PersistentVolumeClaim: &PersistentVolumeClaimVolumeSource{
		ClaimName: screenArtClaimName(player.Metadata.Name),
	}}
}

// What the browser is told to keep its art under: the size of the volume less
// the headroom, which takes at most half of a small volume. A screen on the
// emptyDir is told nothing and keeps the browser's own default, and so is a
// screen whose size the operator cannot read.
func artCacheArgs(size string) []string {
	bytes, ok := parseBinaryQuantity(size)
	if !ok || bytes <= 0 {
		return nil
	}
	return []string{"--cache-budget", strconv.FormatInt(bytes-min(artCacheHeadroom, bytes/2), 10)}
}

// The binary suffixes a Kubernetes quantity carries. The operator reads
// a size for its bytes here and nowhere else, so this is the whole of
// what it parses.
var binaryQuantityUnits = []struct {
	suffix string
	scale  int64
}{
	{"Ki", 1 << 10},
	{"Mi", 1 << 20},
	{"Gi", 1 << 30},
	{"Ti", 1 << 40},
}

// The bytes a quantity names. A plain integer is bytes. A decimal
// suffix or an exponent is refused rather than guessed at, and the
// caller then passes no budget.
func parseBinaryQuantity(size string) (int64, bool) {
	scale := int64(1)
	for _, unit := range binaryQuantityUnits {
		if digits, found := strings.CutSuffix(size, unit.suffix); found {
			size, scale = digits, unit.scale
			break
		}
	}
	count, err := strconv.ParseInt(size, 10, 64)
	if err != nil {
		return 0, false
	}
	return count * scale, true
}
