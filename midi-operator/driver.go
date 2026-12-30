package main

// The DRA driver of the ports. The kubelet finds the driver through a
// socket in its registry directory, and then calls it over a second
// socket to prepare the claims of a pod and to unprepare them.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"google.golang.org/grpc"
	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"
	regv1 "k8s.io/kubelet/pkg/apis/pluginregistration/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

// The DaemonSet mounts both directories from the machine.
const (
	pluginPath   = "/var/lib/kubelet/plugins/" + domain
	registryPath = "/var/lib/kubelet/plugins_registry"
)

type driver struct {
	drav1.UnimplementedDRAPluginServer
	node *node
}

type registrar struct {
	regv1.UnimplementedRegistrationServer
	endpoint string
	report   func(string)
}

func (r *registrar) GetInfo(context.Context, *regv1.InfoRequest) (*regv1.PluginInfo, error) {
	return &regv1.PluginInfo{
		Type: regv1.DRAPlugin, Name: domain, Endpoint: r.endpoint,
		// These are names of gRPC services. The driver has no health
		// service, because a taint in the ResourceSlice says that a device
		// is unplugged.
		SupportedVersions: []string{drav1.DRAPluginService},
	}, nil
}

func (r *registrar) NotifyRegistrationStatus(_ context.Context, status *regv1.RegistrationStatus) (*regv1.RegistrationStatusResponse, error) {
	if !status.PluginRegistered {
		r.report("the kubelet refused the registration of the DRA driver: " + status.Error)
	}
	return &regv1.RegistrationStatusResponse{}, nil
}

// serveDriver answers the kubelet until ctx ends. The driver's socket
// comes first, because the kubelet calls it as soon as it finds the
// registration.
func serveDriver(ctx context.Context, n *node, plugin, registry string) error {
	if err := os.MkdirAll(plugin, 0o755); err != nil {
		return err
	}
	endpoint := filepath.Join(plugin, "dra.sock")
	calls, err := listen(endpoint)
	if err != nil {
		return err
	}
	server := grpc.NewServer()
	drav1.RegisterDRAPluginServer(server, &driver{node: n})
	registrations, err := listen(filepath.Join(registry, domain+"-reg.sock"))
	if err != nil {
		return errors.Join(err, calls.Close())
	}
	registration := grpc.NewServer()
	regv1.RegisterRegistrationServer(registration, &registrar{endpoint: endpoint, report: n.report})

	ended := make(chan error, 2)
	go func() { ended <- server.Serve(calls) }()
	go func() { ended <- registration.Serve(registrations) }()
	select {
	case <-ctx.Done():
	case err = <-ended:
		err = fmt.Errorf("serving the kubelet: %w", err)
	}
	registration.Stop()
	server.Stop()
	return err
}

// listen replaces the socket that the last pod left.
func listen(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return net.Listen("unix", path)
}

// NodePrepareResources returns an entry for every claim, because the
// kubelet takes a missing one for a failure of the driver. It shows the
// error of an entry in an Event on the pod, and calls again.
func (d *driver) NodePrepareResources(ctx context.Context, request *drav1.NodePrepareResourcesRequest) (*drav1.NodePrepareResourcesResponse, error) {
	response := &drav1.NodePrepareResourcesResponse{Claims: map[string]*drav1.NodePrepareResourceResponse{}}
	for _, claim := range request.Claims {
		devices, err := d.prepare(ctx, claim)
		answer := &drav1.NodePrepareResourceResponse{Devices: devices}
		if err != nil {
			d.node.report(fmt.Sprintf("preparing the ResourceClaim %s/%s: %v", claim.Namespace, claim.Name, err))
			answer.Error = err.Error()
		}
		response.Claims[claim.Uid] = answer
	}
	return response, nil
}

