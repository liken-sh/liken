package main

// StartGuider is the last activation step. It starts PHD2, connects it
// to the guide camera and the mount, and leaves it idle. The operator
// never loops, calibrates, or guides, because calibration needs a
// tracking mount and a star. The holder aligns the mount, starts
// tracking, and then starts guiding in PHD2.
//
// StopGuider runs before Disconnect and deletes the guider's pod, so
// PHD2 never sees its devices disconnect and never runs its reconnect
// code. That code can open a modal progress dialog, and a modal dialog
// ends PHD2 on a compositor with no seat. StopWork, which runs earlier,
// stops PHD2's exposures and guiding (deactivation.go).

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
	"github.com/liken-sh/liken/observatory-operator/phd2"
)

// guiderOf returns the first Guider of guidersOf by name, or nil when
// the telescope has none.
func (t *tree) guiderOf(telescope string) *observatory.Guider {
	if guiders := t.guidersOf(telescope); len(guiders) > 0 {
		return guiders[0]
	}
	return nil
}

// guiderDevices returns the guide camera and the mount that a Guider
// uses, and the guide tube's focal length. mount is nil when the
// telescope has no Mount and the Guider pulses through the camera.
func (t *tree) guiderDevices(ref serverRef, guider *observatory.Guider) (camera, mount *device, focalLength float64, err error) {
	train, ok := t.trains[guider.Spec.OpticalTrain]
	if !ok || train.Spec.Telescope != ref.name {
		return nil, nil, 0, fmt.Errorf("missing OpticalTrain %s on Telescope %s", guider.Spec.OpticalTrain, ref.name)
	}
	for _, d := range t.devicesOf(ref, observatory.CameraKind) {
		if d.object.Spec.OpticalTrain == train.Metadata.Name {
			camera = d
			break
		}
	}
	if camera == nil {
		return nil, nil, 0, fmt.Errorf("no Camera on OpticalTrain %s", train.Metadata.Name)
	}
	if mounts := t.devicesOf(ref, observatory.MountKind); len(mounts) > 0 {
		mount = mounts[0]
	} else if guider.Spec.Pulses == observatory.PulsesMount {
		return nil, nil, 0, fmt.Errorf("no Mount on Telescope %s to send the pulses to", ref.name)
	}
	if tube, ok := t.tubeSpec(train.Spec.OpticalTube); ok {
		focalLength = tube.FocalLength
	}
	return camera, mount, focalLength, nil
}

// guiderName returns the name of a guider's pod, Service, and
// ConfigMap.
func guiderName(guider *observatory.Guider) string {
	return generatedName(observatory.GuiderKind, guider.Metadata.Name)
}

// guiderGear returns the INDI device names for PHD2's profile, and
// false when the camera or the mount has no entry in handles yet.
func guiderGear(camera, mount *device, focalLength float64, handles map[string]handle) (guiderEquipment, bool) {
	gear := guiderEquipment{focalLength: focalLength}
	h, ok := handles[camera.key()]
	if !ok {
		return gear, false
	}
	gear.camera = h.name
	if mount != nil {
		h, ok := handles[mount.key()]
		if !ok {
			return gear, false
		}
		gear.mount = h.name
	}
	return gear, true
}

// ensureFiles creates the ConfigMap, or updates it when its data
// differs from built.
func (o *operator) ensureFiles(ctx context.Context, report func(string), t *tree, built *configMap) error {
	name := built.Metadata.Name
	held, ok := t.configMaps[name]
	switch {
	case !ok:
		return o.send(ctx, report, "creating ConfigMap "+name, func() error {
			return o.create("/api/v1/namespaces/"+o.namespace+"/configmaps", built)
		})
	case maps.Equal(held.Data, built.Data):
		return nil
	}
	next := *built
	next.Metadata.ResourceVersion = held.Metadata.ResourceVersion
	return o.send(ctx, report, "updating ConfigMap "+name, func() error {
		return o.writeJSON(http.MethodPut, configMapPath(o.namespace, name), next)
	})
}

