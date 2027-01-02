---
name: jellyfin
description: "Keep playback progress the same in both directions between the progress store and a Jellyfin server through spec.jellyfin on the Catalog. Use when a cluster runs Jellyfin beside the operator, or when a backfill of progress is needed."
---

This skill is the guide at https://liken.sh/library/docs/guides/jellyfin/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Keep progress with Jellyfin

A cluster that runs Jellyfin beside this operator holds two copies of
one fact: where each person is in each title. The progress store holds
one and Jellyfin holds the other. `spec.jellyfin` on the `Catalog`
keeps the two the same, in both directions. A film started on a phone
resumes on the television, and a film started on the television
resumes on the phone.

## 1. Name the server on the Catalog

Make an API key on the Jellyfin server, under Dashboard and API Keys,
and put it in a `Secret` in the `Catalog`'s namespace. One key covers
every user, because an API key has administrator rights.

    apiVersion: v1
    kind: Secret
    metadata:
      name: jellyfin-api-key
      namespace: media
    type: Opaque
    stringData:
      token: <your key>

Then name the server's address and that `Secret` on the `Catalog`.

    apiVersion: library.liken.sh/v1alpha1
    kind: Catalog
    spec:
      jellyfin:
        url: http://jellyfin.jellyfin.svc:8096
        secretRef:
          name: jellyfin-api-key
          key: token

