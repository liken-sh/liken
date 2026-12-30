package main

import (
	"testing"
	"testing/synctest"
)

// No Solver gets its Deployment until the operator may read them.
func TestARefusedWatchIsLoggedOnceAndTheOperatorGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startFakeAPI(t)
		api.put(solversPath, solverObject("lab", nil))
		refusal := api.server.Refuse("solvers")
		w := startWorkloadsOn(t, api, nil)
		refusal.Outlast(t, w.log, func() bool { return api.get(deploymentsPath, "observatory", "lab-solver") != nil })
	})
}
