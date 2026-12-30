package podcertificates_test

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The signer tries a step of the CA again for as long as the API server refuses
// its write.
func TestAStepThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &apiservertest.Log{}
		w := newWorld(t)
		w.config.Log = log
		w.api.fault("POST /api/v1/namespaces/liken-system/secrets", http.StatusForbidden)
		w.start(t)
		time.Sleep(55 * time.Minute)
		w.api.fault("POST /api/v1/namespaces/liken-system/secrets", 0)
		time.Sleep(5 * time.Minute)
		if lines := log.Lines(); len(lines) != 2 {
			t.Errorf("the log has %q, want a line for the first failure and one for the step that works", lines)
		}
	})
}
