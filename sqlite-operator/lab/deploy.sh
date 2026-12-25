#!/usr/bin/env bash
source "$(dirname "$0")/environment.sh"
guard
[[ -d ../deploy ]] || { echo 'The sqlite-operator deploy base is required' >&2; exit 1; }
mkdir -p state/deploy
cp label.yaml state/deploy/
# The nodes keep an image that they have under its tag, so a tag would leave
# the previous build running.
digest=$(curl -fsS --max-time 10 -o /dev/null -D - \
    -H 'Accept: application/vnd.oci.image.index.v1+json' -H 'Accept: application/vnd.oci.image.manifest.v1+json' \
    -H 'Accept: application/vnd.docker.distribution.manifest.v2+json' \
    http://127.0.0.1:19550/v2/sqlite-operator/manifests/dev |
    awk 'tolower($1)=="docker-content-digest:" {print $2}' | tr -d '\r')
[[ $digest =~ ^sha256:[a-f0-9]{64}$ ]] || { echo 'The registry has no operator image. Run make images' >&2; exit 1; }
cat > state/deploy/kustomization.yaml <<YAML
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources: [../../../deploy]
patches:
  - path: label.yaml
images:
  - name: ghcr.io/liken-sh/sqlite-operator
    newName: lab.registry:19550/sqlite-operator
    digest: $digest
YAML
timeout --foreground 60 kubectl --kubeconfig="$KUBECONFIG" kustomize state/deploy >state/operator.yaml
grep -q "lab.registry:19550/sqlite-operator@$digest" state/operator.yaml
kube apply -f instruments.yaml
kube rollout status ds/instruments --timeout=300s
kube apply -f state/operator.yaml
kube wait crd/databases.sqlite.liken.sh --for=condition=Established --timeout=120s
kube -n liken-system rollout status deployment/sqlite-operator --timeout=300s
kube -n liken-system rollout status ds/sqlite-operator-node --timeout=300s
