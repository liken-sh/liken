package main

// containerresources.go is what each container of a Library's Jobs asks
// for and may take: the numbers the operator's build uses, the Library's
// overrides of them (spec.containers), and the soft limit that follows a
// memory limit.
//
// The numbers are measurements of what each container held on a real
// volume, so they live here and not in the CRD's defaults. A default
// written into the CRD is frozen into every Library when the object is
// created, and a Library that overrides nothing should take a better
// number when the operator is bumped.
//
// The request is what the scheduler places the pod by, and a Job's pod
// holds twelve containers, so the requests decide whether the pod fits a
// small node at all. The limit is the ceiling the kernel kills the
// container at. There is no CPU limit anywhere, because a limit only
// throttles a decode that the volume already bounds.

import (
	"strconv"

	"k8s.io/apimachinery/pkg/api/resource"
)

// The memory a Go container keeps free below its limit. The heap passes
// the soft limit by a little before a collection ends, and the kernel
// charges the container for memory the runtime does not count, such as
// the directory and inode caches of a walk.
const goMemoryHeadroom = "32Mi"

// What the build gives one container: the CPU and memory it asks for,
// and the memory it may take.
type containerNumbers struct {
	cpu    string
	memory string
	limit  string
}

// containerDefaults is the number of every container a Library's Jobs
// run, by the container's name in the pod. A name that is not here is a
// container that this operator does not build.
var containerDefaults = map[string]containerNumbers{
	scannerContainer:          {scannerCPURequest, scannerMemoryRequest, walkMemoryLimit},
	factProbe:                 {scannerCPURequest, scannerMemoryRequest, probeMemoryLimit},
	arrivalContainerName:      {scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
	factIdentity:              {scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
	nfoContainerName:          {scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
	artContainerName:          {scannerCPURequest, scannerMemoryRequest, artMemoryLimit},
	trailerContainerName:      {scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
	marksContainerName:        {scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
	contributorsContainerName: {scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
	trailerFileContainerName:  {scannerCPURequest, scannerMemoryRequest, trailersMemoryLimit},
	closeMode:                 {scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
	catalogContainer:          {catalogCPURequest, catalogMemoryRequest, libraryJobAgentMemoryLimit},
	cleanupContainer:          {scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},

	factTrickplay:   {trickplayCPURequest, scannerMemoryRequest, trickplayMemoryLimit},
	factAppearances: {appearancesCPURequest, scannerMemoryRequest, appearancesMemoryLimit},
	factTitles:      {titlesCPURequest, scannerMemoryRequest, titlesMemoryLimit},
	titlesFitMode:   {titlesFitCPURequest, scannerMemoryRequest, titlesFitMemoryLimit},
	titlesPlaceMode: {titlesPlaceCPURequest, scannerMemoryRequest, titlesPlaceMemoryLimit},
}

// ContainerResources is one container's share, as a Library names it. A
// field the Library leaves out keeps the number the operator's build
// uses.
type ContainerResources struct {
	Requests ContainerRequests `json:"requests,omitzero"`
	Limits   ContainerLimits   `json:"limits,omitzero"`
}

// ContainerRequests is the CPU and the memory a container asks for, which
// is what the scheduler places its pod by.
type ContainerRequests struct {
	CPU    string `json:"cpu,omitempty"`
	Memory string `json:"memory,omitempty"`
}

// ContainerLimits is the memory a container may take, which is the
// ceiling the kernel kills it at. There is no CPU limit, because a CPU
// limit only throttles a decode.
type ContainerLimits struct {
	Memory string `json:"memory,omitempty"`
}

// LibraryContainers is the containers a Library's own Jobs run, each field
// named for the container in the pod. The twelve of the Library's Job are
// the containers of one pod: the walk, its phases, and the catalog agent.
// The rest are the containers of the Jobs that run beside it.
type LibraryContainers struct {
	Scan         ContainerResources `json:"scan,omitzero"`
	Probe        ContainerResources `json:"probe,omitzero"`
	Arrival      ContainerResources `json:"arrival,omitzero"`
	Identity     ContainerResources `json:"identity,omitzero"`
	NFO          ContainerResources `json:"nfo,omitzero"`
	Art          ContainerResources `json:"art,omitzero"`
	Trailer      ContainerResources `json:"trailer,omitzero"`
	Marks        ContainerResources `json:"marks,omitzero"`
	Contributors ContainerResources `json:"contributors,omitzero"`
	TrailerFiles ContainerResources `json:"trailer-files,omitzero"`
	Close        ContainerResources `json:"close,omitzero"`
	Catalog      ContainerResources `json:"catalog,omitzero"`
	Cleanup      ContainerResources `json:"cleanup,omitzero"`
	Trickplay    ContainerResources `json:"trickplay,omitzero"`
	Appearances  ContainerResources `json:"appearances,omitzero"`
	Titles       ContainerResources `json:"titles,omitzero"`
	TitlesFit    ContainerResources `json:"titles-fit,omitzero"`
	TitlesPlace  ContainerResources `json:"titles-place,omitzero"`
}

// of is the Library's numbers for one container, by the container's name.
func (c LibraryContainers) of(name string) ContainerResources {
	switch name {
	case scannerContainer:
		return c.Scan
	case factProbe:
		return c.Probe
	case arrivalContainerName:
		return c.Arrival
	case factIdentity:
		return c.Identity
	case nfoContainerName:
		return c.NFO
	case artContainerName:
		return c.Art
	case trailerContainerName:
		return c.Trailer
	case marksContainerName:
		return c.Marks
	case contributorsContainerName:
		return c.Contributors
	case trailerFileContainerName:
		return c.TrailerFiles
	case closeMode:
		return c.Close
	case catalogContainer:
		return c.Catalog
	case cleanupContainer:
		return c.Cleanup
	case factTrickplay:
		return c.Trickplay
	case factAppearances:
		return c.Appearances
	case factTitles:
		return c.Titles
	case titlesFitMode:
		return c.TitlesFit
	case titlesPlaceMode:
		return c.TitlesPlace
	}
	return ContainerResources{}
}

// containerResources is what one container of this Library's Jobs asks for
// and may take: the Library's own numbers where it names them, and the
// build's where it does not.
func (s LibrarySpec) containerResources(name string) ResourceRequirements {
	numbers, known := containerDefaults[name]
	if !known {
		// Only a name this program builds reaches here, so a miss is a
		// fault in the program and not in a Library.
		panic("library-operator: no default resources for container " + name)
	}
	named := s.Containers.of(name)
	return ResourceRequirements{
		Requests: map[string]string{
			"cpu":    firstNumber(named.Requests.CPU, numbers.cpu),
			"memory": firstNumber(named.Requests.Memory, numbers.memory),
		},
		Limits: map[string]string{"memory": firstNumber(named.Limits.Memory, numbers.limit)},
	}
}

// firstNumber is the number a Library names, or the build's where it names
// none.
func firstNumber(named, build string) string {
	if named != "" {
		return named
	}
	return build
}

// withGoMemoryLimit adds the soft limit that follows a container's memory
// limit, where the limit leaves room for it.
func withGoMemoryLimit(env []EnvVar, resources ResourceRequirements) []EnvVar {
	soft := goMemoryLimit(resources)
	if soft == "" {
		return env
	}
	return append(env, EnvVar{Name: goMemoryLimitVariable, Value: soft})
}

// goMemoryLimit is the soft limit a Go container gets for the memory it may
// take, which is GOMEMLIMIT: 32Mi under the limit, as scan and close were
// set by hand before a Library could change them.
//
// A limit that leaves less room than the headroom gets no soft limit at
// all. GOMEMLIMIT counts only what the runtime manages, so a soft limit at
// half the container's limit would make the collector work far harder than
// the kernel's limit requires.
func goMemoryLimit(resources ResourceRequirements) string {
	limit, err := resource.ParseQuantity(resources.Limits["memory"])
	if err != nil {
		return ""
	}
	headroom := resource.MustParse(goMemoryHeadroom)
	soft := limit.DeepCopy()
	soft.Sub(headroom)
	if soft.Cmp(headroom) < 0 {
		return ""
	}
	// GOMEMLIMIT takes a byte count or a suffix the runtime knows, and the
	// runtime's suffixes end in B where a Kubernetes quantity's do not: the
	// runtime reads 96MiB and refuses 96Mi.
	return runtimeBytes(soft.Value())
}

// runtimeBytes writes a byte count in the units the Go runtime reads, and
// as a plain count of bytes when no unit divides it evenly.
func runtimeBytes(bytes int64) string {
	for _, unit := range []struct {
		size   int64
		suffix string
	}{
		{1 << 40, "TiB"},
		{1 << 30, "GiB"},
		{1 << 20, "MiB"},
		{1 << 10, "KiB"},
	} {
		if bytes%unit.size == 0 {
			return strconv.FormatInt(bytes/unit.size, 10) + unit.suffix
		}
	}
	return strconv.FormatInt(bytes, 10)
}
