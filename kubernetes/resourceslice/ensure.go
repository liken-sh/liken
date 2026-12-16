package resourceslice

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// Action describes what Ensure did to a slice.
type Action string

const (
	Created   Action = "Created"
	Updated   Action = "Updated"
	Deleted   Action = "Deleted"
	Unchanged Action = "Unchanged"
	Absent    Action = "Absent"
)

// Result includes the previous devices on an update so the driver can
// report the change.
type Result[D any] struct {
	Action     Action
	Generation int64
	Previous   []D
}

// Ensure publishes the devices in one slice, increasing the pool
// generation only when the devices change. An empty list removes the
// slice. Drivers that keep a slice on discovery failure must reject an
// empty list before calling Ensure. A nil watch reads the API server.
func Ensure[D any](watch *Watch, c *apiclient.Client, node, driver string, owner OwnerReference, devices []D, same func([]D, []D) bool) (Result[D], error) {
	name := node + "-" + driver
	path := Path + "/" + name
	var held informer.Held
	if watch != nil {
		if watch.name != name {
			return Result[D]{}, fmt.Errorf("watching ResourceSlice %s, cannot publish %s", watch.name, name)
		}
		// ReadSelected can forget the memo's request lock. A prepare
		// and a pass must not overlap from the read through the write.
		watch.publish.Lock()
		defer watch.publish.Unlock()
		held = watch.held
		if watch.fresh.Swap(false) {
			held.View = informer.View{}
		}
	}
	current, err := informer.ReadSelected[Slice[D]](c, held, name, path)
	result := Result[D]{Action: Created, Generation: 1}
	method, target := http.MethodPost, Path
	switch {
	case err == apiclient.ErrNotFound:
		if len(devices) == 0 {
			// ReadSelected forgets a 404. Until the watch also shows
			// the deletion, its old copy could make a later pass skip
			// creating a slice with the same devices.
			watch.confirmAbsence()
			return Result[D]{Action: Absent}, nil
		}
		current = &Slice[D]{
			APIVersion: "resource.k8s.io/v1",
			Kind:       "ResourceSlice",
			Metadata:   Meta{Name: name, OwnerReferences: []OwnerReference{owner}},
		}
	case err != nil:
		return Result[D]{}, err
	case len(devices) == 0:
		var body []byte
		if watch != nil {
			// The watch could still have a slice that someone has
			// replaced. Never delete its replacement on that evidence.
			body, _ = json.Marshal(map[string]map[string]string{
				"preconditions": {"resourceVersion": current.Metadata.ResourceVersion},
			})
		}
		err := watch.send(c, http.MethodDelete, path, body)
		if err == apiclient.ErrNotFound {
			err = nil
		}
		return Result[D]{Action: Deleted}, err
	case same(current.Spec.Devices, devices):
		return Result[D]{Action: Unchanged, Generation: current.Spec.Pool.Generation}, nil
	default:
		// Keep the version and owner from the read. If someone edited
		// the slice in between, a 409 leaves the retry to the next pass.
		result = Result[D]{Action: Updated, Generation: current.Spec.Pool.Generation + 1, Previous: current.Spec.Devices}
		method, target = http.MethodPut, path
	}
	current.Spec = Spec[D]{
		Driver: driver, NodeName: node, Devices: devices,
		Pool: Pool{Name: node, Generation: result.Generation, ResourceSliceCount: 1},
	}
	body, err := json.Marshal(current)
	if err != nil {
		return Result[D]{}, err
	}
	return result, watch.send(c, method, target, body)
}

func (w *Watch) send(c *apiclient.Client, method, path string, body []byte) error {
	if w == nil {
		return c.RequestJSON(method, path, body, nil)
	}
	return w.write(func() (string, error) {
		if method == http.MethodDelete {
			return "", c.RequestJSON(method, path, body, nil)
		}
		var response struct {
			Metadata Meta `json:"metadata"`
		}
		err := c.RequestJSON(method, path, body, &response)
		return response.Metadata.ResourceVersion, err
	})
}
