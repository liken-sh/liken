# Working on per-node-csi-driver

`per-node-csi-driver` is a Go CSI driver. `README.md` says what it is
for and describes the objects that declare a volume.

## How it runs

The driver name is `per-node.liken.sh`, and the node plugin is its
only workload. The plugin makes each pod's copy, so it must run on
every node where a pod can run. A `liken` node registers with taints,
so the plugin tolerates every taint.

The kubelet asks the plugin to publish a volume, which in CSI means
to mount it into one pod. To publish, the plugin runs `mkdir` for the
copy and bind-mounts the copy onto the pod's target path. The node's
store, the plugin's directory on the node, contains each copy and a
record of each target path where a copy is published. The plugin
watches the `PersistentVolume`s of this driver. It removes a copy
when no `PersistentVolume` has its handle, the `volumeHandle` that
names the copy's directory. It
posts a `Warning` `Event` on the pod for each handle that it rejects
and each mount that fails.

## Design

A volume has one directory per node. When the kubelet asks the
plugin to unpublish it, the plugin unmounts the directory and leaves
its contents in place. The plugin removes a copy only after the watch
has synced, the volume has been deleted, and no pod is using it. The
watch can miss a new volume after a dropped connection, so the plugin
asks the API server for a new list before it removes a copy. The
plugin records which pods have mounted the copy on disk, so it can
protect mounted copies from cleanup even after a restart.

The access mode decides which pods mount a copy. Every pod on a node
that publishes a handle gets that node's copy. Kubernetes, not the
driver, enforces `ReadWriteOncePod` and `ReadWriteMany`. Every user
can write a copy, and the kubelet changes no owners in it. So a pod
that runs as any user can write the copy, and the kubelet does not
change the owner of every file in a large database at each start.

Nothing in this directory is installed on a real cluster until a
person has seen it work, so every drill runs in `lab/`. `lab/` boots
one `liken` machine in QEMU from the public release channel.
