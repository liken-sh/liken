package main

// What these tests read: which durable copies run the catchup container,
// the probe and the thresholds it carries, and the metrics port each
// agent opens for it.

import (
	"slices"
	"testing"
)

// The copy of one store, built for a store of the given number of copies.
type storeCopyBuilder func(catalog *NamespaceCatalog, index, copies int) *Pod

func catalogCopyOf(catalog *NamespaceCatalog, index, copies int) *Pod {
	return buildCatalogPod(catalog, index, copies, testScannerImage, testCorrosionImage, testBusAddress, defaultTopicBase)
}

func progressCopyOf(catalog *NamespaceCatalog, index, copies int) *Pod {
	return buildProgressPod(catalog, index, copies, testScannerImage, testCorrosionImage,
		testBusAddress, defaultTopicBase, defaultMediaTopicBase)
}

// Whether the pod runs a container of the given name, in either list.
func runsContainer(pod *Pod, name string) bool {
	return slices.ContainsFunc(append(slices.Clone(pod.Spec.InitContainers), pod.Spec.Containers...),
		func(container Container) bool { return container.Name == name })
}

// A store of two or more copies runs catchup on every copy, and a store
// of one copy has no peer to compare with and runs none.
func TestEveryCopyOfAStoreOfTwoOrMoreRunsCatchup(t *testing.T) {
	cases := []struct {
		name   string
		build  storeCopyBuilder
		index  int
		copies int
		want   bool
	}{
		{name: "catalog copy 0 of 3", build: catalogCopyOf, index: 0, copies: 3, want: true},
		{name: "catalog copy 2 of 3", build: catalogCopyOf, index: 2, copies: 3, want: true},
		{name: "catalog copy 0 of 1", build: catalogCopyOf, index: 0, copies: 1, want: false},
		{name: "progress copy 0 of 2", build: progressCopyOf, index: 0, copies: 2, want: true},
		{name: "progress copy 1 of 2", build: progressCopyOf, index: 1, copies: 2, want: true},
		{name: "progress copy 0 of 1", build: progressCopyOf, index: 0, copies: 1, want: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pod := c.build(housekeepingCatalog(), c.index, c.copies)

			if got := runsContainer(pod, catchupContainer); got != c.want {
				t.Errorf("catchup present = %v, want %v", got, c.want)
			}
		})
	}
}

// The probe is an httpGet of the verdict, and the arguments carry every
// threshold and the addresses of the store's own agent.
func TestCatchupCarriesItsProbeAndThresholds(t *testing.T) {
	cases := []struct {
		name    string
		build   storeCopyBuilder
		api     string
		metrics string
	}{
		{name: "catalog", build: catalogCopyOf, api: defaultCatalogAPI, metrics: "http://127.0.0.1:9090/metrics"},
		{name: "progress", build: progressCopyOf, api: defaultProgressAPI, metrics: "http://127.0.0.1:9091/metrics"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			catchup := podContainer(t, c.build(housekeepingCatalog(), 1, 3), catchupContainer)

			want := []string{
				"--api=" + c.api, "--metrics=" + c.metrics, "--max-gaps=5", "--max-queue=100",
				"--quiet-changes=100", "--no-peer-wait=10m0s", "--ceiling=45m0s",
			}
			if !slices.Equal(catchup.Args, want) {
				t.Errorf("args = %v, want %v", catchup.Args, want)
			}
			probe := catchup.ReadinessProbe
			if probe == nil || probe.HTTPGet == nil || probe.HTTPGet.Path != "/ready" || probe.HTTPGet.Port != 8790 {
				t.Fatalf("readinessProbe = %+v, want an httpGet of /ready on 8790", probe)
			}
			if probe.PeriodSeconds != 10 || probe.TimeoutSeconds != 2 || probe.FailureThreshold != 3 {
				t.Errorf("probe timing = %+v, want every 10s, 2s timeout, 3 failures", probe)
			}
			if len(catchup.Ports) != 1 || catchup.Ports[0].Name != "catchup" {
				t.Errorf("ports = %+v, want the catchup port the PodMonitor scrapes", catchup.Ports)
			}
		})
	}
}

// A durable progress agent opens its metrics port, which catchup reads,
// and a screen pod's progress agent opens none.
func TestADurableProgressAgentOpensItsMetricsPort(t *testing.T) {
	cases := []struct {
		name  string
		agent func(t *testing.T) Container
		want  string
	}{
		{name: "copy 0", agent: func(t *testing.T) Container {
			return podContainer(t, progressCopyOf(housekeepingCatalog(), 0, 1), progressContainer)
		}, want: "0.0.0.0:9091"},
		{name: "copy 1", agent: func(t *testing.T) Container {
			return podContainer(t, progressCopyOf(housekeepingCatalog(), 1, 2), progressContainer)
		}, want: "0.0.0.0:9091"},
		{name: "a screen pod", agent: func(*testing.T) Container { return screenProgressSidecar(testCorrosionImage) }, want: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := envOf(c.agent(t))[progressMetricsVariable]; got != c.want {
				t.Errorf("%s = %q, want %q", progressMetricsVariable, got, c.want)
			}
		})
	}
}

// The reporter and the progress role wait for their own pod's verdict only
// when the pod runs catchup.
func TestThePublishersAreToldOfTheVerdictOnlyBesideCatchup(t *testing.T) {
	cases := []struct {
		name   string
		copies int
		want   string
	}{
		{name: "a store of three copies", copies: 3, want: catchupReadyURL},
		{name: "a store of one copy", copies: 1, want: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			publishers := []Container{
				podContainer(t, catalogCopyOf(housekeepingCatalog(), 0, c.copies), reporterContainer),
				podContainer(t, progressCopyOf(housekeepingCatalog(), 0, c.copies), recorderContainer),
			}

			for _, publisher := range publishers {
				if got := envOf(publisher)[catchupReadyVariable]; got != c.want {
					t.Errorf("%s: %s = %q, want %q", publisher.Name, catchupReadyVariable, got, c.want)
				}
			}
		})
	}
}
