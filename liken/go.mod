// One module for the whole repo. liken's Go programs, the init that
// boots the machine (init/), the operators that manage the machines
// and the fleet from inside the cluster (machine-operator/ and
// cluster-operator/), and the log relays that carry its streams
// into the cluster (logs/), version together (one VERSION file stamps
// every binary), release together (one initramfs), and share
// the API packages (api/ for the grammar every document speaks,
// machine/ and cluster/ for the documents themselves). Multiple
// modules are for code that versions and releases independently, and
// nothing here does, so a single module fits. It also means a shared
// package is just an import, with no publishing or replace directives
// required.
module github.com/liken-sh/liken/liken

go 1.27.5

require (
	// verify's test reads the trusted root's pin.toml with it, the
	// reader that toolchains/manifest uses for every manifest.
	github.com/BurntSushi/toml v1.6.0
	github.com/beevik/ntp v1.6.0
	github.com/google/go-containerregistry v0.22.1
	github.com/insomniacslk/dhcp v0.0.0-20261014062924-c6bb46ad3f3a
	github.com/klauspost/compress v1.21.0
	github.com/liken-sh/liken/brand v0.0.0
	// The client, the watch, and the cache that liken's operators share
	// with the other operators. The module is in this repository, and the
	// replace below builds against the copy in the tree, so no version of
	// it is published.
	github.com/liken-sh/liken/kubernetes v0.0.0
	// releases/sbom reads each pin's manifest through it, the reader
	// that also writes the record an image carries, so both SBOMs read
	// a manifest the same way.
	github.com/liken-sh/liken/toolchains/manifest v0.0.0
	github.com/prometheus/client_golang v1.25.0
	// releases/sbom checks each SBOM against the CycloneDX schema in
	// releases/sbom/schema with it, before it writes the file.
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	// verify checks the Sigstore bundles of a release's files and of an
	// image's signature with it, in-process, so a person needs no cosign.
	github.com/sigstore/sigstore-go v1.4.2
	github.com/vishvananda/netlink v1.3.1
	golang.org/x/crypto v0.62.0
	golang.org/x/sys v0.51.0
	google.golang.org/grpc v1.86.0
	gopkg.in/evanphx/json-patch.v4 v4.13.0
	k8s.io/api v0.37.4
	// The operators watch the API server through client-go's reflector
	// (kubernetes/informer), and the cluster operator elects its leader
	// through kubernetes/election, which uses client-go's leaderelection.
	// Both follow the same minor as the API server they talk to, the
	// Kubernetes version k3s/VERSION names.
	k8s.io/apimachinery v0.37.4
	k8s.io/client-go v0.37.4
	// machine-operator's tests evaluate the claims of the device operators
	// with its cel package, the one that the scheduler uses. No program
	// links it.
	k8s.io/dynamic-resource-allocation v0.37.4
	// The DRA plugin API that the node's kubelet calls. This side of a
	// gRPC contract must not lead the side that answers it, so the pin
	// follows the Kubernetes version that k3s/VERSION names: kubelet
	// v0.X.Y goes with k3s v1.X.Y.
	k8s.io/kubelet v0.37.4
	sigs.k8s.io/yaml v1.6.0
)

