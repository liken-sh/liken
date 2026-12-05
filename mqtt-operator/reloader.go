package main

// The reloader runs beside Mosquitto in each broker's pod. The kubelet
// renews the broker's certificate before it expires, and writes the new
// files into the projected volume by renaming the volume's ..data link.
// It writes a changed Secret of bridges into its volume the same way.
// Mosquitto reads its certificate, its key, and its bridges again on
// SIGHUP, and not on its own. So the reloader watches each volume's
// directory with inotify, and sends SIGHUP to the mosquitto process
// after each rename.
//
// The reloader is a script for the BusyBox shell of the Mosquitto image,
// and the script is in the pod template. So the pod template changes
// only when Mosquitto's image or the script changes, and a new release
// of the operator does not replace each broker's pod. The broker's
// StatefulSet has one replica, so each replacement stops the broker,
// and its clients lose every retained message that is not on the
// Broker's volume (plan 07). The explanation of the script is here and not in the script,
// because a comment in the script is part of the pod template too.
//
// Mosquitto does not read the Secret's volume. It reads a copy of
// bridges.conf in the pod's memory volume /mosquitto/loaded. Mosquitto's
// container makes the copy as it starts, and the reloader replaces the
// copy before each SIGHUP. Each copy is written under another name and
// renamed over the last one, and include_dir reads only the names that
// end in .conf, so Mosquitto never reads half a file. The copy is the
// file that Mosquitto read last, or reads at its next start or SIGHUP.
// So the reloader compares it with the Secret's bridges.conf to learn
// which bridges a SIGHUP would end. The reloader reads the Secret's
// file once, into the new copy, and compares that new copy. The kubelet
// can write another version between two reads, and a count from one
// read would then decide for the text of another.
//
// The copy and the restart below work around two faults of
// bridge__reload() in src/bridge.c of Mosquitto 2.1.4. When a Mosquitto
// release fixes them, the reloader can send SIGHUP for every change of
// the Secret again. Plan 04 records the faults and the runs that showed
// them.
//
//   - When one SIGHUP ends two or more bridges, Mosquitto skips one of
//     them. The skipped bridge keeps its connection and its old
//     settings, and its successor does not start. A later SIGHUP that
//     changes it stops Mosquitto with a segmentation fault. A bridge
//     ends when its connection name leaves the file, and the name
//     changes with each change of the Bridge (bridgeconfig.go). So when
//     the new copy lacks two or more connections of the current copy,
//     the reloader stops Mosquitto with SIGTERM in place of a SIGHUP.
//     The kubelet starts the container again, and Mosquitto reads the
//     new file as it starts. Clients lose their connections while
//     Mosquitto restarts. A broker with no volume also loses its
//     retained messages. Mosquitto saves them on SIGTERM when the
//     Broker has spec.storage, and reads them again as it starts. The
//     kubelet starts the container again at once after the first stop.
//     When Mosquitto stops again less than 10 minutes after the kubelet
//     started it, the kubelet waits before the next start: 10 seconds,
//     then twice as long after each later stop, up to 5 minutes. The
//     pod shows CrashLoopBackOff during that wait, and clients have no
//     broker. The operator cannot make this decision, because the
//     kubelet writes only the newest version of the Secret at each sync
//     of the pod. Two writes that each rename one bridge can reach
//     Mosquitto as one change.
//   - A SIGHUP whose read of the configuration fails still runs
//     bridge__reload(), which stops Mosquitto with a segmentation fault
//     when a bridge runs. When the kubelet removes a key of a Secret, it
//     renames ..data first and removes the key's link after, so a read
//     in that time finds a link to no file. Mosquitto reads only the
//     copy, which is a file and not a link, so the read does not fail
//     that way.
//
// TODO: Remove the copy and the restart when a Mosquitto release fixes
// bridge__reload(). They are a workaround for its faults (plan 04).
//
// BusyBox inotifyd watches each directory for a rename into it (y), and
// writes one line for each event: the letters of the event, the
// directory, and the name of the file. The script acts on the rename of
// ..data and ignores each other name. The link of each file that
// Mosquitto reads through these volumes, bridges.conf, tls.crt, and
// tls.key, exists from the pod's start, because the Secret always has
// bridges.conf, so no change of a link needs a SIGHUP. A Secret that an
// earlier release of the operator wrote has no bridges.conf. Mosquitto
// then starts with no bridge, and the kubelet adds the link when it
// writes the operator's new Secret, with a rename of ..data. The file
// of an external remote end's CA is a link that can change after the
// rename, but Mosquitto reads it only when the bridge connects, and it
// tries again after a failed connection. When the kernel's queue of
// events overflows, inotifyd writes a line with the letter o, because
// events were lost, and the script loads the bridges then too. A SIGHUP
// that changes nothing costs Mosquitto one read of its files, and
// Mosquitto keeps each bridge whose settings did not change.
//
// The script opens the watches first, and then loads the bridges once,
// so a change that the kubelet made while no reloader watched reaches
// Mosquitto. That happens when the pod starts and when the kubelet
// starts the reloader's container again. The script waits for that load
// until inotifyd has a watch on each directory. Before each SIGHUP, it
// waits until a mosquitto process runs and each one catches SIGHUP,
// because a SIGHUP before Mosquitto sets its handler stops the process,
// such as right after the kubelet starts Mosquitto again. It signals
// the processes that it checked. A second pidof could find a process
// that the kubelet started after the check. Neither wait has an event
// to wait on, so the script reads inotifyd's file descriptors and
// Mosquitto's SigCgt mask in /proc every 10 ms. Both are ready in a few
// milliseconds. After 5 seconds, the reloader stops with an error, or
// it stops Mosquitto, which then reads every file as it starts. When no
// mosquitto process runs after 5 seconds, such as while the kubelet
// waits before it starts Mosquitto again, the reloader sends nothing,
// because Mosquitto reads every file when it starts.
//
// When inotifyd stops, the script stops with an error, and the kubelet
// starts the container again. The pod shares one process namespace, so
// pidof finds Mosquitto's process in the other container.
//
// When the kubelet stops the container, such as when the pod is
// deleted, it sends SIGTERM to the container's first process, the
// script's shell, and to no other process. Without a trap, the shell
// ends on the signal, the container exits with 143, and the pod of a
// deleted broker ends in the phase Failed. So the shell traps SIGTERM,
// sends SIGTERM to the subshell that reads inotifyd's lines, waits for
// it, and exits 0. The subshell's own trap ends inotifyd and exits 0.
// The shell runs the pipeline in the background and waits for it with
// the wait builtin, because a shell runs a trap only after a foreground
// pipeline ends, and the signal interrupts wait at once. The wait in the
// trap writes nothing, because BusyBox ash reports "Terminated" there
// for inotifyd.

