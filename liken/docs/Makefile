# The docs domain builds the website: the front page and the manual,
# rendered ahead of time into a tree of plain files. Nothing renders
# on a server, and nothing renders in a browser. Every page is built
# twice, as HTML for people and as Markdown for agents, and the two
# land side by side in the output tree.
#
# The build has three inputs: the hand-written content here, the CRD
# schemas in machine/, cluster/, and disruption/ (which crdref turns
# into the reference pages), and the brand theme, brand/ at the top
# of the repository, which supplies the shared page shell,
# stylesheet, and public brand files. Hugo assembles them into
# dist/site/, the tree that GitHub Pages serves as liken.sh.
#
# Hugo itself is a pinned tool dependency of this domain's own Go
# module (go.mod explains why the module is nested), so `go tool
# hugo` is the whole toolchain: no fetched binary, no separate pin
# file.
HUGO := go tool hugo

# A recipe that fails, or a build that is killed during one, leaves its
# target partly written and newer than its inputs. make deletes that
# target, so the next build makes it again and does not take it as
# current.
.DELETE_ON_ERROR:

# The reference pages for the CRDs are generated, never edited:
# the schemas hold every field's description, and crdref arranges
# them into pages, so the reference cannot drift from what the API
# server enforces.
GENERATED := content/docs/reference/machine.md content/docs/reference/cluster.md \
	content/docs/reference/disruption.md content/docs/reference/machinedisruptionbudget.md

SKILLS := go tool skills
BASE := https://liken.sh

# crdref comes from brand/ through the replace directive in go.mod, so
# an edit to its sources never changes go.mod. Each generated page
# names those sources as inputs, and go.mod for the generator's own
# dependencies, so an edit to either one regenerates the page.
BRAND := ../../brand
CRDREF_SOURCES := go.mod $(BRAND)/go.mod \
	$(filter-out %_test.go,$(wildcard $(BRAND)/crdref/*.go $(BRAND)/linkcheck/*.go))

.PHONY: all build generate serve skills test clean

all: build

# Each page opens with a hand-written preamble that the schema cannot
# hold: how the page relates to the guides. The preamble is beside
# the generator and passes as the third argument.
# crdref is a tool of this module, and each rule lists its sources
# as prerequisites, so a change to the generator rebuilds the page.
content/docs/reference/machine.md: ../machine/manifests/machines-crd.yaml crdref/machine-preamble.md $(CRDREF_SOURCES)
	go tool crdref $< $@ crdref/machine-preamble.md

content/docs/reference/cluster.md: ../cluster/manifests/clusters-crd.yaml crdref/cluster-preamble.md $(CRDREF_SOURCES)
	go tool crdref $< $@ crdref/cluster-preamble.md

# The two kinds that take a machine out of service sort after Machine
# and Cluster in the reference section, because a reader meets them
# through those two.
content/docs/reference/disruption.md: ../disruption/manifests/disruptions-crd.yaml crdref/disruption-preamble.md $(CRDREF_SOURCES)
	go tool crdref -weight 11 $< $@ crdref/disruption-preamble.md

content/docs/reference/machinedisruptionbudget.md: ../disruption/manifests/machinedisruptionbudgets-crd.yaml crdref/machinedisruptionbudget-preamble.md $(CRDREF_SOURCES)
	go tool crdref -weight 11 $< $@ crdref/machinedisruptionbudget-preamble.md

# The generate target builds every generated reference page and
# nothing else. The test-docs target in ../Makefile runs it with -B,
# so that every page is regenerated for the site and link checks.
# The OS keeps the schemas and preambles in git.
generate: $(GENERATED)

# The built site. The find covers every content, layout, and theme
# file, so an edit to any page or to the brand theme rebuilds. go.mod is a prerequisite because it pins Hugo itself.
# release.txt is the deploy marker: CI checks the served copy against
# the commit it shipped. It is in the output tree, never in
# content/, because it is not a page.
dist/site/index.html: hugo.yaml go.mod go.sum $(GENERATED) $(shell find content layouts ../../brand/layouts ../../brand/assets ../../brand/static ../../brand/data -type f)
	$(HUGO) build --cleanDestinationDir --destination dist/site
	git rev-parse HEAD > dist/site/release.txt

build: dist/site/index.html

# The authoring loop: edit a page, and the browser refreshes. Hugo's
# server injects a live-reload script in this mode. That script is the
# only JavaScript the site ever runs, and the built tree has none.
# --renderToMemory keeps the preview out of the working tree; the
# only rendered tree on disk is the one `build` writes to dist/site.
# --disableFastRender makes every change rebuild every page: fast
# render only re-renders pages a live-reload browser is watching, so
# a layout edit would go stale for any page fetched another way.
serve: $(GENERATED)
	$(HUGO) server --renderToMemory --disableFastRender

# The skills target emits every guide as an Agent Skill into ../skills,
# one SKILL.md per guide, with the generator the brand component
# publishes (brand/skills/main.go says what the output holds). The
# output is committed, and the test-docs target in ../Makefile fails
# when it is stale.
skills:
	$(SKILLS) -base $(BASE) content/docs/guides ../skills

# The domain's Go checks run here, against this module, because the
# root module's `./...` does not descend into a nested module. The
# link check in linkcheck resolves every internal link in the manual,
# and the generated pages are both link sources and link targets, so
# the tests need them in place first.
#
# The tests also read files outside this module, the CRDs and the theme,
# and Go does not run a test again for a change to such a file. -count=1
# runs them each time.
test: $(GENERATED)
	go vet ./...
	go tool staticcheck ./...
	go test -count=1 ./...

# clean removes everything the build produced. Hugo's own bytes are
# not here to remove: the Go module cache holds them, outside the
# tree.
clean:
	rm -rf dist $(GENERATED)
