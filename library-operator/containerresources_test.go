package main

// What these tests read: what each container of a Library's Jobs asks for
// and may take, the numbers a Library names in spec.containers, and the
// soft limit that follows a memory limit.

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"k8s.io/apimachinery/pkg/api/resource"
)

// The resources of one container of a pod, and a failure where the pod
// holds no such container.
func resourcesOf(t *testing.T, containers []Container, name string) ResourceRequirements {
	t.Helper()
	for _, container := range containers {
		if container.Name == name {
			return container.Resources
		}
	}
	t.Fatalf("the pod holds no container %q: %v", name, containerNamesOf(containers))
	return ResourceRequirements{}
}

// The names of a pod's containers, for a failure's message.
func containerNamesOf(containers []Container) []string {
	names := []string{}
	for _, container := range containers {
		names = append(names, container.Name)
	}
	return names
}

// The value of one environment variable of a container, and empty where the
// container holds none.
func envValueOf(containers []Container, container, variable string) string {
	for _, held := range containers {
		if held.Name != container {
			continue
		}
		for _, env := range held.Env {
			if env.Name == variable {
				return env.Value
			}
		}
	}
	return ""
}

// The pod of a walk Job, with the agent and every container a walk builds:
// the sources serve the phases, so the art and the trailer files are there
// as well as the walk's own containers.
func testWalkContainers(library *Library) []Container {
	library.Spec.Trailers.Enabled = true
	template := testEnrichJob(library, "", readyProvider("tmdb", "house"),
		providerOfBlock("intros", providerBlockTheIntroDB),
		providerOfBlock("peertube", providerBlockPeerTube)).Spec.Template
	return slices.Concat(template.Spec.InitContainers, template.Spec.Containers)
}

// A Library that names nothing in spec.containers builds the numbers this
// operator's build carries, so the field changes nothing until a person
// uses it.
func TestALibraryThatNamesNothingBuildsTheBuildsNumbers(t *testing.T) {
	containers := testWalkContainers(studioMovies())
	for _, want := range []struct {
		container string
		cpu       string
		memory    string
		limit     string
	}{
		{scannerContainer, "10m", "32Mi", "128Mi"},
		{factProbe, "10m", "32Mi", "512Mi"},
		{artContainerName, "10m", "32Mi", "256Mi"},
		{trailerFileContainerName, "10m", "32Mi", "256Mi"},
		{closeMode, "10m", "32Mi", "64Mi"},
		{catalogContainer, "10m", "64Mi", "1Gi"},
	} {
		resources := resourcesOf(t, containers, want.container)
		if got := resources.Requests["cpu"]; got != want.cpu {
			t.Errorf("%s asks for %q of cpu, want %q", want.container, got, want.cpu)
		}
		if got := resources.Requests["memory"]; got != want.memory {
			t.Errorf("%s asks for %q of memory, want %q", want.container, got, want.memory)
		}
		if got := resources.Limits["memory"]; got != want.limit {
			t.Errorf("%s may take %q of memory, want %q", want.container, got, want.limit)
		}
	}
}

// The soft limit of a Go container is 32Mi under its memory limit, which is
// what the scan and the close containers were set by hand before a Library
// could change them.
func TestTheSoftLimitSits32MiUnderTheMemoryLimit(t *testing.T) {
	containers := testWalkContainers(studioMovies())
	for _, want := range []struct{ container, soft string }{
		{scannerContainer, "96MiB"},
		{closeMode, "32MiB"},
	} {
		if got := envValueOf(containers, want.container, goMemoryLimitVariable); got != want.soft {
			t.Errorf("%s has %s=%q, want %q", want.container, goMemoryLimitVariable, got, want.soft)
		}
	}
	// A container that is not Go takes no soft limit, and neither does one
	// whose limit leaves no room for the headroom.
	if got := envValueOf(containers, factProbe, goMemoryLimitVariable); got != "" {
		t.Errorf("the probe has %s=%q, want none", goMemoryLimitVariable, got)
	}
}

// A Library's numbers reach the pod of its Job, and the soft limit follows
// the limit it names.
func TestALibrarysNumbersReachItsJob(t *testing.T) {
	library := studioMovies()
	library.Spec.Containers.Scan = ContainerResources{
		Requests: ContainerRequests{CPU: "20m", Memory: "64Mi"},
		Limits:   ContainerLimits{Memory: "256Mi"},
	}
	library.Spec.Containers.Catalog = ContainerResources{Limits: ContainerLimits{Memory: "2Gi"}}

	containers := testWalkContainers(library)
	scan := resourcesOf(t, containers, scannerContainer)
	if scan.Requests["cpu"] != "20m" || scan.Requests["memory"] != "64Mi" {
		t.Errorf("the scan asks for %v, want 20m and 64Mi", scan.Requests)
	}
	if scan.Limits["memory"] != "256Mi" {
		t.Errorf("the scan may take %v, want 256Mi", scan.Limits["memory"])
	}
	if got := envValueOf(containers, scannerContainer, goMemoryLimitVariable); got != "224MiB" {
		t.Errorf("the scan has %s=%q, want 224MiB", goMemoryLimitVariable, got)
	}
	if got := resourcesOf(t, containers, catalogContainer).Limits["memory"]; got != "2Gi" {
		t.Errorf("the agent may take %q, want 2Gi", got)
	}
	// The containers the Library does not name keep the build's numbers.
	if got := resourcesOf(t, containers, factProbe).Limits["memory"]; got != "512Mi" {
		t.Errorf("the probe may take %q, want the build's 512Mi", got)
	}
}

