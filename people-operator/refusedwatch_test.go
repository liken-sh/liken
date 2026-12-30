package main

import (
	"testing"
	"testing/synctest"
)

// No Person gets a thumbnail until the operator may read them.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startFakeAPI(t)
		api.putPerson(ada(""))
		refusal := api.server.Refuse("people")
		w := startWorldOn(t, api)
		refusal.Outlast(t, w.log, func() bool { return api.person(t, "ada").Status.Thumbnail != "" })
	})
}
