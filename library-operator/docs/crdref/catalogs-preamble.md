A `Catalog` is a namespace's shared catalog, which every `Library` in the
namespace writes into. Declare one `Catalog` in a namespace.
`library-operator` makes two `Database`s of
[sqlite-operator](https://liken.sh/sqlite/) for it, in the same namespace:

| `Database` | Holds | When the `Catalog` is deleted |
|---|---|---|
| `<catalog>-catalog` | The titles, the files, and their details. A walk of each `Library` makes them again. | Kubernetes deletes it. |
| `<catalog>-progress` | The watch history, which nothing can make again. | It stays. Delete it yourself if you want the history gone. |

When a `Database` of that name exists, `library-operator` takes it over
with its rows. It never deletes a `Database`. It also runs two pods for
the `Catalog`: the reporter, which publishes what the catalog holds, and
the recorder, which writes the watch history.

A `Catalog` name is at most 32 characters, because `library-operator` builds the names
of the objects it creates from it, and Kubernetes limits some of those
names to 63 characters.

This `Catalog` keeps both `Database`s on two nodes:

    apiVersion: library.liken.sh/v1alpha1
    kind: Catalog
    metadata:
      name: media
      namespace: media
    spec:
      storage:
        copies: 2
      progress:
        copies: 2

A namespace has exactly one `Catalog`. A `Library` in a namespace with no
`Catalog` waits until one exists, and more than one `Catalog` marks every
`Catalog` in the namespace `Blocked` and creates nothing.

| Annotation | Value | Effect |
|---|---|---|
| `library.liken.sh/media-read-only` | any but `false` | No `Job` of the namespace writes to a media volume. A walk still reads the media and writes the catalog. |
