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
// BusyBox inotifyd watches each directory for a rename into it (y), a
// new file (n), and a deleted file (d). It writes one line for each
// event: the letters of the event, the directory, and the name of the
// file. The script sends SIGHUP when the kubelet renames ..data, and
// when it creates or deletes the link of a file, such as house.conf ->
// ..data/house.conf. The kubelet changes those links after it renames
// ..data, so a SIGHUP for the rename alone can reach Mosquitto before
// the link of a new bridge's file exists. The script ignores the other
// names that start with "..", which are the kubelet's own directories
// and links. When the kernel's queue of events overflows, inotifyd
// writes a line with the letter o, because events were lost, and the
// script sends SIGHUP then too. A SIGHUP that changes nothing costs
// Mosquitto one read of its files, and Mosquitto keeps each bridge
// whose settings did not change.
//
// The script opens the watches first, and then sends one SIGHUP, so a
// change that the kubelet made while no reloader watched reaches
// Mosquitto. That happens when the pod starts and when the kubelet
// starts the reloader's container again. The script cannot tell
// whether a change happened: the time of Mosquitto's directory in /proc
// is the time of the directory's first read in the reloader's own
// /proc, and not the time that Mosquitto started. The script waits
// before that SIGHUP until inotifyd has a watch on each directory, and
// until each mosquitto process catches SIGHUP, because a SIGHUP before
// Mosquitto sets its handler stops the process. Neither one has an
// event to wait on, so the script reads inotifyd's file descriptors
// and Mosquitto's SigCgt mask in /proc every 10 ms. Both are ready in
// a few milliseconds, and the script stops with an error after 5
// seconds.
//
// When inotifyd stops, the script stops with an error, and the kubelet
// starts the container again. The pod shares one process namespace, so
// pidof finds Mosquitto's process in the other container.

import "strings"

// reloaderScript is the command of the reloader container. Its
// arguments are the directories to watch. SIGHUP is signal 1, so its
// bit in the SigCgt mask is the lowest one.
const reloaderScript = `hangup() {
	pids=$(pidof mosquitto)
	if [ -z "$pids" ]; then
		echo "reloader: found no mosquitto process to signal after $1"
		return
	fi
	kill -HUP $pids && echo "reloader: sent SIGHUP to mosquitto (pid $pids) because $1"
}

ready() {
	[ "$(cat "/proc/$1"/fdinfo/* 2>/dev/null | grep -c '^inotify wd:')" -ge $watches ] || return 1
	for pid in $(pidof mosquitto); do
		caught=$(sed -n 's/^SigCgt:\t//p' "/proc/$pid/status")
		[ $((0x$caught & 1)) -ne 0 ] || return 1
	done
}

dirs=$*
watches=$#
for dir; do
	set -- "$@" "$dir:ynd"
	shift
done

sh -c 'echo $$; exec inotifyd - "$@"' inotifyd "$@" | {
	read -r inotifyd
	tries=0
	until ready "$inotifyd"; do
		tries=$((tries + 1))
		if [ $tries -ge 500 ]; then
			echo "reloader: inotifyd did not watch $dirs, or Mosquitto did not handle SIGHUP, within 5 seconds"
			kill "$inotifyd" 2>/dev/null
			exit 1
		fi
		sleep 0.01
	done
	hangup "the reloader started, and the kubelet may have written $dirs since Mosquitto read them"
	while IFS='	' read -r events dir name; do
		case $events:$name in
		*o*:*) hangup "the inotify queue overflowed, so a change may have been lost" ;;
		*:..data) hangup "the kubelet wrote a new version of $dir" ;;
		*:..*) ;;
		*) hangup "the kubelet linked or removed $dir/$name" ;;
		esac
	done
	echo "reloader: inotifyd stopped watching $dirs"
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
