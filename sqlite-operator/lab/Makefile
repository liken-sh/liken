# A recipe that fails can leave a half-written target that is newer
# than its inputs, which make would then treat as up to date.
.DELETE_ON_ERROR:

SHELL := /bin/bash
export PATH := /snap/go/current/bin:/usr/bin:$(PATH)
export GOMAXPROCS ?= 3
export GOMEMLIMIT ?= 1300MiB
export NODES ?= 5
export DRILLS ?= install

.PHONY: up down images deploy drill test
up: state/workload
	bash fleet.sh up
down:
	bash fleet.sh down
images: state/workload
	bash images.sh
deploy:
	bash deploy.sh
drill:
	bash summary.sh $(DRILLS)
test:
	test -z "$$(gofmt -l workload)"
	go mod tidy -diff
	go vet ./workload
	go test -race -timeout 25s ./workload
	kubectl kustomize manifests >/dev/null
state/workload: workload/*.go ../go.mod ../go.sum ../replica/*.go
	mkdir -p -m 700 state
	CGO_ENABLED=0 go build -o state/workload ./workload
