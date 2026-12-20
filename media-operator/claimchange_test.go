package main

import (
	"encoding/json"
	"testing"
)

func TestClaimCreationErrorsLeaveThePlayerWaiting(t *testing.T) {
	for _, resource := range []string{claimsPath("house"), claimsPath("house") + "/movie-devices"} {
		t.Run(resource, func(t *testing.T) {
			cluster := newFakeCluster()
			media := testOperator(t, cluster, make(chan struct{}, 1))
			claim := buildClaim(housePlay("https://example.org/movie"), housePlayer())
			cluster.fails[resource] = true
			mustFail(t, ensureClaim(media.client, claim))
			mustMatch(t, len(cluster.claims), 0)
			delete(cluster.fails, resource)
			mustSucceed(t, ensureClaim(media.client, claim))
			mustMatch(t, len(cluster.claims), 1)
		})
	}
}

func TestAnEmptyDeviceParameterBlockDefaultsToAnObject(t *testing.T) {
	p := housePlayer()
	p.Spec.Sinks[0].Parameters = &DeviceParameters{Driver: audioDriver}
	claim := buildClaim(housePlay("https://example.org/movie"), p)
	mustMatch(t, string(claim.Spec.Devices.Config[0].Opaque.Parameters), "{}")
}

func TestAnInvalidDeviceParameterBlockCannotReplaceAWorkingClaim(t *testing.T) {
	p := housePlayer()
	p.Spec.Sinks[0].Parameters = &DeviceParameters{Driver: audioDriver, Values: json.RawMessage("{")}
	play := housePlay("https://example.org/movie")
	invalid := buildClaim(play, p)
	cluster := newFakeCluster()
	media := testOperator(t, cluster, make(chan struct{}, 1))
	changed, err := media.claimDiverged(invalid)
	mustSucceed(t, err)
	mustMatch(t, changed, true)
	cluster.claims["movie-devices"] = buildClaim(play, housePlayer())
	_, err = media.claimDiverged(invalid)
	mustFail(t, err)
	_, err = sameClaimSpec(invalid.Spec, cluster.claims["movie-devices"].Spec)
	mustFail(t, err)
	cluster.fails[claimsPath("house")+"/movie-devices"] = true
	_, err = media.claimDiverged(invalid)
	mustFail(t, err)
	mustFail(t, media.reconcilePersistent(persistentPair{claim: invalid}, claimRead{}))
	mustMatch(t, countMethod(cluster.requests, "DELETE"), 0)
}
