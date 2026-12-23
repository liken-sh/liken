A `MetadataProvider` is one account with one metadata provider: the
`Secret` that holds its key, and the facts it may serve. It lives
in the namespace of the libraries that name it, because a pod mounts
a `Secret` only from its own namespace. A `Library` names providers by
name in `spec.sources`, in the order they are asked, and for each
fact the first provider in that list that serves it is the one
asked. The `trailer`, `marks`, and `keywords` facts take the union of their
providers, so they ask every provider in the list that serves them.

A `MetadataProvider` name is at most 32 characters, because `library-operator` builds the names
of the objects it creates from it, and Kubernetes limits some of those
names to 63 characters.

A `MetadataProvider` names exactly one provider block: `tmdb`,
`omdb`, `fanart`, `tvmaze`, `peertube`, `archive`, `theintrodb`,
`introdb`, `imdb`, or `wikidata`. TMDb, OMDb, and Fanart.tv take a key from a
`Secret`; TVmaze, the Internet Archive, IntroDB, IMDb, and Wikidata take none,
so their blocks are empty. TheIntroDB takes a key where its block names a `Secret`
and asks with none where it names none. PeerTube takes no key either,
but it is software that many people run, so its block names the
address of one instance. The `PROVIDER` column shows the block.

The operator paces every provider: one request at a time per block,
with a fixed gap between requests that fits each provider's stated
limits, a quarter second for the Internet Archive and IntroDB, and five
seconds for Wikidata.

`spec.facts` is optional. A provider that names none serves every
fact the operator can request, and `status.facts`, shown
in the `FACTS` column, lists what it serves right now. That list is
empty while the provider is not `Ready`.

    apiVersion: library.liken.sh/v1alpha1
    kind: MetadataProvider
    metadata:
      name: tmdb
      namespace: media
    spec:
      tmdb:
        secretRef:
          name: tmdb-key
          key: token
      facts: [identity]   # optional; omit to serve the whole table
    ---
    apiVersion: library.liken.sh/v1alpha1
    kind: MetadataProvider
    metadata:
      name: omdb
      namespace: media
    spec:
      omdb:
        secretRef:
          name: omdb-key
    ---
    apiVersion: library.liken.sh/v1alpha1
    kind: MetadataProvider
    metadata:
      name: tvmaze
      namespace: media
    spec:
      tvmaze: {}
    ---
    apiVersion: library.liken.sh/v1alpha1
    kind: MetadataProvider
    metadata:
      name: imdb
      namespace: media
    spec:
      imdb: {}
    ---
    apiVersion: library.liken.sh/v1alpha1
    kind: Library
    metadata:
      name: movies
      namespace: media
    spec:
      sources: [tmdb, imdb, omdb, tvmaze]
      # the rest as before

The operator checks each provider with one call to the provider, and
reports the answer in the
`Ready` condition: `Reachable`, `NoSecret`, `Refused`, `LimitReached`,
`Unreachable`, or `Unavailable`. `LimitReached` is a key the provider
answered with its request limit. OMDb answers a key it does not accept
and a key that has spent its calls for the day with the same
`401`, and names which one in its answer, so the check reads the answer.
A `Refused` or `LimitReached` message carries the provider's own words.
`Unreachable` is a check that got no answer at all and
carries the error as its message. `Unavailable` is a check the provider
answered with a status that says nothing about the account, and its
message names that status code. The key reaches each phase container
of a `Library`'s `Job` through a `secretKeyRef` that the kubelet
resolves. It never passes through a status, a log, or the
catalog.

The check calls a provider when the operator starts and when the
provider's `metadata.generation` changes. Otherwise it calls a provider
whose last answer was `Reachable` or `LimitReached` once an hour, and
every other provider every five minutes. Every call before the limit
resets counts against it, and OMDb does not publish when it resets, so
a key past its limit is asked once an hour. The operator reads the `Secret` only for
a check call, because the `Job` takes the key through its
`secretKeyRef`. An edit of the `Secret` alone therefore shows at the
next call: within five minutes for a `Refused` or `NoSecret` provider,
and within the hour for a `Reachable` one. An account with a daily
allowance, such as OMDb's thousand calls, spends at most twenty-four of
them a day on the check while its key works.

The `imdb` block has no API to call. IMDb publishes its datasets as
files, so the check sends one `HEAD` request for each file that the
provider's served facts read: `title.ratings` and `title.episode` for
`rating.imdb`, `title.principals` and `name.basics` for `credits`, and
`title.akas` for `alternate-titles`. Every file must answer `200` for `Reachable`. Any other
status is `Unavailable`, and the message names the file. The check
keeps the same schedule as every other provider, so while IMDb
answers it sends one `HEAD` request for each file an hour. A `HEAD`
request transfers no file.

`status.imdb.datasets` lists what IMDb returned for each file: its
`lastModified`, `etag`, and `size`. A failed check leaves the entries
of the last check that read the files. The `UPDATED` column shows the
oldest `lastModified`. IMDb replaces each file every day, so a file
older than three days writes the `Stale` condition with status `True`,
and its message names the file and its date. `Stale` does not change
`Ready`, because a file from last week still gives correct ratings,
credits, and titles.

    $ kubectl -n media get metadataprovider imdb
    NAME   PROVIDER   READY   REASON      UPDATED   AGE
    imdb   imdb       True    Reachable   9h        3d

The operator caches the files on the claim `<provider>-datasets`, 3Gi,
in the provider's namespace. The provider owns the claim, so deleting
the provider deletes the cache. The claim is on the cluster's
`StorageClass` whose provisioner is `per-node.liken.sh`, whatever class
the libraries use, and each node keeps its own copy of each file. The
`Cached` condition is `True` with the reason `PerNodeClass` when the
claim exists. A cluster with no per-node class gets no claim, and
`Cached` is `False` with the reason `NoPerNodeClass`. Each enricher
run then reads the files from IMDb directly. `Cached` does not change
`Ready` either.

The `wikidata` block asks the Wikidata Query Service, which serves the
`keywords` and `contributor.deaths` facts. The check sends it the
smallest query it answers. The operator keeps the service's answer about
`keywords` on a claim as it keeps IMDb's
files, 16Mi, and writes the same `Cached` condition. A copy serves for
seven days. The block has no `status.imdb` and no `Stale` condition,
because the service gives no date for its data.
