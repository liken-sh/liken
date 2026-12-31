package main

// The parts of Kubernetes that act on what the operator creates: the
// scheduler, which gives each claim its device, the kubelet, which runs the
// pods of the recorders and the tuners, and the Job controller. They follow the rules that the
// operator depends on:
//
//   - A claim gets a device only when a pod that uses the claim is
//     scheduled, and loses it when no pod uses the claim.
//   - A device belongs to one claim at a time.

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// jobRun is how the pod of a Job ends.
type jobRun struct {
	exitCode int
	message  string
	// lost deletes the pod before the operator can read its message.
	lost bool
	// chords is how the container that names the chords ends, before the other one. When it
	// fails, the other one never starts.
	chords *jobRun
}

type fakeCluster struct {
	api *fakeAPI

	// source is the Source whose device the cluster has. unplugged takes
	// its device away.
	source    string
	unplugged bool

	// allocates is the device that the scheduler gives to every claim, when
	// a test sets it to another one than source.
	allocates string

	// ports has the selector of each MIDI port and of each Sink that a claim
	// can have, and unprepared keeps the kubelet from preparing a claim for
	// one, as when no virtual cable is free.
	ports      map[string]bool
	unprepared bool

	// lingers keeps a deleted pod or Job until the test removes it.
	lingers map[string]bool

	// unschedulable keeps the pods of Jobs from being scheduled, with this
	// message.
	unschedulable string

	// runs has the results of the next Jobs. While it is empty, Jobs keep
	// running.
	runs []jobRun

	// ran has the arguments of each Job's container, and the session file
	// that it mounted.
	ran []ranJob

	// tuners runs the pods of the tuners.
	tuners *fakeTuners
}

type ranJob struct {
	command string
	session string
	job     object
}

func newFakeCluster(api *fakeAPI) *fakeCluster {
	c := &fakeCluster{api: api, source: sourceName, lingers: map[string]bool{}, ports: map[string]bool{}}
	api.reacted = c.react
	return c
}

// react runs with the lock of the API server held.
func (c *fakeCluster) react(kind, resource, key string) {
	held := c.api.objects[resource][key]
	switch {
	case resource == deploymentsKind:
		c.tuners.follow(kind, key, held)
	case kind == "ADDED" && (resource == podsKind || resource == jobsKind):
		// The deletion of a pod or a Job takes a while, because its
		// containers have to stop. A finalizer holds the object meanwhile.
		meta(held)["finalizers"] = []any{"the kubelet"}
		if resource == podsKind {
			c.schedule()
		} else {
			c.startJob(key)
		}
	case kind == "MODIFIED" && meta(held)["deletionTimestamp"] != nil && !c.lingers[key] && (resource == podsKind || resource == jobsKind):
		c.api.store(resource, key, held, "DELETED")
	case kind == "DELETED" && resource == podsKind:
		c.release()
		c.schedule()
	}
}

// claimsOf returns the keys of the claims that a pod uses.
func claimsOf(pod object) []string {
	claims, _ := pod["spec"].(object)["resourceClaims"].([]any)
	var keys []string
	for _, claim := range claims {
		if name, given := claim.(object)["resourceClaimName"].(string); given {
			keys = append(keys, meta(pod)["namespace"].(string)+"/"+name)
		}
	}
	return keys
}

// requestsOf returns the requests of a claim, and whether it is for MIDI or a
// Sink, and not for a Source.
func requestsOf(claim object) ([]any, bool) {
	requests := claim["spec"].(object)["devices"].(object)["requests"].([]any)
	return requests, requests[0].(object)["name"] != claimRequest
}

// release takes the device from each claim that no pod uses.
func (c *fakeCluster) release() {
	for key, claim := range c.api.objects[claimsKind] {
		used := false
		for _, pod := range c.api.objects[podsKind] {
			used = used || slices.Contains(claimsOf(pod), key)
		}
		if !used && allocationOf(claim) != nil {
			next := clone(claim)
			next["status"] = object{}
			c.api.store(claimsKind, key, next, "MODIFIED")
		}
	}
}

