#!/usr/bin/env bash
source "$(dirname "$0")/faults.sh"
guard
exec 6>state/drill.lock
if ! flock -n 6 || owns state/drill.pid run.sh; then echo 'A drill is already running' >&2; exit 1; fi
export SEED=${SEED:-42} CUTS=${CUTS:-100} MIX_SECONDS=${MIX_SECONDS:-3600}
[[ $SEED =~ ^[0-9]{1,9}$ ]] || { echo 'SEED must be a number of at most 9 digits' >&2; exit 2; }
[[ $CUTS =~ ^[1-9][0-9]{0,2}$ ]] || { echo 'CUTS must be 1 to 999' >&2; exit 2; }
[[ $MIX_SECONDS =~ ^[1-9][0-9]{0,4}$ ]] || { echo 'MIX_SECONDS must be 1 to 99999' >&2; exit 2; }
for name; do
    [[ $name =~ ^[a-z-]+$ && -f drills/$name.sh ]] || { echo "No drill has the name $name" >&2; exit 2; }
done
mkdir -p state/results
table=state/results/$(date -u +%Y%m%d-%H%M%S).tsv
printf 'drill\tresult\tseconds\tmeasured\tliken\tqemu\tkubelet\toperator\tworkload\tseed\tartifacts\n' > "$table"
trap stop_drill INT TERM

# A time that a drill measured more than once shows its lowest, its median,
# and its highest value.
measured() {
    [[ -s $1 ]] || { echo none; return; }
    sort -t$'\t' -k1,1 -k2,2n "$1" | awk -F'\t' '
        function show() {
            if (n==1) printf "%s%s=%ss", comma, name, v[1]
            else if (n) printf "%s%s=%s/%s/%ss of %d", comma, name, v[1], v[int((n+1)/2)], v[n], n
            if (n) comma=", "
        }
        $1!=name {show(); name=$1; n=0}
        {v[++n]=$2}
        END {show(); print ""}'
}

for name; do
    if [[ -e state/dirty ]]; then
        echo 'Removing what the previous drill left'
        repair
    fi
    out=state/results/run-$(date +%s%N)
    mkdir "$out"
    rm -f state/stopped
    limit=1800
    case $name in
        api) limit=2400 ;;
        cuts) limit=$((CUTS*660+1200)) ;;
        renewal) limit=5400 ;;
        rotate-ca|overlap-ca) limit=3600 ;;
        retire-ca) limit=9000 ;;
        import) limit=7200 ;;
        mix) limit=$((MIX_SECONDS+1800)) ;;
    esac
    echo "Running $name in $out"
    start=$SECONDS
    result=PASS
    # timeout gives the drill its own process group, and stop_drill ends that
    # group. The guests that a drill starts must not hold the lock.
    timeout -k 1500 "$limit" bash run.sh "$name" "$out" "$PWD/state/drill.pid" \
        > >(tee -i "$out/run.log" 6>&-) 2>&1 6>&- &
    echo "$!" > state/drill.pid
    # Status 75 is a drill whose fault did not come at the right moment.
    wait "$!" || { (($?==75)) && result=NOT-HIT || result=FAIL; }
    rm -f state/drill.pid
    if [[ -e state/stopped ]]; then result=STOPPED; fi
    kubelet=$(awk 'NR==1 {print $2}' "$out/versions.tsv" 2>/dev/null || echo unavailable)
    operator=$(awk '/19550\/sqlite-operator[:@]/ {print $2;exit}' "$out/images.tsv" 2>/dev/null || echo unavailable)
    workload=$(sha256sum state/workload | cut -d' ' -f1)
    printf '%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$name" "$result" "$((SECONDS-start))" "$(measured "$out/times.tsv")" "$(cat state/version)" \
        "$(qemu-img --version | head -1)" "$kubelet" "$operator" "$workload" "$SEED" "$out" | tee -a "$table"
    [[ $result == PASS ]] || exit 1
done