The operator creates one pod and one `Service`, both named after the
`Catalog` with the suffix `-jellyfin`, beside the progress store. The
key reaches the pod through a `secretKeyRef`, so the operator never
reads it. The [Catalog](https://liken.sh/library/docs/reference/catalogs/) reference describes
every field.

When the server redirects a request to another address of the same host,
the role follows it with the key. It never sends the key to another
host, and Jellyfin then refuses the request. So give the address that
the redirect leads to.

## 2. Set up the Webhook plugin

Jellyfin tells the role what a person plays through its Webhook
plugin. Install the plugin from Jellyfin's catalog and add a Generic
destination. Its URL is the `Service` the operator created, in the
`Catalog`'s namespace:

    http://<catalog>-jellyfin.<namespace>.svc:8080/webhook

Set the rest of the destination like this.

* Notification types: `PlaybackStart`, `PlaybackProgress`,
  `PlaybackStop`, and `UserDataSaved`.
* Item types: enable Movies and Episodes.
* Request header: `Content-Type` with the value `application/json`.

The template renders the body the role reads. Paste it as one line,
exactly as it is here. The plugin's page stores it base64-encoded, so
anything that writes the plugin's configuration through Jellyfin's API
must encode the template field the same way.

```
{"event":"{{NotificationType}}","utcTimestamp":"{{UtcTimestamp}}","user":"{{{NotificationUsername}}}","userId":"{{UserId}}","itemId":"{{ItemId}}","itemType":"{{ItemType}}","seriesId":"{{SeriesId}}","season":"{{SeasonNumber}}","episode":"{{EpisodeNumber}}","positionTicks":"{{PlaybackPositionTicks}}","runTimeTicks":"{{RunTimeTicks}}","paused":"{{IsPaused}}","playedToCompletion":"{{PlayedToCompletion}}","saveReason":"{{SaveReason}}","played":"{{Played}}","tmdb":"{{Provider_tmdb}}","imdb":"{{Provider_imdb}}","tvdb":"{{Provider_tvdb}}"}
```

If you already use the plugin, add `"utcTimestamp":"{{UtcTimestamp}}"`
to your template. Check a rendered post for an RFC 3339 timestamp with a
time zone, such as `2026-09-08T20:03:05.1234567Z`. That lets the role
recognize the same observation on a retry. If the field is absent,
empty or in another format, the role uses the time it received the
post. In that case a delayed retry can look like a new seek. A date
more than five minutes ahead of the role's clock is ignored.

## 3. What crosses

A post from Jellyfin becomes one message on the media bus. The progress
store records the position and the person against the title. Each
observation carries a version so a rewind or a clear can replace an
earlier position even within the same second. Sending the same version
again leaves the position alone.

A `Play` on a screen goes the other way. The role reads the position
the progress store accepted and writes it to each person's Jellyfin
account every ten seconds while the position moves. It sends any
remaining position as soon as the `Play` ends. During an upgrade, the
role still reads a player's reports directly for a `Play` with no
versions.

The role sends one update at a time for each user and item. It checks
Jellyfin's last played date before the first versioned write and uses
the time of the observation for the date it writes. A failed request
gets another try on the next pass unless a newer observation has
replaced it. The role keeps pending writes in memory. If it restarts
after the operator has released the `Play` and cleared its messages,
an unsent position can be lost. A change made directly in Jellyfin
while a request is in flight can also be overwritten.

A work counts as watched when the time left is at or under a twentieth
of the work, and at or under five minutes. The rule takes whichever of
the two leaves less time. So a short episode is watched near its end,
and a long film is watched with up to five minutes left.

Where the catalog holds the operator's
[answer](https://liken.sh/library/docs/guides/enrichment/#estimated-marks) for the credits of
the file, the work counts as watched from the start of those credits
instead, whatever time is left. The operator computes that answer from
the providers' [marks](https://liken.sh/library/docs/guides/enrichment/#intro-and-credits-marks)
and every other clue it holds, and the player's up-next card rises at
the same second. The [media browser](https://liken.sh/library/docs/guides/browser/) reads the
same answer from its catalog, so a title the role writes as played is a
title the browser shows as finished. A `Play` that another client
writes can carry several credits spans, and the role then takes the
earliest one that starts in the second half of the work. A credits span
in the first half is an opening title sequence and moves nothing. Where
no span starts in the second half, the rule above applies.

A write of a `Play` sets Jellyfin's played state only when the position
passes that rule, and never clears it. A write below the line moves the
position and leaves the played state as Jellyfin holds it. So a person
who rewatches ten minutes of a finished film keeps it played in
Jellyfin, and the resume point moves to where they stopped.

A person at the [media browser](https://liken.sh/library/docs/guides/browser/#6-marking-a-title-watched-or-clearing-it)
can mark a title watched or clear its progress. The role sends each
mark to Jellyfin once for each person at the screen. Mark watched sets
the item played, with the position at the end of the work. Clear sets
it unplayed, at position 0. Both write the time of the press as the
item's last played date. The role sends a mark on its ten-second pass,
not at the moment it arrives, and a write that fails is sent again on
the next pass.

Mark watched writes nothing to an item Jellyfin already holds as played
with no resume position, because only the date would change. Pick up
here marks every earlier episode of a series watched and clears every
later episode the people at the screen started, in one press. The role
writes each earlier episode that Jellyfin holds and has not played, and
sets each later episode unplayed at position 0.
Jellyfin has no call that writes several items at once, so a long
series takes one read and at most one write for each episode and each
person. The role logs one line for each person with the counts, and
not a line for each episode.

The bus delivers a mark again each time the role subscribes, for 24
hours after the press. Two checks keep an old mark from undoing a newer
change in Jellyfin:

* Before it writes, the role reads the person's last played date for
  the item. If it recognizes its own write, it compares the versions.
  Otherwise it leaves a date at or after the press alone. After a
  restart, Jellyfin's date alone cannot tell two actions in the same
  millisecond apart.
* After it sends a mark, the role publishes a retained record of it on
  the bus, and it sends no mark it holds a record for. A restarted
  role reads the record back. Jellyfin clears the last played date on
  an unplayed toggle, so the date alone does not stop a second send.

One case stays open. A person who marks a title on the screen while the
role is down, and then toggles the same title in Jellyfin before the
role starts, gets the screen's mark in Jellyfin. The role cannot tell
the order of the two, because Jellyfin records no date for an unplayed
toggle.

A `UserDataSaved` post with the save reason `TogglePlayed` is a mark a
person set by hand in Jellyfin. The role records it as a position at
the end of the work, because Jellyfin stores a mark set by hand as a
state with no position. An unmark records a position at the start.

The role drops every other save reason, including `UpdateUserData`.
Otherwise a write to Jellyfin could come back as a new play.

A person's Jellyfin user name must be their `Person` name. A Jellyfin
user with no `Person` of that name still records a row, and no screen
shows it, because no `Person` claims it.

What people recommend to each other at the media browser stays in the
progress store. Jellyfin has no such record, so the role sends it nothing.

### A file of several episodes

Jellyfin holds a file such as `Show - S01E01-E02.mkv` as one item, with
its first episode in `IndexNumber` and its last in `IndexNumberEnd`,
one position over the whole file, and one played flag. The catalog
holds one episode for each number, and the
[scan](https://liken.sh/library/docs/guides/scanning/#series) splits the file evenly between
them. So in a file of 2,640 seconds, the second episode starts at
1,320 seconds.

The role finds the item for each episode the file holds. A play in
Jellyfin, and a `Play` on a screen of either episode, crosses as the
position in the file, and the media browser shows each episode's
progress from that position. A play in Jellyfin to 1,800 seconds shows
the first episode watched and the second at 480 of 1,320 seconds. The
role sets the item played only when the whole file passes the watched
rule, because the flag covers the whole item. A person who stops at the
end of the first episode leaves the item resumable at 1,320 seconds in
Jellyfin.

A mark from the media browser names one episode, so the role writes it
at that episode's seconds in the file:

* Watched on an episode before the last moves the item's position to
  the start of the next episode, and leaves the played flag as
  Jellyfin holds it.
* Watched on the last episode sets the item played at the end of the
  file.
* Cleared on the first episode sets the item unplayed at position 0.
* Cleared on a later episode sets the item unplayed at that episode's
  start.

The file's length is the item's run time in Jellyfin, or the mark's
length of one episode times the episodes where Jellyfin holds no run
time. A Pick up here press that names several episodes of one item
makes one write for that item: the furthest watched episode sets the
position, and with no watched episode, the first cleared one does.

An item that Jellyfin holds with no `IndexNumberEnd`, or with a range
of more than four episodes, which the scan reads as one episode, is
found only for its first episode. A play or a mark of a later episode
then finds no item, and the role logs that Jellyfin holds no item for
it.

### The reconcile at start

The webhook's posts are not retained. A toggle or a play in Jellyfin
while the jellyfin role or the progress role is down never arrives as a
post. So each time the progress role reports online on the bus, and the
role's webhook listener is up, the role reads every user's played and
resumable items once. It publishes each item as a play dated at
Jellyfin's last played date for it. Repeated reads preserve the
version, including the fractional seconds in that date. A missing
date can fill a gap in the history but cannot establish a newer play.
A start of either role runs one reconcile. The pod log has one line for
each, with the users read and the items published and skipped.

When Jellyfin does not answer a read, or refuses it, the role reads the
rest again after 5 seconds, and then after longer waits of up to a
minute, until it has everything. It does not read a user that it has
read already. The pod log says how long each wait is.

The listener comes up before the read, so a toggle made during the read
can arrive as a post. The reconcile writes nothing to Jellyfin. It skips
a position the role itself wrote in the last five minutes. The webhook
also skips an undated `PlaybackProgress` within one second of such a
position. A stop or a manual toggle still reaches the progress store.

Jellyfin keeps no date for an item a person marked unplayed, and lists
such an item in neither of the two reads. So an unplayed toggle made
while a role was down does not arrive, and the title keeps the state the
store held.

## 4. The backfill

The operator runs one backfill on its own, with no step for you to
take. It waits until the recorder is ready, then runs one `Job` named
after the `Catalog` with the suffix `-jellyfin-backfill`.

For every Jellyfin user the `Job` reads two lists. It records an item
with a resume point at the position Jellyfin holds, even when a person
has watched the item before. It records a played item with no resume
point at the end of the work. Each row has the date Jellyfin
last recorded a play of that item.

Jellyfin holds one state per item and no list of viewings, so the
backfill records no history. An item with no provider ids is counted
and skipped. The backfill makes no `Person`: a Jellyfin user with no
`Person` of that name records rows that no screen shows.

A rerun is safe. The store keeps the newer timestamp, so a backfilled
row never overwrites a newer play, and a row the backfill writes twice
is the same row. At the same timestamp the store keeps the message that
says more, by the rule in [what crosses](#3-what-crosses).

The `Job` counts a play only when the bus took it. While the broker
reads slower than the `Job` publishes, each publish waits for room, up
to 30 seconds. When the connection to the broker ends during the run,
the `Job` connects again and sends the plays that the broker had not
confirmed. The `Job` fails when a publish waits longer than 30 seconds,
or when the broker has not confirmed the last plays 30 seconds after the
end of the reading. The operator then runs the `Job` again.

The reconcile reads the same two lists at every start. The backfill
keeps one job of its own: it reports in `status.jellyfin` that the whole
history of a server reached the store once. The reconcile reports only in
the pod log.

`status.jellyfin` on the `Catalog` reports the state of the backfill:

```yaml
status:
  jellyfin:
    server: http://jellyfin.jellyfin.svc:8096
    backfill: Finished
    backfilled: "2026-09-08T14:02:11Z"
```

`backfill` is `Pending`, `Running`, `Failed`, or `Finished`. To run the
backfill again, clear `status.jellyfin` or change `spec.jellyfin.url`,
because the status names the server it ran against. The `Job`'s log
holds the counts of the run: users, items published, and items skipped.
The log stays for an hour after the `Job` ends.

## 5. Share the volume with Jellyfin

Jellyfin writes beside the media too, unless its library settings say
otherwise. For this operator to be the only writer of art and
`.nfo` files, turn these off on each Jellyfin library that reads a
`Library`'s volume:

* Saving artwork into media folders. The art fact writes the images.
* The NFO metadata saver. The nfo fact writes the `.nfo` file.

Use a Jellyfin plugin or another tool to download subtitles. To
convert image subtitles to text, use an optical character recognition
(OCR) tool. Save the text subtitle files beside the video.

For this operator to be the only writer of the trickplay sheets, set
these two options on each of those Jellyfin libraries:

* Turn trickplay image extraction off.
* Turn on saving trickplay images next to the media.

With both, Jellyfin makes no sheets of its own and deletes none that it
finds. Its scheduled task that generates trickplay images reads the
`.trickplay` directory beside each video and records each tile width it
finds there. Keep that task's trigger, because the task is what adds a
new title's sheets to Jellyfin. Jellyfin records the number of files in
the folder as the thumbnail count, where its own extraction records the
number of thumbnails. This operator writes nothing but the sheets into
the folder, so the count is the sheet count.

Jellyfin still deletes the `.trickplay` directory beside a video in two
cases: when it removes the video's item from its library, and when the
video file's modification time changes. A removal follows a rename, a
move, or a file Radarr or Sonarr replaced, and Jellyfin 12 can also
remove and add back the items of a folder when its library monitor sees
a change there. The trickplay worker runs as its image's root user, so
the directories it writes belong to root. A Jellyfin that runs as
another user cannot delete them, and its log names each directory it
failed to delete. A directory that Jellyfin made belongs to Jellyfin's
user, and Jellyfin can delete it.

This operator writes every file and every staging directory under a
temporary name that starts with a dot, and Jellyfin's library monitor
skips names that start with a dot. So a sheet, an `.nfo` file, or art
that this operator writes changes the library only when the finished
file takes its real name. Verified against Jellyfin 12.4.
