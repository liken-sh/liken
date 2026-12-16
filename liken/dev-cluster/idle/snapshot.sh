#!/bin/sh
# One awk process reads the guest. Forking a reader per thread would
# charge hundreds of short-lived processes to the guest at each boundary.
set -eu
cd /proc
busybox awk '
function line(path,    value) {
    if ((getline value < path) <= 0) value = ""
    close(path)
    return value
}
BEGIN {
    print "boot", line("sys/kernel/random/boot_id")
    split(line("uptime"), up)
    print "uptime", up[1]
    while ((getline < "stat") > 0)
        if ($1 == "cpu" || $1 == "ctxt") print
    while ((getline < "diskstats") > 0)
        if ($3 ~ /^vd[a-z]+$/) print "disk", $3, $6, $10
    for (i = 1; i < ARGC; i++) {
        dir = ARGV[i]
        stat = line(dir "/stat")
        if (stat == "") continue
        a = b = rchar = wchar = syscr = syscw = "-"
        split(dir, parts, "/")
        thread = (parts[2] == "task")
        path = dir (thread ? "/status" : "/io")
        while ((getline < path) > 0) {
            if ($1 == "rchar:") rchar = $2
            if ($1 == "wchar:") wchar = $2
            if ($1 == "syscr:") syscr = $2
            if ($1 == "syscw:") syscw = $2
            if ($1 == (thread ? "voluntary_ctxt_switches:" : "read_bytes:")) a = $2
            if ($1 == (thread ? "nonvoluntary_ctxt_switches:" : "write_bytes:")) b = $2
        }
        close(path)
        if (thread) print "t", parts[1], a, b, stat
        else print "p", a, b, rchar, wchar, syscr, syscw, stat
    }
    print "end"
    exit
}' [0-9]* [0-9]*/task/[0-9]*