func (d *driver) prepare(ctx context.Context, claim *drav1.Claim) ([]*drav1.Device, error) {
	asked, err := d.allocated(claim)
	if err != nil {
		return nil, err
	}
	holds, err := d.node.prepare(ctx, claim, asked)
	if err != nil {
		return nil, err
	}
	var devices []*drav1.Device
	for index, h := range holds {
		device := &drav1.Device{
			PoolName: h.Pool, DeviceName: h.Device, RequestNames: []string{h.Request},
			CdiDeviceIds: []string{cdiKind + "=" + cdiName(claim.Uid, index)},
		}
		if h.ShareID != "" {
			device.ShareId = &h.ShareID
		}
		devices = append(devices, device)
	}
	return devices, nil
}

func (d *driver) NodeUnprepareResources(ctx context.Context, request *drav1.NodeUnprepareResourcesRequest) (*drav1.NodeUnprepareResourcesResponse, error) {
	response := &drav1.NodeUnprepareResourcesResponse{Claims: map[string]*drav1.NodeUnprepareResourceResponse{}}
	for _, claim := range request.Claims {
		answer := &drav1.NodeUnprepareResourceResponse{}
		if err := d.node.release(ctx, claim.Uid); err != nil {
			d.node.report(fmt.Sprintf("unpreparing the ResourceClaim %s/%s: %v", claim.Namespace, claim.Name, err))
			answer.Error = err.Error()
		}
		response.Claims[claim.Uid] = answer
	}
	return response, nil
}

// resourceClaim is the part of a ResourceClaim that the driver reads.
type resourceClaim struct {
	Metadata metadata `json:"metadata"`
	Status   struct {
		Allocation *struct {
			Devices struct {
				Results []allocatedDevice `json:"results"`
			} `json:"devices"`
		} `json:"allocation"`
	} `json:"status"`
}

type allocatedDevice struct {
	Request string `json:"request"`
	Driver  string `json:"driver"`
	Pool    string `json:"pool"`
	Device  string `json:"device"`
	ShareID string `json:"shareID"`
}

// allocated is what the driver reads of a claim.
type allocated struct {
	devices []allocatedDevice
	// sequencer is the Sequencer that controls the claim, if one does. Its
	// spec can be newer than the claim, so channel comes from the claim.
	sequencer *sequencerObject
	channel   int
}

// allocated reads which ports the scheduler gave a claim. The call has
// only the claim's name.
func (d *driver) allocated(claim *drav1.Claim) (allocated, error) {
	var stored resourceClaim
	path := "/apis/resource.k8s.io/v1/namespaces/" + claim.Namespace + "/resourceclaims/" + claim.Name
	if err := d.node.client.RequestJSON(http.MethodGet, path, nil, &stored); err != nil {
		return allocated{}, fmt.Errorf("reading the ResourceClaim: %w", err)
	}
	if stored.Metadata.UID != claim.Uid {
		return allocated{}, errors.New("the ResourceClaim was deleted, and another one has its name")
	}
	if stored.Status.Allocation == nil {
		return allocated{}, errors.New("the ResourceClaim has no allocation")
	}
	var read allocated
	for _, owner := range stored.Metadata.OwnerReferences {
		if owner.Controller && owner.APIVersion == apiVersion && owner.Kind == sequencerKind {
			// The watch can be behind the claim, and a request here delays
			// no other claim.
			found, err := apiclient.Get[sequencerObject](d.node.client, sequencerPath(claim.Namespace, owner.Name))
			if err != nil {
				return allocated{}, fmt.Errorf("reading the Sequencer %q: %w", owner.Name, err)
			}
			if found.Metadata.UID != owner.UID {
				return allocated{}, fmt.Errorf("the Sequencer %q was deleted, and another one has its name", owner.Name)
			}
			read.sequencer = found
			read.channel, _ = strconv.Atoi(stored.Metadata.Annotations[channelAnnotation])
		}
	}
	for _, device := range stored.Status.Allocation.Devices.Results {
		// A claim can also have devices of other drivers.
		if device.Driver == domain {
			read.devices = append(read.devices, device)
		}
	}
	return read, nil
}