// A limit that leaves less room than the headroom takes no soft limit, so
// the kernel's limit alone bounds the container.
func TestALimitWithNoRoomTakesNoSoftLimit(t *testing.T) {
	library := studioMovies()
	library.Spec.Containers.Close = ContainerResources{Limits: ContainerLimits{Memory: "48Mi"}}

	containers := testWalkContainers(library)
	if got := resourcesOf(t, containers, closeMode).Limits["memory"]; got != "48Mi" {
		t.Fatalf("the close may take %q, want 48Mi", got)
	}
	if got := envValueOf(containers, closeMode, goMemoryLimitVariable); got != "" {
		t.Errorf("the close has %s=%q, want none", goMemoryLimitVariable, got)
	}
}

// A Library's numbers reach every Job it starts, not only its own pod: the
// heavy workers, the two Jobs of the end-titles model, and the cleanup Job
// of a deleted Library.
func TestALibrarysNumbersReachEveryJobItStarts(t *testing.T) {
	for _, family := range []struct {
		container  string
		set        func(*LibraryContainers, ContainerResources)
		containers func(*Library) []Container
	}{
		{factTrickplay,
			func(c *LibraryContainers, r ContainerResources) { c.Trickplay = r },
			func(l *Library) []Container {
				return factWorkerPod(l, trickplayWorker, testJobImages, testJobBus, "", libraryRun{}).Spec.Containers
			}},
		{factAppearances,
			func(c *LibraryContainers, r ContainerResources) { c.Appearances = r },
			func(l *Library) []Container {
				return factWorkerPod(l, appearancesWorker, testJobImages, testJobBus, "", libraryRun{}).Spec.Containers
			}},
		{factTitles,
			func(c *LibraryContainers, r ContainerResources) { c.Titles = r },
			func(l *Library) []Container {
				return factWorkerPod(l, titlesWorker, testJobImages, testJobBus, "", libraryRun{}).Spec.Containers
			}},
		{titlesFitMode,
			func(c *LibraryContainers, r ContainerResources) { c.TitlesFit = r },
			func(l *Library) []Container {
				return buildTitlesFitJob(l, testJobImages, testJobBus, titlesMarked{}, testNow).Spec.Template.Spec.Containers
			}},
		{titlesPlaceMode,
			func(c *LibraryContainers, r ContainerResources) { c.TitlesPlace = r },
			func(l *Library) []Container {
				return buildTitlesPlaceJob(l, testJobImages, testJobBus, nil, syncTarget{}, testNow,
					titlesReadings{}, testNow).Spec.Template.Spec.Containers
			}},
		{cleanupContainer,
			func(c *LibraryContainers, r ContainerResources) { c.Cleanup = r },
			func(l *Library) []Container {
				return buildCleanupJob(l, testScannerImage, testCorrosionImage).Spec.Template.Spec.Containers
			}},
	} {
		t.Run(family.container, func(t *testing.T) {
			library := studioMovies()
			family.set(&library.Spec.Containers, ContainerResources{
				Requests: ContainerRequests{CPU: "20m", Memory: "48Mi"},
				Limits:   ContainerLimits{Memory: "96Mi"},
			})
			resources := resourcesOf(t, family.containers(library), family.container)
			if resources.Requests["cpu"] != "20m" || resources.Requests["memory"] != "48Mi" {
				t.Errorf("the container asks for %v, want 20m and 48Mi", resources.Requests)
			}
			if got := resources.Limits["memory"]; got != "96Mi" {
				t.Errorf("the container may take %q, want 96Mi", got)
			}
		})
	}
}

// The table holds every container this operator builds, and nothing else.
// A name the CRD offers and the operator does not build would do nothing,
// and a container the CRD does not name could not be changed.
func TestTheCRDNamesEveryContainerTheOperatorRuns(t *testing.T) {
	properties := schemaField(t, librarySchema(t), "schema", "openAPIV3Schema", "properties",
		"spec", "properties", "containers", "properties").(map[string]any)

	named := slices.Sorted(maps.Keys(properties))
	built := slices.Sorted(maps.Keys(containerDefaults))
	if !slices.Equal(named, built) {
		t.Errorf("the CRD names %v, want the containers the operator builds: %v", named, built)
	}
}

