package main

// fault makes a release fail on purpose, so a drill can check that the
// machine falls back to the proven slot, or that the cluster stops a
// rollout that does not finish. The release build sets it at
// link time with -X, from `make release VERSION=x FAULT=...`. Every
// real release leaves it empty. The values are:
//
//	panic      init panics at startup. When PID 1 exits the kernel
//	           panics, and the panic=10 kernel argument reboots the
//	           machine ten seconds later. The firmware already used
//	           its one-shot BootNext, so it boots the proven slot from
//	           BootOrder. No liken code takes part in this recovery.
//
//	switch-root  init stops the root switch after deleting the
//	             deployment files from the initramfs.
//
//	wedge-k3s  init starts everything except k3s, so the node never
//	           joins and the release is never promoted. Nothing panics
//	           and nothing reboots until the proving watchdog reboots
//	           onto the proven slot after provingTimeout.
//
//	restart-never-ready
//	           init ignores READY=1 from a k3s that it restarted to
//	           apply a staged change, so the restart never finishes.
//	           The machine reports K3sRestartSettled False with
//	           WaitingForK3s, and the Cluster's rollout stalls after
//	           rolloutStallAfter. A reset of the machine boots the
//	           proven cluster document and rejects the staged one.
var fault = ""
