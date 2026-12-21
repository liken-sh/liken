package main

import (
	"net/http"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

// A Display CRD without the status.node selector makes the adapter
// fall back to live reads. First show the source on a working TV.
func unwatchableDisplay(t *testing.T) (*cecAPI, *cectest.Bus) {
	t.Helper()
	api := startCECAPI(t)
	api.noDisplayNodeField = true
	api.putDisplay(sourceName, "node-1", "1.3.0.0")
	api.putBus(controlBus("den", CECBusAdapter{Machine: "node-1", Display: sourceName}))
	api.putTelevision(sourceTV(true))
	api.surface("media/screen", "full")
	wire := busWithTV(televisionTV(cec.PowerOn))
	_, device := usbAdapter(wire)
	startNode(t, api, "node-1", device)
	api.scanned(t, "node-1")
	pickTheDisplay(wire)
	synctest.Wait()
	mustMatch(t, len(claimsOf(wire)), 1)
	return api, wire
}

func TestAReadFailureIsNotEvidenceThatThePictureWentDark(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		source      TelevisionSource
		withdrawals int
	}{
		{"outage", http.StatusInternalServerError, TelevisionSource{Ready: true, Claim: "media/screen"}, 0},
		{"deleted", http.StatusNotFound, TelevisionSource{Ready: true, Claim: "media/screen"}, 1},
		{"asleep", http.StatusInternalServerError, TelevisionSource{}, 1},
		{"different alternate", http.StatusInternalServerError, TelevisionSource{Ready: true, Claim: "media/screen", AlternateClaim: "media/browser"}, 1},
		{"different claim", http.StatusInternalServerError, TelevisionSource{Ready: true, Claim: "media/other"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api, wire := unwatchableDisplay(t)
				before := api.readCountOf(displayPath(sourceName))
				api.mutex.Lock()
				api.displayFailure = tc.status
				api.mutex.Unlock()
				tv := sourceTV(true)
				tv.Status.Sources[sourceName] = tc.source
				tv.Status.Sources["other"] = TelevisionSource{}
				api.putTelevision(tv)
				synctest.Wait()
				mustMatch(t, api.readCountOf(displayPath(sourceName)) > before, true)
				mustMatch(t, sentOf(wire, cec.OpInactiveSource), tc.withdrawals)
			})
		})
	}
}

func TestActiveSourceKeepsItsInputWhileEitherClaimHasAPicture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		tv := sourceTV(true)
		tv.Status.Sources[sourceName] = TelevisionSource{Ready: true, Claim: "media/screen", AlternateClaim: "media/browser"}
		api := controlling(t, wire, tv)
		api.scanned(t, "node-1")
		api.surface("media/screen", "full")
		synctest.Wait()
		pickTheDisplay(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 1)

		// The Display watch can report the change before the Television watch.
		api.surface("media/browser", "full")
		synctest.Wait()
		mustMatch(t, sentOf(wire, cec.OpInactiveSource), 0)
		askForTheSource(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 2)
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 0)

		api.surface("media/browser", "")
		synctest.Wait()
		mustMatch(t, sentOf(wire, cec.OpInactiveSource), 1)
	})
}

func TestAnAlternateClaimStillRequiresAReadySource(t *testing.T) {
	for _, tc := range []struct {
		name    string
		source  TelevisionSource
		surface string
	}{
		{"asleep", TelevisionSource{Claim: "media/screen", AlternateClaim: "media/browser"}, "media/browser"},
		{"no primary", TelevisionSource{Ready: true, AlternateClaim: "media/browser"}, "media/browser"},
		{"unregistered", TelevisionSource{Ready: true, Claim: "media/screen", AlternateClaim: "media/browser"}, "media/other"},
		{"no claim", TelevisionSource{Ready: true, Claim: "media/screen"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				tv := sourceTV(true)
				tv.Status.Sources[sourceName] = tc.source
				api := controlling(t, wire, tv)
				api.scanned(t, "node-1")
				api.surface(tc.surface, "full")
				synctest.Wait()
				mustMatch(t, reportedPower(t, api, wire), cec.PowerStandby)
			})
		})
	}
}
