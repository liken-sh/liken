package main

// What these tests read: what each container of a Library's Jobs asks for
// and may take, the numbers a Library names in spec.containers, and the
// soft limit that follows a memory limit.

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	celibrary "k8s.io/apiserver/pkg/cel/library"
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

// A Library's numbers reach every container of every Job it starts, each
// from its own field of spec.containers. Every field names a different
// limit here, and the fields are found by the JSON name that is the
// container's name, so a row that reads another row's field, a container
// with no field, and a field no container reads all fail.
func TestALibrarysNumbersReachEveryContainerOfEveryJob(t *testing.T) {
	library := studioMovies()
	library.Spec.Trailers.Enabled = true
	want := map[string]string{}
	fields := reflect.ValueOf(&library.Spec.Containers).Elem()
	for at := range fields.NumField() {
		field := fields.Type().Field(at)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		limit := strconv.Itoa(100+at) + "Mi"
		want[name] = limit
		fields.Field(at).FieldByName("Limits").FieldByName("Memory").SetString(limit)
	}

	pods := map[string][]Container{
		"walk": testWalkContainers(library),
		"trickplay": factWorkerPod(library, trickplayWorker, testJobImages, testJobBus, "",
			libraryRun{}).Spec.Containers,
		"appearances": factWorkerPod(library, appearancesWorker, testJobImages, testJobBus, "",
			libraryRun{}).Spec.Containers,
		"titles": factWorkerPod(library, titlesWorker, testJobImages, testJobBus, "",
			libraryRun{}).Spec.Containers,
		"titles-fit": buildTitlesFitJob(library, testJobImages, testJobBus, titlesMarked{},
			testNow).Spec.Template.Spec.Containers,
		"titles-place": buildTitlesPlaceJob(library, testJobImages, testJobBus, nil, syncTarget{},
			testNow, titlesReadings{}, testNow).Spec.Template.Spec.Containers,
		"cleanup": buildCleanupJob(library, testScannerImage,
			testCorrosionImage).Spec.Template.Spec.Containers,
	}

	seen := map[string]bool{}
	for job, containers := range pods {
		for _, container := range containers {
			limit, named := want[container.Name]
			if !named {
				t.Errorf("the %s pod holds a container %q with no field in spec.containers", job, container.Name)
				continue
			}
			seen[container.Name] = true
			if got := container.Resources.Limits["memory"]; got != limit {
				t.Errorf("the %s of the %s Job may take %q, want the %q its field names",
					container.Name, job, got, limit)
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("spec.containers names %q, and no Job of this Library runs it", name)
		}
	}
}

// The table holds every container this operator builds, and nothing else.
// A name the CRD offers and the operator does not build would do nothing,
// and a container the CRD does not name could not be changed.
func TestTheCRDNamesEveryContainerTheOperatorRuns(t *testing.T) {
	properties := schemaField(t, librarySchema(t), "schema", "openAPIV3Schema", "properties",
		"spec", "properties", "containers", "properties").(map[string]any)

	named := slices.Sorted(maps.Keys(properties))
	built := slices.Sorted(maps.Keys(containerRows))
	if !slices.Equal(named, built) {
		t.Errorf("the CRD names %v, want the containers the operator builds: %v", named, built)
	}
}

// A container's field in the CRD states the numbers the build uses, so a
// person who runs kubectl explain reads them without opening the
// operator's source. The sentence ends the description and holds the
// table's numbers, so a measurement that moves, or a sentence spliced into
// the middle of another, fails here.
func TestTheCRDSaysTheBuildsNumbers(t *testing.T) {
	properties := schemaField(t, librarySchema(t), "schema", "openAPIV3Schema", "properties",
		"spec", "properties", "containers", "properties").(map[string]any)

	for name, row := range containerRows {
		numbers := row.numbers
		description, _ := properties[name].(map[string]any)["description"].(string)
		want := "Unset, the build asks for a CPU request of " + numbers.cpu +
			", a memory request of " + numbers.memory + ", and a memory limit of " + numbers.limit + "."
		if !strings.HasSuffix(strings.TrimSpace(description), want) {
			t.Errorf("the %s field does not end with %q: %s", name, want, description)
		}
		if len(description) <= len(want) {
			t.Errorf("the %s field says nothing but its numbers: %s", name, description)
		}
	}
}

// Every container's rules refuse a memory request above its memory limit,
// counting the build's number where the person names only one side, and
// refuse text that is no Kubernetes quantity. Kubernetes refuses such a
// pod, and a Library would then fail every Job it starts with the reason in
// the Job's events.
func TestEveryContainerHoldsARequestUnderItsLimit(t *testing.T) {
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
			if len(rules) != 2 {
				t.Fatalf("rules = %+v, want the quantity rule and the one that holds a request under its limit", rules)
			}
			quantityRule := ruleOf(t, rules[0])
			limitRule := ruleOf(t, rules[1])
			numbers := containerRows[name].numbers

			// A request with no limit named is held under the build's limit.
			if allows(t, limitRule, containerWith("64Gi", "")) {
				t.Errorf("the rule %q allows a request of 64Gi with no limit named, over the build's %s", limitRule, numbers.limit)
			}
			// A limit with no request named is held over the build's request.
			if allows(t, limitRule, containerWith("", "1Mi")) {
				t.Errorf("the rule %q allows a limit of 1Mi under the build's request of %s", limitRule, numbers.memory)
			}
			if !allows(t, limitRule, containerWith(numbers.memory, numbers.limit)) {
				t.Errorf("the rule %q refuses the build's own pair of %s and %s", limitRule, numbers.memory, numbers.limit)
			}
			if allows(t, limitRule, containerWith("1Gi", "512Mi")) {
				t.Errorf("the rule %q allows a request of 1Gi over a limit of 512Mi", limitRule)
			}
			if !allows(t, limitRule, containerWith("512Mi", "1Gi")) {
				t.Errorf("the rule %q refuses a request of 512Mi under a limit of 1Gi", limitRule)
			}
			if !allows(t, limitRule, containerWith("", "")) {
				t.Errorf("the rule %q refuses a container that names neither", limitRule)
			}

			if allows(t, quantityRule, containerWithCPU("10x", "32Mi")) {
				t.Errorf("the rule %q allows a CPU of 10x", quantityRule)
			}
			if allows(t, quantityRule, containerWithCPU("10m", "1gb")) {
				t.Errorf("the rule %q allows a memory of 1gb", quantityRule)
			}
			if !allows(t, quantityRule, containerWithCPU("10m", "32Mi")) {
				t.Errorf("the rule %q refuses a CPU of 10m and a memory of 32Mi", quantityRule)
			}
			if !allows(t, quantityRule, containerWithCPU("", "")) {
				t.Errorf("the rule %q refuses a container that names neither", quantityRule)
			}
		})
	}
}