require (
	cel.dev/expr v0.25.3 // indirect
	filippo.io/edwards25519 v1.2.0 // indirect
	github.com/alexflint/go-arg v1.6.1 // indirect
	github.com/alexflint/go-scalar v1.2.0 // indirect
	github.com/antlr4-go/antlr/v4 v4.13.1 // indirect
	github.com/asaskevich/govalidator v0.0.0-20230301143203-a9d515a09cc2 // indirect
	github.com/aws/aws-sdk-go-v2 v1.51.2 // indirect
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.8.2 // indirect
	github.com/aws/aws-sdk-go-v2/credentials v1.22.3 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.20 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.20 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.20 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.32 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.11.21 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.20 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.21.2 // indirect
	github.com/aws/aws-sdk-go-v2/service/s3 v1.119.3 // indirect
	github.com/aws/smithy-go v1.32.1 // indirect
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/blang/semver/v4 v4.0.0 // indirect
	github.com/cenkalti/backoff/v5 v5.0.3 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/cyberphone/json-canonicalization v0.0.0-20261011152517-32a48195b9b2 // indirect
	github.com/davecgh/go-spew v1.1.2-0.20180830191138-d8f796af33cc // indirect
	github.com/digitorus/pkcs7 v0.0.0-20261207145846-7cfcfa4eef35 // indirect
	github.com/digitorus/timestamp v0.0.0-20260914073129-b4b58b92aa51 // indirect
	github.com/docker/cli v29.10.2+incompatible // indirect
	github.com/docker/docker-credential-helpers v0.9.14 // indirect
	github.com/emicklei/go-restful/v3 v3.14.0 // indirect
	github.com/fxamacker/cbor/v2 v2.10.0 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/go-openapi/analysis v1.0.4 // indirect
	github.com/go-openapi/core/json v0.0.5 // indirect
	github.com/go-openapi/errors v0.22.9 // indirect
	github.com/go-openapi/go-yaml v0.0.8 // indirect
	github.com/go-openapi/jsonpointer v1.0.4 // indirect
	github.com/go-openapi/jsonreference v1.0.4 // indirect
	github.com/go-openapi/loads v0.26.1 // indirect
	github.com/go-openapi/runtime v0.34.1 // indirect
	github.com/go-openapi/runtime/server-middleware v0.34.1 // indirect
	github.com/go-openapi/spec v1.0.4 // indirect
	github.com/go-openapi/strfmt v0.28.1 // indirect
	github.com/go-openapi/swag v0.31.0 // indirect
	github.com/go-openapi/swag/cmdutils v0.31.0 // indirect
	github.com/go-openapi/swag/conv v0.31.0 // indirect
	github.com/go-openapi/swag/fileutils v0.31.0 // indirect
	github.com/go-openapi/swag/jsonutils v0.31.0 // indirect
	github.com/go-openapi/swag/loading v0.31.0 // indirect
	github.com/go-openapi/swag/mangling v0.31.0 // indirect
	github.com/go-openapi/swag/netutils v0.31.0 // indirect
	github.com/go-openapi/swag/pools v0.31.0 // indirect
	github.com/go-openapi/swag/stringutils v0.31.0 // indirect
	github.com/go-openapi/swag/typeutils v0.31.0 // indirect
	github.com/go-openapi/swag/yamlutils v0.31.0 // indirect
	github.com/go-openapi/validate v1.0.6 // indirect
	github.com/go-viper/mapstructure/v2 v2.5.0 // indirect
	github.com/golang/freetype v0.0.0-20170609003504-e2365dfdc4a0 // indirect
	github.com/google/cel-go v0.29.2 // indirect
	github.com/google/gnostic-models v0.7.3 // indirect
	github.com/google/go-github/v88 v88.0.0 // indirect
	github.com/google/go-querystring v1.2.0 // indirect
	github.com/google/trillian v1.8.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/grpc-ecosystem/grpc-gateway/v2 v2.34.0 // indirect
	github.com/in-toto/attestation v1.2.0 // indirect
	github.com/in-toto/in-toto-golang v0.11.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/json-iterator/go v1.1.12 // indirect
	github.com/mattn/go-colorable v0.1.16 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/mdlayher/packet v1.2.0 // indirect
	github.com/mdlayher/socket v0.8.0 // indirect
	github.com/modern-go/concurrent v0.0.0-20180306012644-bacd9c7ef1dd // indirect
	github.com/modern-go/reflect2 v1.0.3-0.20250322232337-35a7c28c31ee // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/narqo/go-badge v0.0.0-20230821190521-c9a75c019a59 // indirect
	github.com/oklog/ulid/v2 v2.1.2 // indirect
	github.com/opencontainers/go-digest v1.0.0 // indirect
	github.com/opencontainers/image-spec v1.1.1 // indirect
	github.com/pandatix/go-abnf v0.5.5 // indirect
	github.com/pierrec/lz4/v4 v4.1.35 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/pmezard/go-difflib v1.0.1-0.20181226105442-5d4384ee4fb2 // indirect
	github.com/prometheus/client_model v0.6.3 // indirect
	github.com/prometheus/common v0.74.0 // indirect
	github.com/prometheus/procfs v0.23.0 // indirect
	github.com/rs/zerolog v1.35.1 // indirect
	github.com/secure-systems-lab/go-securesystemslib v0.11.1 // indirect
	github.com/shibumi/go-pathspec v1.3.0 // indirect
	github.com/sigstore/protobuf-specs v0.5.3-0.20261112181914-a84bc5ff572a // indirect
	github.com/sigstore/rekor v1.6.6 // indirect
	github.com/sigstore/rekor-tiles/v2 v2.4.11 // indirect
	github.com/sigstore/sigstore v1.11.4 // indirect
	github.com/sigstore/timestamp-authority/v2 v2.2.2 // indirect
	github.com/sirupsen/logrus v1.10.2 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.1.0 // indirect
	github.com/theupdateframework/go-tuf/v2 v2.6.0 // indirect
	github.com/transparency-dev/formats v0.1.1 // indirect
	github.com/transparency-dev/merkle v0.0.2 // indirect
	github.com/u-root/uio v0.0.0-20261214083158-eb4078272663 // indirect
	github.com/vishvananda/netns v0.0.5 // indirect
	github.com/vladopajic/go-test-coverage/v2 v2.23.1 // indirect
	github.com/x448/float16 v0.8.4 // indirect
	github.com/youmark/pkcs8 v0.0.0-20240726163527-a2c0da244d78 // indirect
	go.opentelemetry.io/auto/sdk v1.2.2 // indirect
	go.opentelemetry.io/otel v1.48.0 // indirect
	go.opentelemetry.io/otel/log v1.48.0 // indirect
	go.opentelemetry.io/otel/metric v1.48.0 // indirect
	go.opentelemetry.io/otel/trace v1.48.0 // indirect
	go.yaml.in/yaml/v2 v2.4.5 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/exp v0.0.0-20261113113407-e3970619a1a4 // indirect
	golang.org/x/exp/typeparams v0.0.0-20261221221335-b60be12c2001 // indirect
	golang.org/x/image v0.49.0 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/oauth2 v0.38.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/term v0.49.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/time v0.16.0 // indirect
	golang.org/x/tools v0.54.0 // indirect
	google.golang.org/genproto/googleapis/api v0.0.0-20261214173527-5f09e1c32006 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261214173527-5f09e1c32006 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
	gopkg.in/inf.v0 v0.9.1 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
	gotest.tools/v3 v3.5.2 // indirect
	honnef.co/go/tools v0.8.2 // indirect
	k8s.io/apiserver v0.37.4 // indirect
	k8s.io/component-base v0.37.4 // indirect
	k8s.io/klog/v2 v2.140.0 // indirect
	k8s.io/kube-openapi v0.0.0-20260721132016-d427ff9ee9ad // indirect
	k8s.io/utils v0.0.0-20260626114624-be93311217bd // indirect
	sigs.k8s.io/json v0.0.0-20250730193827-2d320260d730 // indirect
	sigs.k8s.io/randfill v1.0.0 // indirect
	sigs.k8s.io/structured-merge-diff/v6 v6.4.2 // indirect
)

tool (
	github.com/vladopajic/go-test-coverage/v2
	honnef.co/go/tools/cmd/staticcheck
)

// brand is a component in this repository, so every consumer builds
// against the tree beside it and never against a published version.
replace github.com/liken-sh/liken/brand => ../brand

replace github.com/liken-sh/liken/kubernetes => ../kubernetes

replace github.com/liken-sh/liken/toolchains/manifest => ../toolchains/manifest
