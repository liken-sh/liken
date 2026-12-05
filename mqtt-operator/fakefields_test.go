package main

// The field ownership of the fake API server. The API server records in
// each object's metadata.managedFields which manager set each field. A
// server-side apply removes a field that the applier no longer sends
// only when the applier is the field's sole owner, so a field that a
// create or an update also set stays. The fake runs the field manager
// of k8s.io/apimachinery with the schemas of the built-in kinds that
// client-go has, so for those kinds it records and merges fields as the
// API server does. It tracks no field of a custom resource, and it does
// not default fields as the API server does.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/managedfields/managedfieldstest"
	"k8s.io/client-go/applyconfigurations"
	"k8s.io/client-go/kubernetes/scheme"
)

var builtinTypes = applyconfigurations.NewTypeConverter(scheme.Scheme)

// managerOf names the manager of a write as the API server does: the
// fieldManager parameter, or else the User-Agent up to its first slash,
// which is Go-http-client for a client that sets no User-Agent.
func managerOf(r *http.Request) string {
	if manager := r.URL.Query().Get("fieldManager"); manager != "" {
		return manager
	}
	agent, _, _ := strings.Cut(r.UserAgent(), "/")
	return agent
}

// track runs the field manager on a write of next over live, which is
// nil for a create, and answers the object with its managedFields. An
// apply merges next into live. A create or an update gives the manager
// each field that it changed.
func track(live, next map[string]any, manager string, apply, force bool) (map[string]any, error) {
	apiVersion, _ := next["apiVersion"].(string)
	kind, _ := next["kind"].(string)
	gvk := schema.FromAPIVersionAndKind(apiVersion, kind)
	if !scheme.Scheme.Recognizes(gvk) {
		return next, nil
	}
	fields := managedfieldstest.NewFakeFieldManager(builtinTypes, gvk)
	liveObject := &unstructured.Unstructured{Object: live}
	if live == nil {
		liveObject = &unstructured.Unstructured{}
		liveObject.SetGroupVersionKind(gvk)
	}
	nextObject := &unstructured.Unstructured{Object: next}
	var written runtime.Object
	var err error
	if apply {
		written, err = fields.Apply(liveObject, nextObject, manager, force)
	} else {
		written, err = fields.Update(liveObject, nextObject, manager)
	}
	if err != nil {
		return nil, err
	}
	return clone(written.(*unstructured.Unstructured).Object), nil
}

// probeHandlers are the fields of a probe that each name one way to
// probe a container. The API server allows one of them in a probe.
var probeHandlers = []string{"exec", "httpGet", "tcpSocket", "grpc"}

// validate refuses a StatefulSet whose container has a probe with more
// than one handler, as the API server's validation does. Two managers
// that each own a different handler of one probe produce such an object.
// It refuses a ClusterTrustBundle as fakebundles_test.go describes.
func validate(object map[string]any) error {
	if object["kind"] == "ClusterTrustBundle" {
		spec, _ := object["spec"].(map[string]any)
		bundle, _ := spec["trustBundle"].(string)
		return validateTrustBundle(bundle)
	}
	if object["kind"] != "StatefulSet" {
		return nil
	}
	spec, _ := object["spec"].(map[string]any)
	template, _ := spec["template"].(map[string]any)
	podSpec, _ := template["spec"].(map[string]any)
	containers, _ := podSpec["containers"].([]any)
	for _, container := range containers {
		for _, probeName := range []string{"readinessProbe", "livenessProbe", "startupProbe"} {
			probe, _ := container.(map[string]any)[probeName].(map[string]any)
			var set []string
			for _, handler := range probeHandlers {
				if probe[handler] != nil {
					set = append(set, handler)
				}
			}
			if len(set) > 1 {
				return fmt.Errorf("%s.%s: Forbidden: may not specify more than 1 handler type", probeName, set[len(set)-1])
			}
		}
	}
	return nil
}

// refuseWrite answers the error of the field manager or of validate
// with its HTTP status, and with 422 for a validation error.
func refuseWrite(w http.ResponseWriter, err error) {
	code := http.StatusUnprocessableEntity
	if status, ok := err.(apierrors.APIStatus); ok {
		code = int(status.Status().Code)
	}
	w.WriteHeader(code)
	body, _ := json.Marshal(map[string]any{"kind": "Status", "status": "Failure", "code": code, "message": err.Error()})
	_, _ = w.Write(body)
}

// jsonPatch serves a JSON patch of replace operations, the only
// operation that the operator sends. As the API server does, it answers
// 409 when the patch replaces the resourceVersion with one that is not
// the stored one, and it keeps the managedFields that the patch writes.
func (a *fakeAPI) jsonPatch(w http.ResponseWriter, r *http.Request, rt route) {
	var operations []struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value"`
	}
	_ = json.NewDecoder(r.Body).Decode(&operations)
	a.mu.Lock()
	defer a.mu.Unlock()
	key := objectKey(rt.namespace, rt.name)
	current, exists := a.objects[rt.resource][key]
	if !exists {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	next := clone(current)
	for _, operation := range operations {
		parts := strings.Split(strings.TrimPrefix(operation.Path, "/"), "/")
		parent := next
		for _, part := range parts[:len(parts)-1] {
			parent, _ = parent[part].(map[string]any)
		}
		if operation.Op != "replace" || parent == nil {
			refuseWrite(w, fmt.Errorf("the fake serves no %s of %s", operation.Op, operation.Path))
			return
		}
		parent[parts[len(parts)-1]] = operation.Value
	}
	if next["metadata"].(map[string]any)["resourceVersion"] != current["metadata"].(map[string]any)["resourceVersion"] {
		w.WriteHeader(http.StatusConflict)
		return
	}
	next, err := track(current, next, managerOf(r), false, false)
	if err == nil {
		err = validate(next)
	}
	if err != nil {
		refuseWrite(w, err)
		return
	}
	_ = json.NewEncoder(w).Encode(a.store(rt.resource, key, next, "MODIFIED"))
}
