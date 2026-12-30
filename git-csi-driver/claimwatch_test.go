package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// Each volume has a watch of its own claim.
func TestTheLogNamesTheClaimOfARefusedWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := testNode(t, &logbook{})
		boundVolume(t, n, "config", "")
		cluster(t, n).PrependReactor("*", "persistentvolumeclaims", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(corev1.Resource("persistentvolumeclaims"), "config", nil)
		})
		logged, log := apiservertest.CaptureLog(t)
		ctx, stop := context.WithCancel(logged)
		over := followArming(t, n, ctx, volumeNamed("config"))
		time.Sleep(time.Minute)
		if lines := log.About(`watch="PersistentVolumeClaim home/config"`); len(lines) != 1 {
			t.Errorf("%d lines name the claim, want 1", len(lines))
		}
		stop()
		<-over
	})
}
