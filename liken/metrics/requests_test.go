package metrics

import (
	"net/http"
	"testing"
)

func TestDirectRequestsCountByOperation(t *testing.T) {
	o := NewOperator("liken-machine-operator", "dev", nil, nil)
	before := scrape(t, o)
	requireSeries(t, before, `liken_api_requests_total{operation="read"} 0`)
	requireSeries(t, before, `liken_api_requests_total{operation="write"} 0`)

	o.CountRequest(http.MethodGet)
	o.CountRequest(http.MethodPatch)
	o.CountRequest(http.MethodDelete)

	body := scrape(t, o)
	requireSeries(t, body, `liken_api_requests_total{operation="read"} 1`)
	requireSeries(t, body, `liken_api_requests_total{operation="write"} 2`)
}

func TestWorkCountsEachDomainIndependently(t *testing.T) {
	o := NewOperator("liken-cluster-operator", "dev", nil, nil)
	work := o.Work("fleet", "flux")
	work.Begin("fleet")
	body := scrape(t, o)
	requireSeries(t, body, `liken_work_total{domain="fleet"} 1`)
	requireSeries(t, body, `liken_work_total{domain="flux"} 0`)
}
