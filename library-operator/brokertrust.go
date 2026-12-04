package main

// The operator's own connection to its Broker. A pod reads the broker's
// CA from a projected volume, but the operator reads it from the
// ClusterTrustBundles that status.trustBundle selects, through the API
// server. A static projection in the operator's Deployment could not
// follow a change to the Broker, such as an external Broker that names
// another CA. The operator's certificate is a podCertificate volume of
// its Deployment at the fixed paths of every client.

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

const clusterTrustBundlesPath = "/apis/certificates.k8s.io/v1/clustertrustbundles"

// The fields of a ClusterTrustBundle that the operator reads.
type clusterTrustBundle struct {
	Spec struct {
		TrustBundle string `json:"trustBundle"`
	} `json:"spec"`
}

type clusterTrustBundleList struct {
	Items []clusterTrustBundle `json:"items"`
}

// dialBroker dials the address that the Broker has now, and checks the
// broker against the CA that its status selects now.
func (o *operator) dialBroker(ctx context.Context) (net.Conn, error) {
	state := o.brokerTarget.snapshot()
	dialer := o.brokerDialer
	dialer.address = state.address
	dialer.roots = func(ctx context.Context) (*x509.CertPool, error) {
		return readBrokerTrust(ctx, o.client, state.trust)
	}
	return dialer.dial(ctx)
}

// readBrokerTrust reads the CAs that a trust projection selects. A nil
// projection is the CAs of the image.
func readBrokerTrust(ctx context.Context, c *apiclient.Client, trust *ClusterTrustBundleProjection) (*x509.CertPool, error) {
	if trust == nil {
		return nil, nil
	}
	if trust.Name != nil {
		bundle, err := apiclient.Get[clusterTrustBundle](c.WithContext(ctx), clusterTrustBundlesPath+"/"+*trust.Name)
		if err != nil {
			return nil, fmt.Errorf("reading the ClusterTrustBundle %s: %w", *trust.Name, err)
		}
		return certificatePool([]byte(bundle.Spec.TrustBundle), "the ClusterTrustBundle "+*trust.Name)
	}
	query := url.Values{}
	if trust.SignerName != nil {
		query.Set("fieldSelector", "spec.signerName="+*trust.SignerName)
	}
	if trust.LabelSelector != nil {
		var terms []string
		for key, value := range trust.LabelSelector.MatchLabels {
			terms = append(terms, key+"="+value)
		}
		slices.Sort(terms)
		query.Set("labelSelector", strings.Join(terms, ","))
	}
	var list clusterTrustBundleList
	if err := c.WithContext(ctx).RequestJSON(http.MethodGet, clusterTrustBundlesPath+"?"+query.Encode(), nil, &list); err != nil {
		return nil, fmt.Errorf("listing the ClusterTrustBundles of the broker's CA: %w", err)
	}
	var encoded []byte
	for _, bundle := range list.Items {
		encoded = append(encoded, bundle.Spec.TrustBundle...)
		encoded = append(encoded, '\n')
	}
	if len(list.Items) == 0 {
		return nil, errors.New("no ClusterTrustBundle matches the broker's status.trustBundle")
	}
	return certificatePool(encoded, "the ClusterTrustBundles of the broker's CA")
}
