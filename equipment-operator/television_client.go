package main

// The API calls for Television. Several writers share one Television,
// and each writes only the fields it owns:
//
//   - A person writes the spec.
//   - Clients patch status.sources and status.commands.
//   - The Deployment writes status derived from the CECBus.
//   - Each adapter writes requests and command results. The command
//     adapter also applies powerGeneration and PowerApplied with the
//     Television UID to avoid writing a replacement object.
//
// An apply removes the fields that its manager set before and the body
// leaves out, so fields that are written at different times need
// separate managers. status.conditions is a list keyed by type, so each
// apply leaves the other managers' conditions in place.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const televisionsPath = "/apis/" + equipmentAPIVersion + "/televisions"

func televisionPath(name string) string {
	return televisionsPath + "/" + name
}

// A client can replace a command before the watch
// delivers either change. Read the object directly before each send and
// each attempt to record a result.
func freshTelevision(c *Client, name string) (*Television, error) {
	return memo.ReadFresh[Television](c.Client, c.versions.televisions, name, televisionPath(name))
}

// ListTelevisions lists every Television from the API server. When the
// Television CRD is not installed, the list returns 404, and
// ListTelevisions returns an empty list so that the caller's CECBus work
// continues.
func ListTelevisions(c *Client) (*TelevisionList, error) {
	list := &TelevisionList{}
	err := c.RequestJSON(http.MethodGet, televisionsPath, nil, list)
	if err == apiclient.ErrNotFound {
		return &TelevisionList{}, nil
	}
	if err != nil {
		return nil, err
	}
	return list, nil
}

// readTelevisions returns every Television from the watch's store, or
// from a list on the API server until the store is ready
// (objectcache.go). A 404 from that list returns an empty list, as in
// ListTelevisions.
func readTelevisions(c *Client, store *watchStore) (*TelevisionList, error) {
	items, err := informer.List[Television](c.Client, informer.Held{View: store.view(), Versions: c.versions.televisions}, televisionsPath, televisionPath)
	if errors.Is(err, apiclient.ErrNotFound) {
		return &TelevisionList{}, nil
	}
	return &TelevisionList{Items: items}, err
}

// watchTelevisions signals wake on every change to a Television,
// status included, because the Deployment and the node workload each act
// on status that the other writes. restarted is called each time the
// watch opens again after the first time. While the Television CRD is
// not installed, the store stays empty.
func watchTelevisions(ctx context.Context, client *Client, wake chan<- struct{}, restarted func(), store *watchStore) {
	watchCollection(ctx, client, informer.Source{Resource: televisionResource}, apierrors.IsNotFound, wakeOnEvery(wake), func() { sendWake(wake) }, restarted, store)
}

// applyTelevision sends one apply under manager. force=true is safe
// because each field that these bodies set has one writer.
func applyTelevision(c *Client, name, path, manager string, body any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = memo.Written[Television](c.versions.televisions, name, func() (*Television, error) {
		answer := &Television{}
		return answer, c.Request(http.MethodPatch, path+"?fieldManager="+manager+"&force=true", applyContentType, encoded, answer)
	})
	return err
}

// televisionApply returns the apiVersion, kind, and metadata that every
// Television apply body starts with.
func televisionApply(name string) (string, string, ObjectMeta) {
	return equipmentAPIVersion, "Television", ObjectMeta{Name: name}
}

// ApplyTelevisionDerived writes the status that the Deployment derives
// from the CECBus. A field that derived leaves empty is removed, so a TV
// that stops answering does not keep a stale power.
func ApplyTelevisionDerived(c *Client, name string, derived televisionDerived) error {
	type status struct {
		CEC           *TelevisionCECStatus `json:"cec,omitempty"`
		Power         string               `json:"power,omitempty"`
		ActiveSource  string               `json:"activeSource,omitempty"`
		ActiveDisplay string               `json:"activeDisplay,omitempty"`
		Displays      []TelevisionDisplay  `json:"displays,omitempty"`
		Conditions    []Condition          `json:"conditions"`
	}
	body := struct {
		APIVersion string     `json:"apiVersion"`
		Kind       string     `json:"kind"`
		Metadata   ObjectMeta `json:"metadata"`
		Status     status     `json:"status"`
	}{Status: status{CEC: derived.cec, Power: derived.power, ActiveSource: derived.activeSource, ActiveDisplay: derived.activeDisplay, Displays: derived.displays, Conditions: derived.conditions()}}
	body.APIVersion, body.Kind, body.Metadata = televisionApply(name)
	body.Metadata.UID = derived.uid
	return applyTelevision(c, name, televisionPath(name)+"/status", fieldManager, body)
}

// ApplyTelevisionPower records the generation of spec.power that the
// node workload applied, and the PowerApplied condition, under
// cecFieldManager. force=true moves these fields from another machine's
// manager when that machine's adapter no longer sends the bus's
// commands.
func ApplyTelevisionPower(c *Client, television *Television, machine string, generation int64, condition Condition) error {
	type status struct {
		PowerGeneration int64       `json:"powerGeneration"`
		Conditions      []Condition `json:"conditions"`
	}
	body := struct {
		APIVersion string     `json:"apiVersion"`
		Kind       string     `json:"kind"`
		Metadata   ObjectMeta `json:"metadata"`
		Status     status     `json:"status"`
	}{Status: status{PowerGeneration: generation, Conditions: []Condition{condition}}}
	body.APIVersion, body.Kind, body.Metadata = televisionApply(television.Metadata.Name)
	body.Metadata.UID = television.Metadata.UID
	return applyTelevision(c, television.Metadata.Name, televisionPath(television.Metadata.Name)+"/status", cecFieldManager(machine), body)
}

// CreateDiscoveredTelevision creates the Television for a CECBus's TV,
// named after the bus, with discoveredLabel and a spec that sets only
// the bus. It is a create and not an apply, so an existing Television of
// that name is left unchanged, and the 409 is not an error. It returns
// true only when this call created the Television.
func CreateDiscoveredTelevision(c *Client, bus string) (bool, error) {
	name := discoveredTelevisionName(bus)
	object := Television{Spec: TelevisionSpec{CEC: &TelevisionCEC{Bus: bus}}}
	object.APIVersion, object.Kind, object.Metadata = televisionApply(name)
	object.Metadata.Labels = map[string]string{discoveredLabel: discoveredCECLabelValue}
	encoded, err := json.Marshal(object)
	if err != nil {
		return false, err
	}
	_, err = memo.Written[Television](c.versions.televisions, name, func() (*Television, error) {
		answer := &Television{}
		return answer, c.RequestJSON(http.MethodPost, televisionsPath, encoded, answer)
	})
	if err == apiclient.ErrConflict {
		return false, nil
	}
	return err == nil, err
}

func DeleteTelevision(c *Client, name string) error {
	return c.versions.televisions.Send(name, func() (string, error) {
		return "", deleteObject(c, televisionPath(name), "Television "+name)
	})
}
