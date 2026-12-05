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
// Deployment has one replica and the Recreate strategy, so each
// replacement stops the broker, and its clients lose every retained
// message. The explanation of the script is here and not in the script,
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
// which bridges a SIGHUP would end.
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
//     the Secret's file lacks two or more connections of the copy, the
//     reloader stops Mosquitto with SIGTERM in place of a SIGHUP. The
//     kubelet starts the container again, and Mosquitto reads the new
//     file as it starts. Clients lose their connections and the
//     broker's retained messages while Mosquitto restarts. The operator
//     cannot make this decision, because the kubelet writes only the
//     newest version of the Secret at each sync of the pod. Two writes
//     that each rename one bridge can reach Mosquitto as one change.
//   - A SIGHUP whose read of the configuration fails still runs
//     bridge__reload(), which stops Mosquitto with a segmentation fault
//     when a bridge runs. When the kubelet removes a key of a Secret, it
//     renames ..data first and removes the key's link after, so a read
//     in that time finds a link to no file. Mosquitto reads only the
//     copy, which is a file and not a link, so the read does not fail
//     that way.
//
// BusyBox inotifyd watches each directory for a rename into it (y), and
// writes one line for each event: the letters of the event, the
// directory, and the name of the file. The script acts on the rename of
// ..data and ignores each other name. The link of each file that
// Mosquitto reads through these volumes, bridges.conf, tls.crt, and
// tls.key, exists from the pod's start, because the Secret always has
// bridges.conf, so no change of a link needs a SIGHUP. The file of an
// external remote end's CA is a link that can change after the rename,
// but Mosquitto reads it only when the bridge connects, and it tries
// again after a failed connection. When the kernel's queue of events
// overflows, inotifyd writes a line with the letter o, because events
// were lost, and the script loads the bridges then too. A SIGHUP that
// changes nothing costs Mosquitto one read of its files, and Mosquitto
// keeps each bridge whose settings did not change.
//
// The script opens the watches first, and then loads the bridges once,
// so a change that the kubelet made while no reloader watched reaches
// Mosquitto. That happens when the pod starts and when the kubelet
// starts the reloader's container again. The script waits for that
// load until inotifyd has a watch on each directory. Before each
// SIGHUP, it waits until each mosquitto process catches SIGHUP, because
// a SIGHUP before Mosquitto sets its handler stops the process, such as
// right after the kubelet starts Mosquitto again. Neither one has an
// event to wait on, so the script reads inotifyd's file descriptors and
// Mosquitto's SigCgt mask in /proc every 10 ms. Both are ready in a few
// milliseconds. After 5 seconds, the reloader stops with an error, or
// it stops Mosquitto, which then reads every file as it starts.
//
// When inotifyd stops, the script stops with an error, and the kubelet
// starts the container again. The pod shares one process namespace, so
// pidof finds Mosquitto's process in the other container.

import "strings"

// loadedDir is the memory volume of the broker's pod with the copy of
// bridges.conf that Mosquitto reads.
const loadedDir = "/mosquitto/loaded"

// mosquittoScript is the command of Mosquitto's container. It copies
// bridges.conf, and then runs Mosquitto in the shell's process, so the
// kubelet's SIGTERM reaches Mosquitto.
const mosquittoScript = "cp " + bridgesDir + "/" + bridgesFile + " " + loadedDir + "/.bridges.conf.mosquitto" +
	" && mv -f " + loadedDir + "/.bridges.conf.mosquitto " + loadedDir + "/" + bridgesFile +
	" && exec /usr/sbin/mosquitto -c " + configDir + "/" + mosquittoConfigFile

// reloaderScript is the command of the reloader container. Its
// arguments are the certificate's directory, the directory of the
// Secret of bridges, and loadedDir. SIGHUP is signal 1, so its bit in
// the SigCgt mask is the lowest one.
const reloaderScript = `catches_hup() {
	for pid in $(pidof mosquitto); do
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
			stop "Mosquitto did not handle SIGHUP within 5 seconds after $1"
			return
		fi
		sleep 0.01
	done
	pids=$(pidof mosquitto)
	if [ -z "$pids" ]; then
		echo "reloader: found no mosquitto process to signal after $1"
		return
	fi
	kill -HUP $pids && echo "reloader: sent SIGHUP to mosquitto (pid $pids) because $1"
}

connections() {
	sed -n 's/^connection //p' "$1" 2>/dev/null
}

load() {
	next=" $(connections "$bridges/bridges.conf" | tr '\n' ' ') "
	gone=0
	for name in $(connections "$loaded/bridges.conf"); do
		case $next in
		*" $name "*) ;;
		*) gone=$((gone + 1)) ;;
		esac
	done
	if [ $gone -ge 2 ]; then
		stop "$1, and a SIGHUP would end $gone bridges"
		return
	fi
	cp "$bridges/bridges.conf" "$loaded/.bridges.conf.reloader" &&
		mv -f "$loaded/.bridges.conf.reloader" "$loaded/bridges.conf"
	hangup "$1"
}

certificate=$1
bridges=$2
loaded=$3

sh -c 'echo $$; exec inotifyd - "$@"' inotifyd "$certificate:y" "$bridges:y" | {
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
}
`

// kubeletEscaped returns an argument of a container's command that the
// kubelet expands back to s. The kubelet turns "$$" into "$" and
// "$(NAME)" into a variable's value, so each "$" of s is doubled, or
// the script's "$$", which is the shell's own PID, would run as "$".
func kubeletEscaped(s string) string {
	return strings.ReplaceAll(s, "$", "$$")
}
