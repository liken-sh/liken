#!/usr/bin/env bash
source "$(dirname "$0")/faults.sh"

failed_start() {
    local rc=$1
    if ((rc)); then
        source evidence.sh
        out=state/results/start-$(date +%s%N)
        capture
        down || true
    fi
    exit "$rc"
}

# down cuts the power of the guests, also in the middle of a drill. Their
# disks stay, and up removes what the drill left.
down() {
    local i id result=0
    stop_drill || result=1
    for i in {1..5}; do stop_guest "$i" || result=1; done
    stop_process state/account.pid account || result=1
    stop_process state/switch.pid switch || result=1
    if [[ -s state/registry.id ]]; then
        id=$(<state/registry.id)
        if [[ $id =~ ^[a-f0-9]{64}$ && -z $(timeout --foreground 15 docker ps -aq --no-trunc --filter "id=$id" || echo unknown) ]]; then
            rm -f state/registry.id # The container is gone already.
        elif [[ $id =~ ^[a-f0-9]{64}$ && $(timeout --foreground 15 docker inspect -f '{{.Name}}' "$id") == "/$registry" ]]; then
            timeout --foreground 45 docker rm -f "$id" && rm -f state/registry.id || result=1
        else
            echo 'Refusing an unrecognized registry' >&2
            result=1
        fi
    fi
    return "$result"
}

media() {
    local release=https://releases.liken.sh version=${VERSION:-} digest cli i
    mkdir -p state/channel state/machines
    if [[ ! -s state/version ]]; then
        if [[ -z $version ]]; then
            curl -fsS --max-time 60 "$release/channel.yaml" -o state/channel.yaml
            version=$(sed -n 's/^latest: *//p' state/channel.yaml)
        fi
        [[ $version =~ ^[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9]{3}$ ]]
        curl -fsS --max-time 300 "$release/$version/liken" -o state/bootstrap
        curl -fsS --max-time 60 "$release/$version/release.yaml" -o state/release.yaml
        digest=$(sha256sum state/release.yaml | cut -d' ' -f1)
        chmod +x state/bootstrap
        timeout --foreground 900 state/bootstrap fetch -digest "sha256:$digest" "$release" "$version" state/channel
        echo "$version" >state/version
    fi
    version=$(<state/version)
    cli=state/channel/$version/liken
    chmod +x "$cli"
    cp cluster.yaml state/
    for i in $(each_node); do sed "s/node-N/node-$i/g;s/0.N\//0.$i\//" machine.yaml >"state/machines/node-$i.yaml"; done
    [[ -f state/identity/token ]] || timeout --foreground 60 "$cli" mint state/identity
    timeout --foreground 60 "$cli" kubeconfig -server "$api" state
    sha256sum "$KUBECONFIG" >state/credential.sha256
    guard
    if [[ ! -s state/install.cpio ]]; then
        timeout --foreground 60 "$cli" layer state state/identity state/deployment.cpio
        timeout --foreground 300 "$cli" media "state/channel/$version" state/deployment.cpio state/install.tmp
        mv state/install.tmp state/install.cpio
    fi
}

up() {
    local i
    if [[ -e $KUBECONFIG || -e state/credential.sha256 ]]; then guard; fi
    [[ ! -f state/count || $(<state/count) == "$NODES" ]] || { echo "Use NODES=$(<state/count) or move state aside" >&2; exit 1; }
    [[ ! -s state/switch.pid && ! -s state/registry.id ]] || { echo 'Run make down first' >&2; exit 1; }
    echo "$NODES" >state/count
    trap 'failed_start $?' EXIT
    media
    rm -f state/link.sock state/registry.id
    start_service switch
    mkdir -p state/registry
    timeout --foreground 180 docker run --cidfile state/registry.id -d --name "$registry" -p 127.0.0.1:19550:5000 \
        -v "$PWD/state/registry:/var/lib/registry" registry:3.0.0 >/dev/null
    # Install sequentially before starting any disk boots.
    for i in $(each_node); do [[ -f state/node-$i/installed ]] || guest "$i" install; done
    for i in $(each_node); do guest "$i" run; ready "$i"; done
    kube wait --for=create namespace/liken-system --timeout=180s
    for i in $(each_node); do
        kube wait "machine/node-$i" --for=create --for="jsonpath={.status.version.liken}=$(cat state/version)" --timeout=300s
    done
    repair
}
case ${1:-} in up) up ;; down) down ;; *) exit 2 ;; esac
