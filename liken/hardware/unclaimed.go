package hardware

// This file builds the unclaimed report. It judges which undriven
// devices are worth an operator's attention, and states what would
// fix each one.
//
// Not every driverless device is a problem. Sysfs contains many
// devices that legitimately have no driver, such as bridges, stubs,
// and firmware-described devices. A report that listed all of them
// would hide the one entry that matters, such as a plugged-in disk
// that nobody can use, among entries that nobody can act on. The
// filter is actionability. A device appears in the report exactly
// when some loadable module in the kernel build could drive it,
// because that is exactly when an edit to spec.modules, or a release
// that ships the module, would change something.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/liken-sh/liken/liken/machine"
)

// Catalog holds everything needed to judge a device. It holds the
// kernel build's complete alias table, which lists the modules that
// could drive a device. It holds the shipped set, which lists which
// of those modules this image carries. It holds the builtin set,
// which lists the drivers that are resident in vmlinuz and need no
// loading. It optionally holds the PCI naming database. Init writes
// the module catalog at boot. The operator loads that catalog and
// supplies its own PCI names when it reads the buses.
type Catalog struct {
	Aliases *AliasTable
	Shipped map[string]bool
	Builtin map[string]bool
	PCI     *PCIIDs
}

// LoadCatalog needs every depmod index used to make a recommendation.
// Only the PCI names are optional. A missing name falls back to the ID.
func LoadCatalog(moduleDir, pciIDsPath string) (*Catalog, error) {
	aliases, err := LoadAliasTable(filepath.Join(moduleDir, "modules.alias"))
	if err != nil {
		return nil, err
	}
	builtin, err := moduleIndex(filepath.Join(moduleDir, "modules.builtin"), false)
	if err != nil {
		return nil, err
	}
	paths, err := moduleIndex(filepath.Join(moduleDir, "modules.dep"), true)
	if err != nil {
		return nil, err
	}
	shipped := make(map[string]bool)
	indexed := make(map[string]bool)
	for path := range paths {
		module := moduleName(path)
		indexed[module] = true
		// A composed image may omit the file but keep the full index.
		// Only a missing file establishes absence.
		file := filepath.Join(moduleDir, path)
		info, err := os.Stat(file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular module file", file)
		}
		shipped[module] = true
	}
	resident := make(map[string]bool)
	for path := range builtin {
		resident[moduleName(path)] = true
	}
	for _, alias := range aliases.entries {
		key := strings.ReplaceAll(alias.Module, "-", "_")
		if !indexed[key] && !resident[key] {
			return nil, fmt.Errorf("%s in modules.alias is missing from modules.dep and modules.builtin", alias.Module)
		}
	}
	names, _ := LoadPCIIDs(pciIDsPath)
	return &Catalog{Aliases: aliases, Shipped: shipped, Builtin: resident, PCI: names}, nil
}

func moduleName(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".zst")
	return strings.ReplaceAll(strings.TrimSuffix(name, ".ko"), "-", "_")
}

func moduleIndex(file string, dependencies bool) (map[string]bool, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]bool)
	required := make(map[string]bool)
	for line := range strings.SplitSeq(string(raw), "\n") {
		if line == "" {
			continue
		}
		path, deps, found := strings.Cut(line, ":")
		if found != dependencies || !filepath.IsLocal(path) || filepath.Clean(path) != path ||
			!strings.HasSuffix(strings.TrimSuffix(path, ".zst"), ".ko") || moduleName(path) == "" {
			return nil, fmt.Errorf("invalid module entry %q in %s", line, file)
		}
		paths[path] = true
		for dep := range strings.FieldsSeq(deps) {
			required[dep] = true
		}
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no modules listed in %s", file)
	}
	for dep := range required {
		if !paths[dep] {
			return nil, fmt.Errorf("no entry for dependency %s in %s", dep, file)
		}
	}
	return paths, nil
}

// Discover walks sysfs for init's boot report. The spec.serio entries
// tell it which serial-line adapters already have a declaration
// (unclaimedserio.go). The operator calls Unclaimed with the devices
// it found while reading the buses for DRA.
func (c *Catalog) Discover(sysRoot string, serio []machine.SerioAttachment) []machine.UnclaimedDevice {
	return c.Unclaimed(DiscoverDevices(sysRoot, c.PCI), serio)
}

// Unclaimed judges a walked device list. Unclaimed reports a device
// when nothing drives it, and at least one loadable module's alias
// patterns match its fingerprint. Unclaimed excludes candidates that
// are already built into the kernel, because they are resident and
// loading is not the missing step. Unclaimed skips a device with no
// loadable candidate at all, because no action can fix it. Unclaimed
// sorts the result so that the report stays stable across walks. A
// status object that reorders on every read causes watches to fire
// for no reason.
//
// A driven device joins the report in one case: a serial-line adapter
// that works only after an attachment, which no spec.serio entry
// declares (unclaimedserio.go).
func (c *Catalog) Unclaimed(devices []Device, serio []machine.SerioAttachment) []machine.UnclaimedDevice {
	var unclaimed []machine.UnclaimedDevice
	for _, d := range devices {
		if d.Driver != "" {
			if u, ok := unattachedAdapter(d, serio); ok {
				unclaimed = append(unclaimed, u)
			}
			continue
		}
		var candidates, aboard []string
		for _, module := range c.Aliases.Candidates(d.Modalias) {
			key := strings.ReplaceAll(module, "-", "_")
			if c.Builtin[key] {
				continue
			}
			candidates = append(candidates, module)
			if c.Shipped[key] {
				aboard = append(aboard, module)
			}
		}
		if len(candidates) == 0 {
			continue
		}
		unclaimed = append(unclaimed, machine.UnclaimedDevice{
			Modalias:   d.Modalias,
			Bus:        d.Bus,
			Name:       d.Name,
			Class:      d.Class,
			Candidates: candidates,
			Message:    unclaimedMessage(candidates, aboard),
		})
	}
	slices.SortFunc(unclaimed, func(a, b machine.UnclaimedDevice) int {
		if a.Bus != b.Bus {
			return strings.Compare(a.Bus, b.Bus)
		}
		return strings.Compare(a.Modalias, b.Modalias)
	})
	return unclaimed
}

// unclaimedMessage states the fix in words. When the image carries
// a candidate module, the fix is an edit, and the message names only
// the modules that a person can actually declare. On a stock image
// this is every candidate, because the image carries the kernel's
// whole module tree. When the image carries none (a composed image
// can remove modules), the fix is a different image, and the message
// still names the modules, so a person can find an image that
// carries them.
func unclaimedMessage(candidates, aboard []string) string {
	if len(aboard) > 0 {
		return "declare " + strings.Join(aboard, " or ") + " in spec.modules"
	}
	verb := "has neither module"
	if len(candidates) == 1 {
		verb = "does not have it"
	} else if len(candidates) > 2 {
		verb = "has none of them"
	}
	return strings.Join(candidates, " or ") +
		" would drive it, but this image " + verb + ", so use an image that does"
}