// A container's field in the CRD states the numbers the build uses, so a
// person who runs kubectl explain reads them without opening the
// operator's source. The sentence holds the table's numbers, so a
// measurement that moves fails here until the description moves with it.
func TestTheCRDSaysTheBuildsNumbers(t *testing.T) {
	properties := schemaField(t, librarySchema(t), "schema", "openAPIV3Schema", "properties",
		"spec", "properties", "containers", "properties").(map[string]any)

	for name, numbers := range containerDefaults {
		description, _ := properties[name].(map[string]any)["description"].(string)
		want := "asks for " + numbers.cpu + " of CPU and " + numbers.memory +
			" of memory, and its limit is " + numbers.limit
		if !strings.Contains(description, want) {
			t.Errorf("the %s field does not say %q: %s", name, want, description)
		}
	}
}

// The CRD refuses a memory request above its memory limit on every
// container. Kubernetes refuses such a pod, and a Library would then fail
// every Job it starts with the reason in the Job's events.
func TestEveryContainerRefusesARequestAboveItsLimit(t *testing.T) {
	properties := schemaField(t, librarySchema(t), "schema", "openAPIV3Schema", "properties",
		"spec", "properties", "containers", "properties").(map[string]any)

	for _, name := range slices.Sorted(maps.Keys(properties)) {
		t.Run(name, func(t *testing.T) {
			container := properties[name].(map[string]any)
			for _, field := range [][]string{{"requests", "cpu"}, {"requests", "memory"}, {"limits", "memory"}} {
				property := schemaField(t, container, "properties", field[0], "properties", field[1]).(map[string]any)
				if property["type"] != "string" {
					t.Errorf("%v reads %+v, want a string", field, property)
				}
			}
			rules, _ := container["x-kubernetes-validations"].([]any)
			if len(rules) != 1 {
				t.Fatalf("rules = %+v, want the one that holds a request under its limit", rules)
			}
			rule := rules[0].(map[string]any)["rule"].(string)

			if allows(t, rule, "1Gi", "512Mi") {
				t.Errorf("the rule %q allows a request of 1Gi over a limit of 512Mi", rule)
			}
			if !allows(t, rule, "512Mi", "1Gi") {
				t.Errorf("the rule %q refuses a request of 512Mi under a limit of 1Gi", rule)
			}
			if !allows(t, rule, "1Gi", "1Gi") {
				t.Errorf("the rule %q refuses a request of 1Gi at a limit of 1Gi", rule)
			}
			if !allows(t, rule, "", "") {
				t.Errorf("the rule %q refuses a container that names neither", rule)
			}
			if !allows(t, rule, "1Gi", "") {
				t.Errorf("the rule %q refuses a request with no limit named", rule)
			}
		})
	}
}

// allows evaluates one of the CRD's rules over a container that asks for
// request and may take limit, either of which may be empty.
func allows(t *testing.T, rule, request, limit string) bool {
	t.Helper()
	env, err := cel.NewEnv(cel.Variable("self", cel.DynType),
		cel.Function("quantity", cel.Overload("quantity_string", []*cel.Type{cel.StringType},
			cel.IntType, cel.UnaryBinding(quantityOf))))
	if err != nil {
		t.Fatal(err)
	}
	ast, issues := env.Compile(rule)
	if issues.Err() != nil {
		t.Fatalf("compiling %q: %v", rule, issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := program.Eval(map[string]any{"self": containerWith(request, limit)})
	if err != nil {
		t.Fatalf("evaluating %q: %v", rule, err)
	}
	return out.Value() == true
}

// quantityOf is the API server's quantity() function, which reads the text
// of a Kubernetes quantity as its count of bytes.
func quantityOf(value ref.Val) ref.Val {
	text, ok := value.Value().(string)
	if !ok {
		return types.NewErr("quantity: %v is no string", value)
	}
	amount, err := resource.ParseQuantity(text)
	if err != nil {
		return types.NewErr("quantity: %v", err)
	}
	return types.Int(amount.Value())
}

// The self a rule reads: a container with the request and the limit that
// are named, and the fields that are not named left out.
func containerWith(request, limit string) map[string]any {
	container := map[string]any{}
	if request != "" {
		container["requests"] = map[string]any{"cpu": "10m", "memory": request}
	}
	if limit != "" {
		container["limits"] = map[string]any{"memory": limit}
	}
	return container
}

// The soft limit is written in the units the Go runtime reads, which end in
// B where a Kubernetes quantity's do not.
func TestTheSoftLimitIsWrittenInTheRuntimesUnits(t *testing.T) {
	for _, want := range []struct{ limit, soft string }{
		{"128Mi", "96MiB"},
		{"1Gi", "992MiB"},
		{"64Mi", "32MiB"},
		{"48Mi", ""},
		{"1000M", "966445568"},
	} {
		resources := ResourceRequirements{Limits: map[string]string{"memory": want.limit}}
		if got := goMemoryLimit(resources); got != want.soft {
			t.Errorf("a limit of %s gives %q, want %q", want.limit, got, want.soft)
		}
	}
}
