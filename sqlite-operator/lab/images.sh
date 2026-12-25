#!/usr/bin/env bash
source "$(dirname "$0")/environment.sh"
# environment.sh changes to the directory of the lab.
# shellcheck source=../../toolchains/pin.sh
source ../../toolchains/pin.sh
guard
debian=$(image_of debian)
mkdir -p state/build
cp state/workload state/build/
push=127.0.0.1:19550
for stage in writer instruments; do
    name=$stage
    if [[ $stage == writer ]]; then name=workload; fi
    timeout --foreground 600 docker build -f Dockerfile --target "$stage" \
        --build-context "debian=docker-image://$debian" -t "$push/$name:dev" state/build
    timeout --foreground 180 docker push "$push/$name:dev"
done
if [[ -n ${OPERATOR_IMAGE:-} ]]; then
    timeout --foreground 60 docker tag "$OPERATOR_IMAGE" "$push/sqlite-operator:dev"
else
    (cd ../.. && timeout --foreground 900 docker buildx bake sqlite-operator --load \
        --set "sqlite-operator.tags=$push/sqlite-operator:dev")
fi
timeout --foreground 180 docker push "$push/sqlite-operator:dev"
