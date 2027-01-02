# progress-clock

Several programs write how far somebody got in a film: the sidecar of a
playback pod, the media browser, and the program that talks to Jellyfin.
Their messages can arrive late, twice, or in another order. The
`progress-clock` Rust crate gives each observation of a position a
version, and the observation with the greatest version wins.

A version is a time in milliseconds, a counter, and a random number for
the writer, as 56 hexadecimal digits. The texts sort like the versions,
so SQLite can compare them. Each writer has a `Clock`, which gives a
new observation a version after every one that the writer has seen, also
when the clock of its machine is behind. A retry and a final status keep
the version of their observation.

- `Version` reads and writes the text, and refuses one that is more than
  five minutes ahead of this machine. `Version::historical` makes the
  version of an observation from outside that has only a time.
- `Clock` gives the versions of new observations.

The Go operators have the same rules in `kubernetes/progressclock`.

MIT. See [LICENSE](LICENSE).
