package main

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

type dashboard struct {
	UID        string `json:"uid"`
	Inputs     []any  `json:"__inputs"`
	Templating struct {
		List []struct {
			Name  string `json:"name"`
			Type  string `json:"type"`
			Query any    `json:"query"`
		} `json:"list"`
	} `json:"templating"`
	Panels []struct {
		ID         int    `json:"id"`
		Type       string `json:"type"`
		Title      string `json:"title"`
		Datasource struct {
			UID string `json:"uid"`
		} `json:"datasource"`
		Targets []struct {
			Expr string `json:"expr"`
		} `json:"targets"`
	} `json:"panels"`
}

func readDashboard(t *testing.T) dashboard {
	t.Helper()
	raw, err := os.ReadFile("deploy/monitoring/dashboards/sqlite-operator.json")
	check(t, err)
	var d dashboard
	check(t, json.Unmarshal(raw, &d))
	return d
}

// servedSeries has the name of every series of the agents and the operator, and
// whether it names a Database.
func servedSeries(t *testing.T) map[string]bool {
	t.Helper()
	descriptions := make(chan *prometheus.Desc, 100)
	newMetrics().registry.Describe(descriptions)
	newOperatorMetrics().registry.Describe(descriptions)
	close(descriptions)
	// scrape describes nothing, because it learns the peers at each scrape.
	all := []*prometheus.Desc{unsentEdits.Desc, oldestUnsent.Desc, lostRecords.Desc, waitingRows.Desc, damagedRows.Desc, copyDamaged.Desc,
		diskFailed.Desc, copyReady.Desc, peerAdded.Desc, comparedAt.Desc, differingRows.Desc, catchUpWaiting.Desc, fileBytes.Desc,
		logBytes.Desc, freeBytes.Desc, reserveBytes.Desc, strandedCopies.Desc, reserveGone.Desc}
	for d := range descriptions {
		all = append(all, d)
	}
	name := regexp.MustCompile(`fqName: "([a-z_]+)".*variableLabels: \{([a-z_,]*)\}`)
	served := map[string]bool{}
	for _, d := range all {
		if found := name.FindStringSubmatch(d.String()); found != nil {
			for _, suffix := range []string{"", "_bucket", "_sum", "_count"} {
				served[found[1]+suffix] = slices.Contains(strings.Split(found[2], ","), "database")
			}
		}
	}
	return served
}

// TestTheDashboardReadsServedSeries also checks the label of the namespace. A
// scrape through the PodMonitors gives namespace to the pod of the agent, and
// the namespace of the Database becomes exported_namespace.
func TestTheDashboardReadsServedSeries(t *testing.T) {
	served := servedSeries(t)
	series := regexp.MustCompile(`\b((?:sqlite|liken)_[a-z_]+)(\{[^}]*\})?`)
	for _, panel := range readDashboard(t).Panels {
		t.Run(panel.Title, func(t *testing.T) {
			equal(t, panel.Datasource.UID == "${datasource}" || panel.Type == "row", true)
			for _, target := range panel.Targets {
				equal(t, regexp.MustCompile(`\bnamespace\b`).MatchString(strings.ReplaceAll(target.Expr, "$namespace", "")), false)
				for _, found := range series.FindAllStringSubmatch(target.Expr, -1) {
					ofDatabase, known := served[found[1]]
					if !known {
						t.Errorf("%s reads %s, which no process serves", panel.Title, found[1])
					}
					// A series after "and" only selects others, so it needs no labels.
					equal(t, found[2] == "" || strings.Contains(found[2], `exported_namespace=~"$namespace", database=~"$database"`) == ofDatabase, true)
				}
			}
		})
	}
}

// TestTheDashboardCanBeProvisioned checks what Grafana needs to load it from a
// ConfigMap: it does not fill in the __inputs of a provisioned file.
func TestTheDashboardCanBeProvisioned(t *testing.T) {
	d := readDashboard(t)
	equal(t, d.UID, "sqlite-operator")
	equal(t, len(d.Inputs), 0)
	var variables []string
	for _, v := range d.Templating.List {
		variables = append(variables, v.Name+"/"+v.Type)
	}
	equal(t, strings.Join(variables, " "), "datasource/datasource namespace/query database/query node/query")
	ids := map[int]bool{}
	for _, panel := range d.Panels {
		ids[panel.ID] = true
	}
	equal(t, len(ids), len(d.Panels))

	component := manifest[struct {
		Kind               string   `json:"kind"`
		Namespace          string   `json:"namespace"`
		Resources          []string `json:"resources"`
		APIVersion         string   `json:"apiVersion"`
		ConfigMapGenerator []struct {
			Name      string   `json:"name"`
			Namespace string   `json:"namespace"`
			Files     []string `json:"files"`
			Options   struct {
				DisableNameSuffixHash bool              `json:"disableNameSuffixHash"`
				Labels                map[string]string `json:"labels"`
			} `json:"options"`
		} `json:"configMapGenerator"`
	}](t, "monitoring/kustomization")
	equal(t, component.Namespace, "")
	generated := component.ConfigMapGenerator[0]
	equal(t, generated.Name, "sqlite-operator-dashboard")
	equal(t, generated.Namespace, "monitoring")
	equal(t, generated.Files[0], "dashboards/sqlite-operator.json")
	equal(t, generated.Options.DisableNameSuffixHash, true)
	equal(t, generated.Options.Labels["grafana_dashboard"], "1")
}
