package cluster

import (
	"encoding/json"
	"slices"
	"testing"
)

func labFluxConfig() *FluxConfig {
	return &FluxConfig{
		Repository: "ssh://git@forge.example/fleet.git",
		Branch:     "trunk",
		Path:       "clusters/lab",
		Prune:      false,
	}
}

func TestFluxSourceReportsOnlyTheFieldsThatDiffer(t *testing.T) {
	source, _ := labFluxConfig().SyncObjects()
	for _, test := range []struct {
		name string
		live string
		want []string
	}{
		{"equivalent duration with server defaults", `{
			"url":"ssh://git@forge.example/fleet.git","interval":"60s",
			"ref":{"branch":"trunk"},"secretRef":{"name":"flux-system"},
			"timeout":"60s","provider":"generic"}`, nil},
		{"different repository", `{
			"url":"ssh://git@forge.example/another.git","interval":"10m",
			"ref":{"branch":"main"},"secretRef":{"name":"other"}}`,
			[]string{"url", "interval", "ref.branch", "secretRef.name"}},
		{"missing fields", `{}`, []string{"url", "interval", "ref.branch", "secretRef.name"}},
		{"bad interval", `{
			"url":"ssh://git@forge.example/fleet.git","interval":"invalid",
			"ref":{"branch":"trunk"},"secretRef":{"name":"flux-system"}}`, []string{"interval"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var live FluxSourceSpec
			if err := json.Unmarshal([]byte(test.live), &live); err != nil {
				t.Fatal(err)
			}
			if got := source.Differences(live); !slices.Equal(got, test.want) {
				t.Errorf("differences %v, want %v", got, test.want)
			}
		})
	}
}

func TestAGitReferenceCanOverrideTheDeclaredBranch(t *testing.T) {
	source, _ := labFluxConfig().SyncObjects()
	for _, field := range []string{"commit", "name", "semver", "tag"} {
		t.Run(field, func(t *testing.T) {
			live := source
			if err := json.Unmarshal([]byte(`{"ref":{"`+field+`":"v1"}}`), &live); err != nil {
				t.Fatal(err)
			}
			if got := source.Differences(live); !slices.Equal(got, []string{"ref." + field}) {
				t.Errorf("differences %v, want ref.%s", got, field)
			}
		})
	}
}

func TestFluxSyncComparesTheRepositoryPathAndPruning(t *testing.T) {
	_, sync := labFluxConfig().SyncObjects()
	for _, test := range []struct {
		name string
		live string
		want []string
	}{
		{"defaults and equivalent spellings", `{
			"interval":"600s","path":"clusters/lab/","prune":false,"force":false,
			"sourceRef":{"kind":"GitRepository","name":"flux-system","namespace":"flux-system"}}`, nil},
		{"missing prune is not false", `{
			"interval":"10m","path":"./clusters/lab",
			"sourceRef":{"kind":"GitRepository","name":"flux-system"}}`, []string{"prune"}},
		{"different pruning", `{
			"interval":"10m0s","path":"./clusters/lab","prune":true,
			"sourceRef":{"kind":"GitRepository","name":"flux-system"}}`, []string{"prune"}},
		{"different namespace", `{
			"interval":"10m","path":"./clusters/lab","prune":false,
			"sourceRef":{"kind":"GitRepository","name":"flux-system","namespace":"another"}}`, []string{"sourceRef.namespace"}},
		{"missing fields", `{}`, []string{"interval", "path", "prune", "sourceRef.kind", "sourceRef.name"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var live FluxSyncSpec
			if err := json.Unmarshal([]byte(test.live), &live); err != nil {
				t.Fatal(err)
			}
			if got := sync.Differences(live); !slices.Equal(got, test.want) {
				t.Errorf("differences %v, want %v", got, test.want)
			}
		})
	}
}

func TestFluxSyncComparesRelativePaths(t *testing.T) {
	for _, test := range []struct {
		path, live string
		want       []string
	}{
		{".", "./", nil},
		{"./", ".", nil},
		{"./clusters/lab", "clusters/lab", nil},
		{"clusters/lab", "./clusters/other", []string{"path"}},
	} {
		t.Run(test.path+" to "+test.live, func(t *testing.T) {
			cfg := labFluxConfig()
			cfg.Path = test.path
			_, sync := cfg.SyncObjects()
			live := sync
			live.Path = test.live
			if got := sync.Differences(live); !slices.Equal(got, test.want) {
				t.Errorf("differences %v, want %v", got, test.want)
			}
		})
	}
}
