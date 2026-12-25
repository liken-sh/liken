#!/usr/bin/env bash
# shellcheck source=environment.sh
source "$(dirname "${BASH_SOURCE[0]}")/environment.sh"

guest() {
    local i=$1 mode=$2 dir=state/node-$1 forward='' disk version
    [[ $i =~ ^[1-5]$ && $i -le $NODES && ! -s $dir/qemu.pid ]] || return 1
    version=$(<state/version)
    [[ $i != 1 ]] || forward=,hostfwd=tcp:127.0.0.1:19543-:6443
    local -a args=(
        -name "sqlite-lab-$i" -pidfile "$PWD/$dir/qemu.pid"
        -accel kvm -accel tcg -cpu max -smp 3 -display none -monitor none
        -drive 'if=pflash,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd'
        -drive "if=pflash,format=raw,file=$dir/vars.fd"
        -netdev "user,id=uplink$forward" -device "virtio-net-pci,netdev=uplink,mac=52:54:00:53:51:0$i"
        -netdev "socket,id=cluster,udp=127.0.0.1:19570,localaddr=127.0.0.1:1957$i"
        -device "virtio-net-pci,netdev=cluster,mac=52:54:00:53:52:0$i"
    )
    for disk in state pods boot; do
        args+=(-drive "file=$dir/$disk.raw,format=raw,cache=none,if=none,id=$disk"
            -device "virtio-blk-pci,drive=$disk,serial=liken-node-$i-$disk")
    done
    # The same as above, with names, so that fail_disk can put a driver with
    # errors between the two layers. QEMU would join reads of the guest, and one
    # bad sector would then fail its neighbors too. The path of a socket has to
    # be short.
    args+=(-qmp "unix:$dir/qmp.sock,server=on,wait=off"
        -blockdev "driver=file,node-name=data-file,filename=$dir/data.raw,cache.direct=on"
        -blockdev "driver=raw,node-name=data,file=data-file,cache.direct=on"
        -device "virtio-blk-pci,drive=data,write-cache=on,request-merging=off,serial=liken-node-$i-data")
    if [[ $mode == install ]]; then
        mkdir -p "$dir"
        for disk in state pods boot data; do
            # A disk without the file installed is from an install that stopped.
            rm -f "$dir/$disk.raw"
            qemu-img create -f raw "$dir/$disk.raw" 4G
        done
        cp /usr/share/OVMF/OVMF_VARS_4M.fd "$dir/vars.fd"
        timeout --foreground -k 10 600 qemu-system-x86_64 "${args[@]}" -m 4096 -no-reboot \
            -kernel "state/channel/$version/vmlinuz" -initrd state/install.cpio \
            -append "console=ttyS0 rootfstype=ramfs rdinit=/liken liken.machine=node-$i liken.install liken.reinstall" \
            -serial "file:$dir/install.log" </dev/null >"$dir/qemu.log" 2>&1
        grep -aq 'liken: installed to slot' "$dir/install.log"
        touch "$dir/installed"
    else
        [[ -e $dir/installed ]] || return 1
        rm -f "$dir/failing"
        # The end of the previous boot can explain a failure of this one.
        if [[ -e $dir/console.log ]]; then mv "$dir/console.log" "$dir/previous.log"; fi
        : > "$dir/console.log"
        timeout --foreground 30 qemu-system-x86_64 "${args[@]}" -m 1024 -daemonize \
            -serial "file:$dir/console.log" </dev/null >>"$dir/qemu.log" 2>&1
    fi
}

console() (
    local log=state/node-$1/console.log pattern=$2 pid
    exec 7< <(exec tail -n +1 -f "$log")
    pid=$!
    trap 'kill "$pid" 2>/dev/null || true' EXIT
    timeout --foreground 300 grep -aEm1 "$pattern" <&7
)

ready() {
    console "$1" 'liken: k3s \(pid [0-9]+\) is ready'
    kube wait "node/node-$1" --for=create --for=condition=Ready --timeout=300s
}

stop_guest() { stop_process "state/node-$1/qemu.pid" "sqlite-lab-$1" "${2:-TERM}"; }