// The rule of one x-kubernetes-validations entry.
func ruleOf(t *testing.T, entry any) string {
	t.Helper()
	rule, ok := entry.(map[string]any)["rule"].(string)
	if !ok || rule == "" {
		t.Fatalf("the entry %+v holds no rule", entry)
	}
	return rule
}

// allows evaluates one of the CRD's rules over the container it is given,
// with the quantity functions the API server compiles them against. The
// test asks Kubernetes' own library, so a rule that the API server refuses
// fails here too: quantity() returns a kubernetes.Quantity, which compares
// by isGreaterThan and not by <=.
func allows(t *testing.T, rule string, container map[string]any) bool {
	t.Helper()
	env, err := cel.NewEnv(cel.Variable("self", cel.DynType), celibrary.Quantity())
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
	out, _, err := program.Eval(map[string]any{"self": container})
	if err != nil {
		t.Fatalf("evaluating %q: %v", rule, err)
	}
	return out.Value() == true
}

// The self a rule reads: a container that asks for request and may take
// limit, and the fields that are not named left out.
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

// The self the quantity rule reads, with the CPU named as well.
func containerWithCPU(cpu, memory string) map[string]any {
	requests := map[string]any{}
	if cpu != "" {
		requests["cpu"] = cpu
	}
	if memory != "" {
		requests["memory"] = memory
	}
	if len(requests) == 0 {
		return map[string]any{}
	}
	return map[string]any{"requests": requests}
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
		if got := goMemoryLimit(resources, goMemoryHeadroom); got != want.soft {
			t.Errorf("a limit of %s gives %q, want %q", want.limit, got, want.soft)
		}
	}
}