// schedule places each pod that uses a claim and isn't on a node yet, in
// the order of their names.
func (c *fakeCluster) schedule() {
	keys := []string{}
	for key := range c.api.objects[podsKind] {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		held := c.api.objects[podsKind][key]
		if held == nil || len(claimsOf(held)) == 0 || held["spec"].(object)["nodeName"] != nil || (isTuner(key) || isChordFinder(key)) && c.tuners.away {
			continue
		}
		next := clone(held)
		if !c.allocate(claimsOf(held)) {
			if status, _ := held["status"].(object); status["conditions"] == nil {
				next["status"] = object{"phase": "Pending", "conditions": []any{
					object{"type": "PodScheduled", "status": "False", "reason": "Unschedulable", "message": "0/3 nodes are available: 3 cannot allocate all claims."},
				}}
				c.api.store(podsKind, key, next, "MODIFIED")
			}
			continue
		}
		next["spec"].(object)["nodeName"] = "node-1"
		next["status"] = running(addressOf(key))
		if c.unprepared && slices.ContainsFunc(claimsOf(held), func(key string) bool { _, midi := requestsOf(c.api.objects[claimsKind][key]); return midi }) {
			next["status"] = unprepared()
		}
		c.api.store(podsKind, key, next, "MODIFIED")
	}
}

func running(address string) object {
	return object{
		"phase": "Running", "podIP": address,
		"conditions":        []any{object{"type": "PodScheduled", "status": "True"}},
		"containerStatuses": []any{object{"name": recorderContainer, "state": object{"running": object{}}}},
	}
}

// unprepared is the status of a pod whose claims the kubelet can't prepare.
func unprepared() object {
	return object{
		"phase": "Pending",
		"conditions": []any{
			object{"type": "PodScheduled", "status": "True", "lastTransitionTime": time.Now().UTC().Format(time.RFC3339)},
			object{"type": "PodReadyToStartContainers", "status": "False"},
		},
		"containerStatuses": []any{object{"name": recorderContainer, "state": object{"waiting": object{"reason": "ContainerCreating"}}}},
	}
}

// addressOf returns the fake IP address of a pod, which is its name.
func addressOf(key string) string { return strings.ReplaceAll(key, "/", ".") }

func allocationOf(claim object) any {
	status, _ := claim["status"].(object)
	return status["allocation"]
}

// allocate gives every claim of a pod its devices, or none of them when one
// can't have them.
func (c *fakeCluster) allocate(keys []string) bool {
	for _, key := range keys {
		if claim := c.api.objects[claimsKind][key]; claim == nil || allocationOf(claim) == nil && !c.available(claim) {
			return false
		}
	}
	for _, key := range keys {
		claim := c.api.objects[claimsKind][key]
		if allocationOf(claim) != nil {
			continue
		}
		result := object{"request": claimRequest, "driver": audioDriver, "pool": "node-1", "device": c.source}
		if c.allocates != "" {
			result["device"] = c.allocates
		}
		if _, midi := requestsOf(claim); midi {
			result = object{"driver": "midi.liken.sh", "pool": "node-1", "device": "port"}
		}
		next := clone(claim)
		next["status"] = object{"allocation": object{"devices": object{"results": []any{result}}}}
		c.api.store(claimsKind, key, next, "MODIFIED")
	}
	return true
}

func (c *fakeCluster) available(claim object) bool {
	requests, midi := requestsOf(claim)
	if midi {
		return !slices.ContainsFunc(requests, func(request any) bool {
			selector := request.(object)["exactly"].(object)["selectors"].([]any)[0].(object)["cel"].(object)["expression"].(string)
			return !c.ports[selector]
		})
	}
	for _, other := range c.api.objects[claimsKind] {
		if _, midi := requestsOf(other); !midi && allocationOf(other) != nil {
			return false
		}
	}
	return !c.unplugged
}

// startJob creates the pod of a new Job, and ends it with the next result.
func (c *fakeCluster) startJob(key string) {
	held := c.api.objects[jobsKind][key]
	template := held["spec"].(object)["template"].(object)
	container := template["spec"].(object)["containers"].([]any)[0].(object)
	namespace := meta(held)["namespace"].(string)
	started := ranJob{command: container["args"].([]any)[0].(string), job: clone(held)}
	if first, given := template["spec"].(object)["initContainers"].([]any); given {
		started.command = first[0].(object)["args"].([]any)[0].(string)
	}
	name := template["spec"].(object)["volumes"].([]any)[0].(object)["configMap"].(object)["name"].(string)
	if file := c.api.objects[configMapsKind][namespace+"/"+name]; file != nil {
		started.session = file["data"].(object)[sessionKey].(string)
	}
	c.ran = append(c.ran, started)

	labels := clone(meta(template)["labels"])
	labels["batch.kubernetes.io/job-name"], labels["batch.kubernetes.io/controller-uid"] = meta(held)["name"], meta(held)["uid"]
	status := object{"phase": "Running", "conditions": []any{object{"type": "PodScheduled", "status": "True"}}}
	if message := c.unschedulableIn(namespace, template); message != "" {
		status = object{"phase": "Pending", "conditions": []any{object{"type": "PodScheduled", "status": "False", "message": message}}}
	}
	c.api.add(podsKind, object{
		"metadata": object{"name": fmt.Sprintf("%s-%d", meta(held)["name"], len(c.ran)), "namespace": namespace, "labels": labels},
		"spec":     object{}, "status": status,
	})
	if len(c.runs) > 0 && status["phase"] == "Running" {
		run := c.runs[0]
		c.runs = c.runs[1:]
		c.endJob(key, run)
	}
}