// startGuider creates the guider's ConfigMap, pod, and Service, waits
// until PHD2's event server accepts the operator's connection, and
// connects PHD2 to its camera and mount.
func (r *runner) startGuider(ctx context.Context, w *stepWork) (outcome, error) {
	t := r.o.snapshot()
	ref, telescope, _, err := r.telescope(t)
	if err != nil {
		return outcome{}, err
	}
	guider := t.guiderOf(telescope.Metadata.Name)
	if guider == nil {
		return skipped("no Guider for Telescope %s", telescope.Metadata.Name)
	}
	camera, mount, focalLength, err := t.guiderDevices(ref, guider)
	if err != nil {
		return outcome{}, err
	}
	wanted := []*device{camera}
	if mount != nil {
		wanted = append(wanted, mount)
	}
	handles, err := r.o.waitDefined(ctx, w.report, r.keeper(), ref, wanted)
	if err != nil {
		return outcome{}, err
	}
	gear, _ := guiderGear(camera, mount, focalLength, handles)
	if _, err := r.o.startGuiderPod(ctx, w.report, nil, ref, guider, gear); err != nil {
		return outcome{}, err
	}
	conn, err := r.o.waitGuider(ctx, w.report, r.keeper(), ref, guider, gear)
	if err != nil {
		return outcome{}, err
	}
	if err := r.o.connectGuider(ctx, w.report, conn, gear); err != nil {
		return outcome{}, err
	}
	return done("connected PHD2 to %s", gearText(gear))
}

func gearText(gear guiderEquipment) string {
	text := "camera " + gear.camera
	if gear.mount != "" {
		text += " and mount " + gear.mount
	}
	return text
}

// startGuiderPod creates the guider's ConfigMap, pod, and Service, or
// updates them, and reports whether it created the pod.
func (o *operator) startGuiderPod(ctx context.Context, report func(string), carried *replacements, ref serverRef, guider *observatory.Guider, gear guiderEquipment) (bool, error) {
	files, built, svc, err := guiderPod(o.namespace, ref, guider, gear)
	if err != nil {
		return false, err
	}
	if err := o.dropOtherGear(ctx, report, built, files); err != nil {
		return false, err
	}
	if err := o.ensureFiles(ctx, report, o.snapshot(), files); err != nil {
		return false, err
	}
	return o.ensure(ctx, report, carried, built, svc, nil)
}

// dropOtherGear deletes the pod of a guider that runs with other equipment
// than the session asks for, when the pod is from an operator that did not
// write annotationSource. Only the profile in the ConfigMap shows what such
// a pod runs, so this comes before ensureFiles writes the new profile.
func (o *operator) dropOtherGear(ctx context.Context, report func(string), built *pod, files *configMap) error {
	name := built.Metadata.Name
	t := o.snapshot()
	running, ok := t.pods[name]
	held, kept := t.configMaps[name]
	if !ok || !kept || running.Metadata.Annotations[annotationSource] != "" {
		return nil
	}
	had := profileGear(held.Data[profileKey])
	if had == "" || had == profileGear(files.Data[profileKey]) {
		return nil
	}
	if err := o.send(ctx, report, fmt.Sprintf("replacing pod %s: its equipment changed", name), func() error { return o.deleteObject(podPath(o.namespace, name)) }); err != nil {
		return err
	}
	return o.waitFor(ctx, report, func(t *tree) (bool, string, error) {
		p, ok := t.pods[name]
		return !ok || p.Metadata.UID != running.Metadata.UID, "waiting for the earlier pod " + name + " to stop", nil
	})
}

// waitGuider waits until the guider's pod is Ready and the operator's
// connection to PHD2's event server is open. keeper creates the pod
// again when it is gone or ended.
func (o *operator) waitGuider(ctx context.Context, report func(string), keeper *podKeeper, ref serverRef, guider *observatory.Guider, gear guiderEquipment) (*guiderConn, error) {
	name := guiderName(guider)
	var conn *guiderConn
	err := o.waitFor(ctx, report, func(t *tree) (bool, string, error) {
		if acted, waiting, err := keeper.keepGuider(ctx, report, t, ref, guider, gear); acted || err != nil {
			return false, waiting, err
		}
		p, ok := t.pods[name]
		if !ok || !p.ready() {
			phase := "not created"
			if ok {
				phase = firstNonEmpty(p.Status.Phase, "Pending")
			}
			return false, fmt.Sprintf("waiting for pod %s (%s)", name, phase), nil
		}
		c, ok := o.guiderConns.get(name)
		if !ok || !c.client.State().Open {
			return false, "waiting for PHD2's event server on " + name, nil
		}
		conn = c
		return true, "", nil
	})
	return conn, err
}

func equipment(s phd2.State) bool { return s.Equipment != nil && *s.Equipment }

// connectGuider sends set_connected and waits until PHD2 reports its
// camera and mount connected. PHD2 refuses set_connected while it
// captures, so connectGuider sends nothing when the equipment is
// already connected.
func (o *operator) connectGuider(ctx context.Context, report func(string), conn *guiderConn, gear guiderEquipment) error {
	if equipment(conn.client.State()) {
		return nil
	}
	report("connecting PHD2 to " + gearText(gear))
	if err := conn.client.SetConnected(ctx, true); err != nil {
		return fmt.Errorf("PHD2 did not connect %s: %w", gearText(gear), err)
	}
	return conn.client.WaitFor(ctx, equipment)
}