import "strings"

// loadedDir is the memory volume of the broker's pod with the copy of
// bridges.conf that Mosquitto reads.
const loadedDir = "/mosquitto/loaded"

// mosquittoScript is the command of Mosquitto's container. It copies
// bridges.conf, and then runs Mosquitto in the shell's process, so the
// kubelet's SIGTERM reaches Mosquitto. A Secret of bridges that an
// earlier release of the operator wrote has no bridges.conf, and the
// pod can start with it before the operator writes the Secret again.
// Mosquitto then starts with an empty copy and no bridge, and the
// reloader loads bridges.conf when the kubelet writes it.
const mosquittoScript = "if [ -e " + bridgesDir + "/" + bridgesFile + " ]" +
	"; then cp " + bridgesDir + "/" + bridgesFile + " " + loadedDir + "/.bridges.conf.mosquitto" +
	"; else echo \"mosquitto: found no " + bridgesDir + "/" + bridgesFile + ", so Mosquitto starts with no bridge\"" +
	" && : > " + loadedDir + "/.bridges.conf.mosquitto; fi" +
	" && mv -f " + loadedDir + "/.bridges.conf.mosquitto " + loadedDir + "/" + bridgesFile +
	" && exec /usr/sbin/mosquitto -c " + configDir + "/" + mosquittoConfigFile