// unschedulableIn returns why the scheduler refuses the pods of a Job. It
// refuses one whose volume claim doesn't exist.
func (c *fakeCluster) unschedulableIn(namespace string, template object) string {
	for _, volume := range template["spec"].(object)["volumes"].([]any) {
		source, mounted := volume.(object)["persistentVolumeClaim"].(object)
		if mounted && c.api.objects[volumesKind][namespace+"/"+source["claimName"].(string)] == nil {
			return fmt.Sprintf("0/3 nodes are available: persistentvolumeclaim %q not found.", source["claimName"])
		}
	}
	return c.unschedulable
}

// endJob ends a Job's newest pod and the Job.
func (c *fakeCluster) endJob(key string, run jobRun) {
	held := c.api.objects[jobsKind][key]
	podKey := fmt.Sprintf("%s-%d", key, len(c.ran))
	ended := clone(c.api.objects[podsKind][podKey])
	ended["status"] = object{"phase": "Succeeded", "containerStatuses": []any{object{
		"name": recorderContainer, "state": object{"terminated": object{"exitCode": run.exitCode, "reason": "Completed", "message": run.message}},
	}}}
	if first := run.chords; first != nil {
		status := ended["status"].(object)
		status["initContainerStatuses"] = []any{object{
			"name": chordsContainer, "state": object{"terminated": object{"exitCode": first.exitCode, "reason": "Completed", "message": first.message}},
		}}
		if run.exitCode = max(run.exitCode, first.exitCode); first.exitCode != 0 {
			status["containerStatuses"] = []any{object{"name": recorderContainer, "state": object{"waiting": object{"reason": "PodInitializing"}}}}
		}
	}
	if run.lost {
		c.api.store(podsKind, podKey, ended, "DELETED")
	} else {
		c.api.store(podsKind, podKey, ended, "MODIFIED")
	}
	result := object{"type": "Complete", "status": "True"}
	if run.exitCode != 0 {
		result = object{"type": "Failed", "status": "True", "reason": "PodFailurePolicy", "message": "Container recorder failed"}
	}
	next := clone(held)
	next["status"] = object{"conditions": []any{result}}
	c.api.store(jobsKind, key, next, "MODIFIED")
}

// finishJob ends a Job that runs.
func (c *fakeCluster) finishJob(key string, run jobRun) {
	c.api.change(func(*fakeAPI) { c.endJob(key, run) })
}

// readTestdata returns one of the recorder's example files.
func readTestdata(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile("recorder/testdata/" + name)
	if err != nil {
		t.Fatalf("reading the recorder's example: %v", err)
	}
	return string(body)
}

// archives returns a run that archived everything.
func archives(t *testing.T) jobRun { return jobRun{message: readTestdata(t, "report.json")} }

// conflicts returns a run that found another file in the archive.
func conflicts(t *testing.T) jobRun {
	return jobRun{exitCode: exitPerson, message: readTestdata(t, "report-failed.json")}
}

// failsToCopy returns a run that another run can fix.
func failsToCopy() jobRun {
	return jobRun{exitCode: exitRetry, message: `{"directory":"practice-room/2026-12-21-1915","frames":0,"gaps":0,"gapFrames":0,"archived":[],"failed":[{"file":"kick.wav","reason":"CopyFailed","message":"writing kick.wav: Stale file handle (os error 116)"}]}`}
}

// recordsNothing returns a run for a session that never had audio.
func recordsNothing(t *testing.T) jobRun {
	return jobRun{message: readTestdata(t, "report-empty.json")}
}

const second = time.Second
