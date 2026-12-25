# This Makefile builds the manual served at liken.sh/sqlite. crdref,
# from brand/, generates the reference pages from deploy/databases-crd.yaml
# and deploy/databasecopies-crd.yaml, with the text of crdref/ above the
# fields. Do not edit those pages by hand.
HUGO := go tool hugo
CRDREF := go tool crdref

# A recipe that fails can leave a half-written target that is newer
# than its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

# crdref is built from brand/ through a replace directive, so an edit
# to its source does not change go.mod. The reference page lists
# crdref's source files and both go.mod files as prerequisites, so an
# edit to any of them regenerates the page.
BRAND := ../../brand
CRDREF_SOURCES := go.mod $(BRAND)/go.mod \
	$(filter-out %_test.go,$(wildcard $(BRAND)/crdref/*.go $(BRAND)/linkcheck/*.go))

REFERENCE := content/docs/reference

GENERATED := $(REFERENCE)/databases.md $(REFERENCE)/databasecopies.md

SKILLS := go tool skills
BASE := https://liken.sh/sqlite/

# test-docs in ../Makefile runs generate with -B and fails when a page
# differs from the git index.
.PHONY: generate
generate: $(GENERATED)

.PHONY: build
build: $(GENERATED)
	$(HUGO) --destination dist/site

# manual_test.go fails on an internal link that points at no page or
# heading. Its exceptions are the links to the files that the deploy/
# mount in hugo.yaml serves. examples_test.go fails on an example pod
# whose root file system is read-only and that has no emptyDir at /tmp.
.PHONY: test
test: $(GENERATED)
	go test ./...

$(REFERENCE)/databases.md: ../deploy/databases-crd.yaml crdref/databases-preamble.md $(CRDREF_SOURCES)
	$(CRDREF) -title Database -weight 10 $< $@ crdref/databases-preamble.md

$(REFERENCE)/databasecopies.md: ../deploy/databasecopies-crd.yaml crdref/databasecopies-preamble.md $(CRDREF_SOURCES)
	$(CRDREF) -title DatabaseCopy -weight 20 $< $@ crdref/databasecopies-preamble.md

# skills writes each guide as an Agent Skill, one SKILL.md per guide,
# into ../skills. The generator is in brand/skills, and its main.go
# describes the output.
.PHONY: skills
skills:
	$(SKILLS) -base $(BASE) content/docs/guides ../skills