// reloaderScript is the command of the reloader container. Its
// arguments are the certificate's directory, the directory of the
// Secret of bridges, and loadedDir. SIGHUP is signal 1, so its bit in
// the SigCgt mask is the lowest one.
const reloaderScript = `catches_hup() {
	pids=$(pidof mosquitto)
	[ -n "$pids" ] || return 1
	for pid in $pids; do
		caught=$(sed -n 's/^SigCgt:\t//p' "/proc/$pid/status" 2>/dev/null)
		[ -n "$caught" ] && [ $((0x$caught & 1)) -ne 0 ] || return 1
	done
}

stop() {
	pids=$(pidof mosquitto)
	if [ -z "$pids" ]; then
		echo "reloader: found no mosquitto process to stop after $1"
		return
	fi
	kill -TERM $pids && echo "reloader: stopped mosquitto (pid $pids), and the kubelet starts it again, because $1"
}

hangup() {
	tries=0
	until catches_hup; do
		tries=$((tries + 1))
		if [ $tries -ge 500 ]; then
			if [ -z "$pids" ]; then
				echo "reloader: found no mosquitto process within 5 seconds after $1, so Mosquitto reads every file when the kubelet starts it"
			else
				stop "Mosquitto did not handle SIGHUP within 5 seconds after $1"
			fi
			return
		fi
		sleep 0.01
	done
	kill -HUP $pids && echo "reloader: sent SIGHUP to mosquitto (pid $pids) because $1"
}

connections() {
	sed -n 's/^connection //p' "$1" 2>/dev/null
}

load() {
	if ! cp "$bridges/bridges.conf" "$loaded/.bridges.conf.reloader"; then
		echo "reloader: cannot copy $bridges/bridges.conf, so Mosquitto keeps the bridges of $loaded/bridges.conf"
		hangup "$1"
		return
	fi
	next=" $(connections "$loaded/.bridges.conf.reloader" | tr '\n' ' ') "
	gone=0
	for name in $(connections "$loaded/bridges.conf"); do
		case $next in
		*" $name "*) ;;
		*) gone=$((gone + 1)) ;;
		esac
	done
	if [ $gone -ge 2 ]; then
		rm -f "$loaded/.bridges.conf.reloader"
		stop "$1, and a SIGHUP would end $gone bridges"
		return
	fi
	mv -f "$loaded/.bridges.conf.reloader" "$loaded/bridges.conf"
	hangup "$1"
}

certificate=$1
bridges=$2
loaded=$3

sh -c 'echo $$; exec inotifyd - "$@"' inotifyd "$certificate:y" "$bridges:y" | {
	trap 'kill "$inotifyd" 2>/dev/null; exit 0' TERM
	read -r inotifyd
	tries=0
	until [ "$(cat "/proc/$inotifyd"/fdinfo/* 2>/dev/null | grep -c '^inotify wd:')" -ge 2 ]; do
		tries=$((tries + 1))
		if [ $tries -ge 500 ]; then
			echo "reloader: inotifyd did not watch $certificate and $bridges within 5 seconds"
			kill "$inotifyd" 2>/dev/null
			exit 1
		fi
		sleep 0.01
	done
	load "the reloader started, and the kubelet may have written $certificate or $bridges since Mosquitto read them"
	while IFS='	' read -r events dir name; do
		case $events/$name in
		*o*/*) load "the inotify queue overflowed, so a change may have been lost" ;;
		*/..data)
			if [ "$dir" = "$bridges" ]; then
				load "the kubelet wrote a new version of $bridges"
			else
				hangup "the kubelet wrote a new version of $dir"
			fi
			;;
		esac
	done
	echo "reloader: inotifyd stopped watching $certificate and $bridges"
	exit 1
} &
watcher=$!
trap 'kill "$watcher" 2>/dev/null; wait "$watcher" 2>/dev/null; echo "reloader: stopped watching $certificate and $bridges, because the container received SIGTERM"; exit 0' TERM
wait "$watcher"
`

// kubeletEscaped returns an argument of a container's command that the
// kubelet expands back to s. The kubelet turns "$$" into "$" and
// "$(NAME)" into a variable's value, so each "$" of s is doubled, or
// the script's "$$", which is the shell's own PID, would run as "$".
func kubeletEscaped(s string) string {
	return strings.ReplaceAll(s, "$", "$$")
}
