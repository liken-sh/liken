package main

// service.go holds the Service wire type and its writes. The Jellyfin role has
// the one Service that this operator makes (jellyfinpod.go).

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const serviceAPIVersion = "v1"

// The fields the operator reads and writes on the Service, and
// nothing else. ClusterIP and ClusterIPs are read and written back untouched,
// because the API server fills them and they are immutable.
type Service struct {
	APIVersion string      `json:"apiVersion,omitempty"`
	Kind       string      `json:"kind,omitempty"`
	Metadata   ObjectMeta  `json:"metadata"`
	Spec       ServiceSpec `json:"spec"`
}

type ServiceSpec struct {
	ClusterIP  string            `json:"clusterIP,omitempty"`
	ClusterIPs []string          `json:"clusterIPs,omitempty"`
	Selector   map[string]string `json:"selector,omitempty"`
	Ports      []ServicePort     `json:"ports"`
}

// One port of the Service.
type ServicePort struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Port     int32  `json:"port"`
	// The port on the pod behind this Service: the name the container
	// gives it, or the port's own number.
	TargetPort TargetPort `json:"targetPort,omitempty"`
}

// TargetPort is a port name or a port number, held as text. The API
// server writes a number as a JSON number and a name as a string, and
// it refuses a number spelled as a string, so the two methods below keep
// each spelling on the wire. A Service that names no target port reads
// back with its own port number, because the API server defaults it.
type TargetPort string

func (p *TargetPort) UnmarshalJSON(body []byte) error {
	var name string
	if json.Unmarshal(body, &name) == nil {
		*p = TargetPort(name)
		return nil
	}
	var number int64
	if err := json.Unmarshal(body, &number); err != nil {
		return err
	}
	*p = TargetPort(strconv.FormatInt(number, 10))
	return nil
}

func (p TargetPort) MarshalJSON() ([]byte, error) {
	if number, err := strconv.ParseInt(string(p), 10, 32); err == nil {
		return json.Marshal(number)
	}
	return json.Marshal(string(p))
}

// createService creates a Service and notes the version the API server
// answered. A conflict means another writer created it first, which is
// success. The memo then holds no version, so the next pass reads the
// Service from the API server, and a Service the watch does not select
// yet, such as one with no label, is read and written anyway.
func (o *operator) createService(ctx context.Context, service *Service) error {
	_, err := memo.Written(o.versions.services, memo.Key(&service.Metadata), func() (*Service, error) {
		return CreateService(ctx, o.client, service)
	})
	if errors.Is(err, apiclient.ErrConflict) {
		return nil
	}
	return err
}

// updateService writes a Service back and notes the version the API
// server answered. A conflict is left to the next pass, which reads the
// Service from the API server because the memo holds no version.
func (o *operator) updateService(ctx context.Context, service *Service) error {
	_, err := memo.Written(o.versions.services, memo.Key(&service.Metadata), func() (*Service, error) {
		return UpdateService(ctx, o.client, service)
	})
	return err
}
