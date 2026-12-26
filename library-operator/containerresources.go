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
// holds thirteen containers, so the requests decide whether the pod fits a
// small node at all. The limit is the ceiling the kernel kills the
// container at. There is no CPU limit anywhere, because a limit only
// throttles a decode that the volume already bounds.

import (
	"strconv"

	"k8s.io/apimachinery/pkg/api/resource"
)

// The memory a Go container keeps free below its limit. The heap passes
// the soft limit by a little before a collection ends, and the kernel
// charges the container for memory the runtime does not count: that of
// SQLite, and the directory and inode caches of a walk.
const goMemoryHeadroom = "64Mi"

// What the build gives one container: the CPU and memory it asks for,
// and the memory it may take.
type containerNumbers struct {
	cpu    string
	memory string
	limit  string
}

// A container's row: the build's numbers, and the field of
// spec.containers that carries this container's own numbers. The two live
// in one row, so a container cannot be added to the table without the
// field that changes it, or the other way round.
type containerRow struct {
	numbers containerNumbers
	named   func(LibraryContainers) ContainerResources
}

// containerRows is the number of every container a Library's Jobs run, by
// the container's name in the pod. A name that is not here is a container
// that this operator does not build.
var containerRows = map[string]containerRow{
	scannerContainer: {
		containerNumbers{scannerCPURequest, walkMemoryRequest, walkMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Scan }},
	factProbe: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, probeMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Probe }},
	arrivalContainerName: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Arrival }},
	factIdentity: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Identity }},
	nfoContainerName: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.NFO }},
	artContainerName: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, artMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Art }},
	trailerContainerName: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Trailer }},
	marksContainerName: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Marks }},
	colorContainerName: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, colorMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Color }},
	dialogueContainerName: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, dialogueMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Dialogue }},
	contributorsContainerName: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Contributors }},
	trailerFileContainerName: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, trailersMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.TrailerFiles }},
	closeMode: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Close }},
	cleanupContainer: {
		containerNumbers{scannerCPURequest, scannerMemoryRequest, scannerMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Cleanup }},

	factTrickplay: {
		containerNumbers{trickplayCPURequest, workerMemoryRequest, trickplayMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Trickplay }},
	factAppearances: {
		containerNumbers{appearancesCPURequest, workerMemoryRequest, appearancesMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Appearances }},
	factTitles: {
		containerNumbers{titlesCPURequest, workerMemoryRequest, titlesMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.Titles }},
	titlesFitMode: {
		containerNumbers{titlesFitCPURequest, workerMemoryRequest, titlesFitMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.TitlesFit }},
	titlesPlaceMode: {
		containerNumbers{titlesPlaceCPURequest, scannerMemoryRequest, titlesPlaceMemoryLimit},
		func(c LibraryContainers) ContainerResources { return c.TitlesPlace }},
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
// named for the container in the pod. Those of the Library's Job are
// the containers of one pod: the walk, its phases, and the close.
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
	Color        ContainerResources `json:"color,omitzero"`
	Dialogue     ContainerResources `json:"dialogue,omitzero"`
	Contributors ContainerResources `json:"contributors,omitzero"`
	TrailerFiles ContainerResources `json:"trailer-files,omitzero"`
	Close        ContainerResources `json:"close,omitzero"`
	Cleanup      ContainerResources `json:"cleanup,omitzero"`
	Trickplay    ContainerResources `json:"trickplay,omitzero"`
	Appearances  ContainerResources `json:"appearances,omitzero"`
	Titles       ContainerResources `json:"titles,omitzero"`
	TitlesFit    ContainerResources `json:"titles-fit,omitzero"`
	TitlesPlace  ContainerResources `json:"titles-place,omitzero"`
}

// containerResources is what one container of this Library's Jobs asks for
// and may take: the Library's own numbers where it names them, and the
// build's where it does not.
func (s LibrarySpec) containerResources(name string) ResourceRequirements {
	row, known := containerRows[name]
	if !known {
		// Only a name this program builds reaches here, so a miss is a
		// fault in the program and not in a Library.
		panic("library-operator: no default resources for container " + name)
	}
	numbers, named := row.numbers, row.named(s.Containers)
	request, limit := firstNumber(named.Requests.Memory, numbers.memory), firstNumber(named.Limits.Memory, numbers.limit)
	// A Library that was made before the build's request grew can name a smaller
	// limit alone, and the API server refuses a request above the limit.
	asked, err := resource.ParseQuantity(request)
	allowed, unread := resource.ParseQuantity(limit)
	if err == nil && unread == nil && asked.Cmp(allowed) > 0 {
		request = limit
	}
	return ResourceRequirements{
		Requests: map[string]string{"cpu": firstNumber(named.Requests.CPU, numbers.cpu), "memory": request},
		Limits:   map[string]string{"memory": limit},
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
// take, which is GOMEMLIMIT: 64Mi under the limit.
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