// stopGuider deletes the guider's pod, Service, and ConfigMap.
func (r *runner) stopGuider(ctx context.Context, w *stepWork) (outcome, error) {
	ref := serverRef{observatory.TelescopeKind, r.res.Spec.Telescope}
	stopped, err := r.o.stopPods(ctx, w.report, func(l map[string]string) bool {
		return l[labelServer] == ref.String() && l[labelRole] == roleGuider
	})
	if err != nil {
		return outcome{}, err
	}
	if len(stopped) == 0 {
		return skipped("no guider pod running")
	}
	return done("stopped %s", strings.Join(stopped, ", "))
}

// stopCapture stops PHD2's exposures and guiding, for StopWork. It
// finds PHD2 through the guider pods of the telescope's server and not
// through the Guider, because a Guider has no finalizer: a person can
// delete the Guider together with the reservation while PHD2 still
// guides.
//
// The operator can have no connection to PHD2 at that moment: it has just
// restarted, or the connection just ended. PHD2 guides on without it, and
// its pulses would reach a mount that parks. So stopCapture waits for the
// connection until ctx ends, and again when it ends before PHD2 stopped.
func (r *runner) stopCapture(ctx context.Context, w *stepWork) (string, error) {
	ref := serverRef{observatory.TelescopeKind, r.res.Spec.Telescope}
	var stopped []string
	for _, name := range r.o.snapshot().podNames(func(l map[string]string) bool {
		return l[labelServer] == ref.String() && l[labelRole] == roleGuider
	}) {
		was := ""
		for {
			conn, err := r.guidingPHD2(ctx, w, name)
			if err != nil {
				return "", err
			}
			if conn == nil {
				break
			}
			state := conn.client.State()
			if !state.Open || !capturing(state) {
				continue
			}
			was = state.AppState
			w.report("stopping PHD2, which is " + was)
			err = conn.client.StopCapture(ctx)
			switch {
			case errors.Is(err, phd2.ErrNotConnected), errors.Is(err, phd2.ErrDisconnected):
				continue
			case err != nil:
				return "", fmt.Errorf("stopping PHD2: %w", err)
			}
			if err := conn.client.WaitFor(ctx, func(s phd2.State) bool { return !s.Open || !capturing(s) }); err != nil {
				return "", fmt.Errorf("waiting for PHD2 to stop %s: %w", was, err)
			}
		}
		if was != "" {
			stopped = append(stopped, "stopped PHD2, which was "+was)
		}
	}
	return strings.Join(stopped, "; "), nil
}

// guidingPHD2 returns the connection to a guider's PHD2 that captures, or
// nil when it doesn't. It waits until PHD2 has said what it does, as long
// as the guider can be guiding (canGuide).
func (r *runner) guidingPHD2(ctx context.Context, w *stepWork, name string) (*guiderConn, error) {
	var guiding *guiderConn
	err := r.o.waitFor(ctx, w.report, func(t *tree) (bool, string, error) {
		if c, ok := r.o.guiderConns.get(name); ok {
			if state := c.client.State(); state.Open && state.AppState != "" {
				if capturing(state) {
					guiding = c
				}
				return true, "", nil
			}
		}
		return !r.canGuide(t.pods[name]), "waiting for PHD2 on " + name, nil
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("timed out after %s: PHD2 in pod %s did not answer, so it can still be guiding: delete the pod and retry", duration(abortLimit), name)
	}
	return guiding, err
}

// canGuide reports whether the PHD2 of a guider's pod can be guiding while
// the operator has no connection to it. A pod that is not Ready counts,
// because Kubernetes also marks the pods of a node that it can't reach, and
// PHD2 runs on there. Nothing guides before StartGuider is done, because
// PHD2 has no camera and no mount until then.
func (r *runner) canGuide(p *pod) bool {
	started := r.step(observatory.StepStartGuider)
	return p != nil && p.Status.Phase == "Running" && started != nil && started.State == observatory.StepDone
}

// capturing reports whether PHD2 is looping, calibrating, or guiding.
func capturing(s phd2.State) bool {
	switch observatory.GuiderState(s.AppState) {
	case observatory.GuiderStopped, observatory.GuiderSelected, "":
		return false
	}
	return true
}

// guiderLimit is the deadline for the steady runner to create a
// guider's pod again and connect PHD2, as setUpLimit is for one
// device.
const guiderLimit = 2 * time.Minute
