# 06, The cost of a write

Proposed and built on 2026-12-24. No hardware drill ran.

A program writes its own table, the counter and the shadow in one
transaction. The agent seals the version later. Both write the log.
The [design](../00-design.md) requires the version to be visible at
commit and the previous checksum to survive until sealing.

For 300,000 random text keys the median bulk insert went from 126.2
to 95.1 µs per row and wrote 42% fewer WAL bytes. A million first
seals went from 331 to 107 seconds and wrote 79% fewer bytes.
Single updates and deletes on the larger table got slower in this
sample. The timing ranges overlap. [A count of the work](#the-work-of-one-commit)
found less than 10% more page reads for a sealed row and fewer steps.
The main reason to take the change is how much less it writes.

## Decision

Keep both lookups in [the store](02-the-sqlite-store.md). Index a leaf
only once the row has one. Give new shadows a stable rowid so secondary
indexes carry that small integer and the first seal follows insertion
order. Keep a single INTEGER affinity key in a WITHOUT ROWID table.
A rowid alias would refuse non-integer values that the program can
store. A merge updates the version in place, so it keeps its rowid.

## How to read the measurements

Each cell gives the median of five fresh files and the minimum and
maximum in parentheses. Equal endpoints after rounding appear once.
The machine has 22 hardware threads on a Core Ultra 7 165H and ran
other work throughout. These are wall times on that shared machine.
Small differences with overlapping ranges are weak evidence. The
byte counts are much more repeatable.

Go 1.27.5 ran go-sqlite3 v0.39.0 on temporary files on tmpfs, with WAL,
synchronous NORMAL, 4,096-byte pages and `cache_size` of −2,000 (KiB).
A wrapper around the OS VFS counts the bytes actually written to the
WAL. That includes headers, cache spills, rewriting a page in place
and reusing the log after checkpoints. It excludes database writes
at checkpoint and says nothing about write amplification inside a
flash device. The length of the log at the end misses most of the
traffic.

Each file starts with a recursive SQL insert in one transaction into
the four-column table of [the benchmark](../../store/bench_test.go).
Text keys are hex(randomblob(16)). The integer variant uses consecutive
integers and WITHOUT ROWID for the program's table. Where shown, the
first seal runs next in batches of 5,000 with a checkpoint between
batches. The program then commits 400 new rows individually, updates
the first 400 original rows individually by key, deletes those same
400 individually, then increments position on all remaining rows in
one statement. Each single-row series keeps one prepared statement.
Each phase starts after a truncating checkpoint outside the timing.
Automatic checkpoints during program writes count in the timing.
No application read goes through a trigger or a view.

## Before and after

These runs used separate test binaries for the unmodified and changed
stores with the same measurement code. The cycles at 14,000 and
300,000 rows ran plain, before, then after.

### 14,000 rows including the first seal, running alone

The first series overlapped the large imports and model test. The
range of single insert times was so wide that I repeated all five
cycles with no other store tests or benchmarks running. Both series
are here. Other work continued on the machine in both cases.

The one-minute load ranged from 38.01 to 40.96.

#### Random text keys, microseconds per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Plain | 38.5 (24.1–67.9) | 26.6 (19.6–38.8) | 6.0 (3.6–8.6) | 1.0 (0.5–1.2) | 36.8 (26.6–52.3) | — |
| Before | 107.8 (86.7–152.1) | 88.2 (62.7–139.7) | 25.1 (22.9–55.1) | 19.8 (15.4–35.4) | 102.6 (68.3–139.9) | 44.7 (38.0–63.8) |
| After | 95.6 (61.8–128.5) | 85.2 (43.0–101.1) | 22.1 (15.5–28.1) | 24.1 (13.9–28.9) | 83.0 (45.0–104.6) | 19.8 (13.7–28.8) |

#### Random text keys, WAL bytes per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Plain | 9538 (9373–10073) | 4120 | 134 (134–135) | 89 | 8848 (8837–8848) | — |
| Before | 30674 (30190–30993) | 21836 (21836–21877) | 505 (493–528) | 239 (238–241) | 26482 (26451–26502) | 971 (946–975) |
| After | 27491 (27058–28140) | 20961 | 262 (260–263) | 197 | 21311 (21270–21332) | 121 (121–122) |

#### Integer keys, microseconds per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Plain | 21.3 (16.0–38.7) | 20.8 (16.1–36.8) | 2.7 (1.8–3.7) | 0.9 (0.5–1.2) | 23.5 (13.7–34.5) | — |
| Before | 65.0 (46.1–99.5) | 71.5 (45.3–110.2) | 14.0 (10.6–19.3) | 21.1 (15.9–24.5) | 69.0 (36.1–95.0) | 22.1 (20.4–34.5) |
| After | 65.4 (43.8–100.3) | 77.8 (52.6–96.3) | 15.5 (10.9–21.5) | 20.2 (13.2–26.5) | 55.2 (34.0–82.6) | 18.8 (15.2–20.3) |

#### Integer keys, WAL bytes per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Plain | 5274 | 4120 | 63 | 63 | 4481 | — |
| Before | 22846 | 20961 | 127 | 141 | 16975 | 97 |
| After | 18695 | 20961 | 118 | 141 | 16975 | 94 |

### 14,000 rows including the first seal, overlapping other runs

The one-minute load ranged from 34.97 to 44.81.

#### Random text keys, microseconds per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Plain | 69.3 (66.9–149.3) | 59.9 (35.1–101.7) | 13.9 (8.3–30.3) | 1.6 (1.4–3.8) | 63.7 (38.1–145.3) | — |
| Before | 402.7 (168.9–1184.2) | 283.3 (184.1–983.1) | 64.3 (48.3–122.7) | 63.5 (55.0–298.3) | 298.2 (273.3–1088.2) | 121.5 (89.6–459.8) |
| After | 369.8 (153.5–377.8) | 211.5 (113.4–274.5) | 66.8 (34.1–76.7) | 71.4 (51.6–130.6) | 214.8 (113.1–293.4) | 52.3 (36.6–63.3) |

#### Random text keys, WAL bytes per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Plain | 9940 (9703–10434) | 4120 | 134 | 89 | 8817 (8796–8827) | — |
| Before | 30169 (29695–30488) | 21877 (21836–21939) | 498 (496–521) | 239 (237–240) | 26492 (26471–26512) | 959 (944–971) |
| After | 28202 (27676–28789) | 20961 | 261 (260–263) | 197 | 21311 (21280–21352) | 121 (121–122) |

#### Integer keys, microseconds per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Plain | 45.5 (37.7–93.3) | 37.3 (24.8–106.0) | 6.1 (4.5–10.2) | 1.7 (1.1–4.7) | 53.2 (31.0–102.1) | — |
| Before | 282.8 (150.4–449.1) | 215.7 (159.8–376.0) | 44.3 (24.0–171.0) | 69.1 (42.8–120.6) | 256.8 (157.6–338.7) | 107.2 (68.0–220.3) |
| After | 312.4 (129.1–406.9) | 261.5 (151.2–360.4) | 38.5 (37.8–60.0) | 68.5 (33.1–128.0) | 212.1 (98.0–272.8) | 57.3 (39.4–99.8) |

#### Integer keys, WAL bytes per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Plain | 5274 | 4120 | 63 | 63 | 4481 | — |
| Before | 22846 | 20961 | 127 | 141 | 16975 | 97 |
| After | 18695 | 20961 | 118 | 141 | 16975 | 94 |

### 300,000 rows without sealing between writes

The one-minute load ranged from 34.79 to 71.16.

#### Random text keys, microseconds per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete |
| --- | ---: | ---: | ---: | ---: | ---: |
| Plain | 71.9 (61.5–449.9) | 48.1 (39.8–107.4) | 41.1 (17.3–63.8) | 3.1 (2.0–8.6) | 52.0 (50.3–140.9) |
| Before | 296.1 (182.7–902.2) | 153.6 (126.3–674.8) | 126.2 (101.0–314.4) | 115.9 (62.7–153.4) | 154.9 (126.8–863.5) |
| After | 216.3 (159.7–400.4) | 259.0 (133.0–446.6) | 95.1 (74.5–169.0) | 89.2 (63.8–115.3) | 200.7 (111.8–320.6) |

#### Random text keys, WAL bytes per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete |
| --- | ---: | ---: | ---: | ---: | ---: |
| Plain | 9919 (9631–10115) | 4120 | 3020 (3010–3021) | 91 | 8817 (8796–8837) |
| Before | 30231 (29386–30581) | 21908 (21877–21908) | 13434 (13413–13449) | 3955 (3955–3957) | 26615 (26605–26636) |
| After | 28542 (27872–28675) | 20981 | 7748 (7746–7755) | 181 | 25359 (25349–25379) |

The larger import exceeds the cache. Random inserts into the
program's own key index still spill pages. The shadow now appends
its rows and sequence entries together. A bulk update in table
order also has good locality here. Updating in another order, or
updating scattered rows after many merges, can lose that advantage.
The 300,000-row single-update and delete medians got worse, even
though their WAL traffic fell. The rowid layout adds a lookup from
key to rowid. The ranges and the smaller run do not establish a
consistent latency gain or loss for these commits.

### One million random text keys

The large seal runs alternated builds on each of three logical CPUs
within a four-CPU limit, starting with the old build on two and the
new one on one. Each run inserted a fresh million rows, then sealed
once. Some runs overlapped other benchmarks and the 300-seed model
test. This also affected the smaller before and after runs. No run
was selected for low load. At this scale a microsecond per row is
one second per pass and 1,000 bytes per row is one decimal GB.

The one-minute load ranged from 26 to 50.59.

#### Random text keys, microseconds per row

| Variant | Bulk insert | Seal |
| --- | ---: | ---: |
| Before | 167.2 (102.3–223.0) | 331.4 (178.4–552.4) |
| After | 108.7 (59.9–123.2) | 106.6 (77.4–226.1) |

#### Random text keys, WAL bytes per row

| Variant | Bulk insert | Seal |
| --- | ---: | ---: |
| Before | 15511 (15504–15518) | 13574 (13570–13584) |
| After | 9619 (9613–9636) | 2837 (2831–2841) |

Median seal traffic fell 79%, from 13.57 GB to 2.84 GB. There is
still a random write to the leaf index. These figures are for the
benchmark batch of 5,000. The replication code seals 512 rows per
transaction and also updates fingerprints. This is not a measurement
of that whole path.

### The work of one commit

The times above do not settle whether one update or delete by key got
slower at 300,000 rows. This counts the work instead, for 2,000
commits of each kind on random rows of a file that the agent had
sealed. The counts are the same in every run to within 1%. SQLite counts
the steps of its virtual machine, the pages that it asks its cache for,
and the pages that it then reads from the file or the log. The log
column is pages written.

| Layout | Commit | Steps | Pages asked for | Pages read | Log pages |
| --- | --- | ---: | ---: | ---: | ---: |
| Before | Update | 245 | 24.2 | 4.8 | 5.3 |
| Partial leaf index only | Update | 245 | 24.2 | 4.8 | 5.2 |
| After | Update | 230 | 25.1 | 5.2 | 5.1 |
| Before | Delete | 174 | 24.2 | 4.8 | 6.3 |
| Partial leaf index only | Delete | 174 | 24.2 | 4.8 | 6.3 |
| After | Delete | 159 | 25.1 | 5.2 | 6.1 |

The key now leads to a rowid and the rowid to the version, which is
one more tree. That is 7% more page reads. Before the first seal it is
11%, 5.2 against 4.7. The steps are 6% and 9% fewer.

User CPU time in µs for each commit, from 60 slices of 100 commits. The
three files took turns in one thread, so the load falls on all of them.
The load at the end was 22:

| Layout | Update, first quarter | Update, median | Delete, first quarter | Delete, median |
| --- | ---: | ---: | ---: | ---: |
| Before | 100 | 140 | 109 | 130 |
| Partial leaf index only | 90 | 120 | 86 | 110 |
| After | 110 | 136 | 100 | 120 |

So an update or a delete costs about what it did before. The rowid
takes back what the partial index alone would save there, 10 to 20 µs
for each commit.

The partial index alone does not give the smaller seal. The same three
files, in WAL bytes per row:

| Layout | Bulk insert | Seal | Merge of 512 random rows |
| --- | ---: | ---: | ---: |
| Before | 14,745 | 12,910 | 16,700 |
| Partial leaf index only | 9,820 | 8,505 | 16,700 |
| After, with `INSERT OR REPLACE` | 9,215 | 1,176 | 20,200 |
| After, with an upsert | 9,215 | 1,176 | 15,400 |

`INSERT OR REPLACE` gave each merged version a new rowid, so the
entries of its key and its leaf were written again.

The rowid has one more cost. When a file with one table loses its end,
fewer rows come back.
[Plan 02](02-the-sqlite-store.md#how-it-was-proved) has the numbers.

### Set aside: space for the checksum

A seal makes a version longer, and a quarter of the pages of the versions
split. As a variant, the trigger wrote a placeholder of 19 zeros, which
is as long as the checksum and the largest leaf together. On 300,000
rows, with a seal in batches of 5,000:

| | Text key, as built | Text key, variant | Integer key, as built | Integer key, variant |
| --- | ---: | ---: | ---: | ---: |
| Bulk insert, WAL bytes per row | 9,185 | 9,209 | 127 | 149 |
| Seal, WAL bytes per row | 1,104 | 1,087 | 1,025 | 1,019 |
| Pages that split in the seal | 1,782 | 0 | 1,476 | 0 |
| File after the seal, pages | 22,393 | 22,071 | 11,657 | 11,697 |

Single commits cost the same or a little less. The seal gets hardly
cheaper, and a bulk insert with an integer key writes 17% more. The
other hope was a file that loses its end. This is how many unsent edits
came back after the last tenth was cut off, as a mean of five sets of
rows:

| The unsent edits | One table, 300 edits, as built | Variant | Two tables, 600 edits, as built | Variant |
| --- | ---: | ---: | ---: | ---: |
| Updates | 232 | 269 | 466 | 335 |
| Deletes | 232 | 269 | 302 | 300 |
| Inserts | 5 | 4 | 40 | 245 |

The gain depends on which table has its pages at the end of the file, so
the store does not have the placeholder.

### Open: the batch of the seal

The index on the leaf writes about 91% of the log of a seal, because its
entries are on random pages. Without that index, a seal in batches of
5,000 wrote 102 bytes for each row and not 1,098. A larger batch writes
each page of the index less often: batches of 512 wrote 2,413 bytes for
each row. The replication code seals 512 rows in one transaction,
because the write of a program waits behind it. Whether a larger batch is
worth a longer wait is open until it is measured on the virtual machines.

## What each part costs

The first experiment used 6,000 initial rows and no seals. It reversed
the order of variants and key types on alternate passes. Compare each
row to Original. Differences include any change to page layout or
cache pressure and cannot be added together.

These are diagnostic changes to generated SQL. Removing the sequence
index breaks change reads. Freezing the counter by omitting its UPDATE
also gives the index duplicate values and stops runs advancing. The
existence probe became a constant, the clock a constant of the same
width and the history cases simple assignments. The narrow table
kept only key and position. The wide one added 12 nullable text
columns left null. Rowid removes WITHOUT ROWID literally. For the
integer case this aliases the key to the rowid, which only works for
the benchmark's all-integer input.

The one-minute load ranged from 32.21 to 39.

### Random text keys, microseconds per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete |
| --- | ---: | ---: | ---: | ---: | ---: |
| Plain | 53.9 (42.9–87.2) | 35.3 (27.0–58.3) | 7.8 (6.7–15.7) | 1.3 (1.1–2.4) | 52.4 (33.3–68.8) |
| Original | 113.5 (109.5–155.5) | 99.3 (75.4–132.1) | 31.5 (30.0–42.6) | 31.2 (20.3–37.1) | 104.2 (82.8–134.7) |
| No sequence index | 119.0 (76.9–133.6) | 79.4 (51.6–90.3) | 26.5 (18.1–38.8) | 19.9 (14.0–32.3) | 81.0 (55.5–86.3) |
| No leaf index | 125.2 (91.8–178.4) | 110.5 (82.3–217.0) | 30.4 (20.4–41.7) | 26.0 (17.3–34.4) | 110.2 (63.9–152.1) |
| Frozen counter | 137.3 (101.6–164.4) | 99.6 (78.7–112.0) | 33.8 (25.8–72.3) | 33.5 (22.5–43.9) | 99.2 (55.8–114.9) |
| No existence check | 119.5 (101.3–131.1) | 106.7 (87.4–144.3) | 28.8 (24.7–48.2) | 25.1 (15.5–33.2) | 95.2 (80.7–162.6) |
| No size check | 129.8 (124.5–165.6) | 111.8 (86.0–144.7) | 29.8 (29.1–44.8) | 27.0 (15.9–49.7) | 120.7 (83.2–149.6) |
| Constant time | 129.6 (98.8–157.3) | 96.4 (82.9–126.7) | 37.4 (22.6–43.7) | 28.0 (22.1–31.5) | 104.9 (80.5–159.7) |
| No history cases | 134.7 (116.9–146.8) | 116.3 (103.5–122.1) | 34.1 (28.9–37.8) | 31.9 (23.8–44.3) | 123.7 (114.0–129.7) |
| Rowid | 151.4 (82.6–179.8) | 118.4 (85.1–129.1) | 41.4 (29.5–50.0) | 25.5 (16.3–34.1) | 90.0 (66.1–112.9) |
| 2 columns | 138.0 (108.7–217.6) | 142.2 (92.5–189.5) | 34.8 (29.4–49.6) | 34.7 (23.3–40.9) | 112.2 (100.4–165.7) |
| 16 columns | 133.6 (122.8–193.5) | 130.6 (106.2–147.3) | 48.7 (34.9–50.1) | 36.6 (32.9–41.9) | 112.4 (84.1–118.6) |

### Random text keys, WAL bytes per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete |
| --- | ---: | ---: | ---: | ---: | ---: |
| Plain | 9909 (9692–10166) | 4120 | 135 (133–135) | 89 | 8817 (8796–8868) |
| Original | 30210 (29705–31518) | 21805 | 301 (297–304) | 222 (220–222) | 26440 (26430–26482) |
| No sequence index | 25544 (24576–25750) | 12360 | 254 (253–255) | 170 (168–173) | 17067 (17036–17088) |
| No leaf index | 24864 (24504–25400) | 21805 | 257 (256–258) | 221 (220–225) | 26409 (26399–26440) |
| Frozen counter | 26214 (24834–27264) | 13050 (12999–13545) | 290 (288–296) | 242 (241–242) | 17593 (17448–17974) |
| No existence check | 29623 (29026–30509) | 21805 | 301 (299–304) | 222 (220–222) | 26451 (26440–26471) |
| No size check | 30602 (29901–30849) | 21805 | 299 (297–301) | 222 (220–224) | 26430 (26409–26461) |
| Constant time | 30097 (29623–30426) | 21805 | 301 (299–301) | 222 (220–225) | 26430 (26399–26451) |
| No history cases | 30303 (29551–31343) | 21805 | 299 (298–302) | 221 (220–222) | 26420 (26399–26461) |
| Rowid | 32620 (31755–32775) | 20950 | 272 (271–272) | 175 | 21404 (21393–21424) |
| 2 columns | 30550 (30293–31003) | 21805 | 254 (253–258) | 176 (176–179) | 26121 (26111–26131) |
| 16 columns | 29932 (29736–31014) | 21805 | 313 (312–314) | 233 (233–236) | 26543 (26533–26585) |

### Integer keys, microseconds per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete |
| --- | ---: | ---: | ---: | ---: | ---: |
| Plain | 30.3 (21.5–40.5) | 30.3 (20.5–38.5) | 3.9 (3.5–4.5) | 1.3 (0.7–1.6) | 31.7 (17.8–36.3) |
| Original | 105.2 (83.2–156.4) | 113.3 (95.9–150.9) | 27.2 (23.3–42.6) | 31.2 (26.0–44.7) | 94.0 (74.6–185.9) |
| No sequence index | 95.6 (73.8–174.9) | 74.7 (54.5–177.2) | 26.4 (16.2–45.4) | 23.9 (22.4–24.8) | 72.9 (68.3–131.4) |
| No leaf index | 90.7 (60.4–128.1) | 85.0 (75.1–101.5) | 21.9 (15.4–29.2) | 25.4 (19.4–40.7) | 76.0 (60.9–81.4) |
| Frozen counter | 83.8 (81.4–112.3) | 80.5 (74.2–115.5) | 19.4 (14.7–32.4) | 28.9 (20.6–34.9) | 85.5 (72.5–91.4) |
| No existence check | 102.6 (62.2–130.2) | 86.9 (53.0–92.3) | 20.7 (19.0–34.7) | 23.2 (16.8–28.6) | 75.5 (43.9–81.3) |
| No size check | 94.4 (88.9–120.3) | 87.6 (78.5–132.1) | 22.7 (16.7–25.0) | 24.0 (20.5–29.9) | 80.6 (66.4–101.9) |
| Constant time | 89.6 (65.0–106.6) | 93.7 (66.7–111.1) | 19.8 (19.0–26.6) | 21.9 (17.7–25.3) | 74.2 (59.8–89.3) |
| No history cases | 113.5 (84.1–139.6) | 95.0 (88.9–107.1) | 21.5 (20.3–45.4) | 28.2 (21.8–29.8) | 78.5 (60.1–87.6) |
| Rowid | 88.0 (70.7–157.0) | 97.4 (83.1–163.8) | 24.4 (12.9–34.9) | 25.5 (15.8–45.3) | 68.1 (59.6–453.3) |
| 2 columns | 104.8 (62.9–133.4) | 88.4 (58.0–115.8) | 19.2 (11.3–28.9) | 21.2 (13.5–31.4) | 60.9 (48.2–102.0) |
| 16 columns | 113.8 (91.9–129.6) | 113.6 (66.0–168.3) | 28.7 (27.0–35.3) | 38.0 (28.6–44.4) | 81.1 (54.4–103.9) |

### Integer keys, WAL bytes per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete |
| --- | ---: | ---: | ---: | ---: | ---: |
| Plain | 5171 | 4120 | 64 | 64 | 4481 |
| Original | 22980 | 20899 | 129 | 123 | 17078 |
| No sequence index | 18592 | 12360 | 117 | 108 | 12721 |
| No leaf index | 18623 | 20899 | 119 | 123 | 17078 |
| Frozen counter | 18643 | 13473 (13411–13473) | 119 | 137 | 13545 (13483–13545) |
| No existence check | 22980 | 20899 | 129 | 123 | 17078 |
| No size check | 22980 | 20899 | 129 | 123 | 17078 |
| Constant time | 22980 | 20899 | 129 | 123 | 17078 |
| No history cases | 22980 | 20899 | 129 | 123 | 17078 |
| Rowid | 22238 | 20981 | 125 | 118 | 17078 |
| 2 columns | 22186 | 20899 | 78 | 71 | 16748 |
| 16 columns | 23175 | 20899 | 143 | 137 | 17181 |

## Alternatives

The alternatives experiment started with 14,000 rows, then sealed them before
the other writes, again reversing order each pass. Queue only skips
the seal. All other rows use the original seal statement.

The one-minute load ranged from 27.21 to 38.46.

### Random text keys, microseconds per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Original | 126.7 (74.0–160.3) | 102.0 (61.1–147.9) | 31.4 (26.8–42.2) | 28.6 (22.2–40.8) | 106.1 (90.2–171.4) | 53.3 (50.3–82.6) |
| Known leaves | 107.9 (84.0–167.9) | 98.4 (67.3–121.5) | 27.7 (18.3–34.1) | 31.8 (24.8–34.0) | 101.8 (70.5–125.6) | 45.7 (37.4–55.9) |
| Counter as rowid | 130.5 (106.9–173.3) | 131.7 (88.7–209.1) | 29.3 (26.3–32.8) | 37.5 (28.3–46.5) | 125.6 (94.0–225.9) | 43.5 (32.4–55.7) |
| Counter + known leaves | 127.5 (91.8–165.7) | 121.4 (92.1–137.4) | 24.6 (17.5–36.0) | 37.9 (28.7–42.8) | 111.8 (97.8–131.5) | 33.3 (29.4–42.2) |
| Rowid + known leaves | 124.6 (89.6–233.4) | 99.0 (72.0–224.0) | 30.0 (21.9–31.2) | 26.8 (22.8–34.9) | 92.9 (67.4–142.2) | 44.1 (30.6–46.5) |
| Extra pending index | 139.7 (110.7–289.1) | 128.1 (88.7–215.5) | 37.2 (26.5–46.2) | 33.9 (26.1–40.2) | 166.3 (96.6–204.7) | 74.5 (57.2–87.2) |
| Insert only | 159.1 (120.4–171.8) | 113.3 (84.9–158.9) | 34.4 (25.5–44.7) | 31.4 (20.3–41.9) | 100.7 (60.4–130.0) | 57.3 (53.5–72.2) |
| Queue only | 117.0 (103.2–193.3) | 101.4 (88.9–153.9) | 25.5 (18.7–52.8) | 24.5 (21.2–29.1) | 104.0 (89.0–176.5) | — |
| Sort before seal | 169.8 (122.2–384.5) | 117.1 (88.9–307.7) | 38.5 (32.8–47.2) | 31.0 (22.6–61.1) | 111.5 (90.3–295.3) | 62.1 (47.1–96.1) |

### Random text keys, WAL bytes per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Original | 30488 (29808–30952) | 21867 (21836–21950) | 504 (499–509) | 241 (240–241) | 26492 (26461–26512) | 965 (921–992) |
| Known leaves | 24277 (23773–24473) | 21867 (21836–21888) | 259 (258–261) | 240 (238–243) | 26461 (26440–26502) | 430 (427–437) |
| Counter as rowid | 27965 (27316–28294) | 25637 (25534–25709) | 257 (256–258) | 242 (241–242) | 30220 (29973–30262) | 123 (123–124) |
| Counter + known leaves | 23556 (22269–23690) | 25596 (25524–25647) | 247 (247–250) | 241 (240–242) | 30004 (29963–30025) | 121 (120–121) |
| Rowid + known leaves | 27707 (27213–28665) | 20961 | 262 (261–263) | 197 | 21311 (21301–21383) | 122 (121–122) |
| Extra pending index | 34835 (34413–35206) | 26863 (26863–26894) | 591 (588–597) | 304 (302–309) | 35824 (35803–35875) | 1042 (1021–1084) |
| Insert only | 30622 (29788–31086) | 21867 (21836–21867) | 512 (495–524) | 240 (239–241) | 26471 (26451–26492) | 960 (927–966) |
| Queue only | 24216 (23989–24792) | 21836 | 227 (226–228) | 185 (184–186) | 26471 (26461–26482) | — |
| Sort before seal | 30004 (29469–30828) | 21867 (21836–21898) | 507 (502–519) | 238 (238–240) | 26482 (26471–26512) | 426 (423–428) |

### Integer keys, microseconds per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Original | 122.2 (62.9–228.7) | 102.8 (68.7–305.8) | 27.1 (20.2–64.1) | 29.5 (25.1–54.5) | 80.1 (65.4–211.4) | 49.3 (39.8–82.2) |
| Known leaves | 103.2 (88.0–175.9) | 120.5 (89.3–300.6) | 25.3 (18.2–38.1) | 39.8 (23.6–86.1) | 129.3 (71.9–204.1) | 51.8 (37.1–61.2) |
| Counter as rowid | 104.6 (82.5–368.6) | 119.1 (110.7–466.4) | 25.4 (21.2–49.7) | 35.6 (30.4–87.3) | 120.5 (85.9–388.1) | 38.4 (33.0–109.1) |
| Counter + known leaves | 97.7 (72.6–186.3) | 102.1 (71.1–206.4) | 19.0 (11.6–45.8) | 32.4 (29.9–42.7) | 89.4 (81.7–167.5) | 35.9 (23.0–72.4) |
| Rowid + known leaves | 74.2 (69.5–148.5) | 81.1 (74.2–169.3) | 15.9 (14.9–21.4) | 22.6 (18.1–33.6) | 70.1 (54.3–91.3) | 31.2 (23.9–47.9) |
| Extra pending index | 95.1 (87.3–196.3) | 84.4 (65.4–196.4) | 23.5 (18.7–31.0) | 31.5 (22.6–63.9) | 80.7 (47.6–337.4) | 44.9 (31.8–61.9) |
| Insert only | 109.9 (92.8–123.2) | 108.2 (86.9–131.5) | 25.9 (22.5–29.9) | 29.3 (26.3–37.8) | 95.5 (70.5–164.4) | 43.0 (39.4–51.9) |
| Queue only | 78.8 (71.0–99.8) | 101.7 (74.3–108.7) | 21.4 (15.5–23.6) | 23.0 (19.8–26.9) | 77.4 (58.5–88.8) | — |
| Sort before seal | 115.7 (102.6–182.0) | 111.8 (102.0–153.8) | 22.6 (21.0–62.2) | 31.7 (30.3–38.8) | 103.1 (78.6–137.2) | 50.1 (40.9–60.1) |

### Integer keys, WAL bytes per row

| Variant | Insert | Update | Bulk insert | Bulk update | Delete | Seal |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Original | 22846 | 20961 | 127 | 141 | 16975 | 97 |
| Known leaves | 18695 | 20961 | 118 | 141 | 16975 | 94 |
| Counter as rowid | 22135 | 25266 | 122 | 152 | 25493 | 94 |
| Counter + known leaves | 17984 | 25235 | 113 | 151 | 25493 | 92 |
| Rowid + known leaves | 17984 | 20930 | 113 | 139 | 16975 | 92 |
| Extra pending index | 26966 | 25173 | 139 | 156 | 21095 | 99 |
| Insert only | 22846 | 20961 | 127 | 141 | 16975 | 97 |
| Queue only | 18200 | 20930 | 88 | 89 | 16975 | — |
| Sort before seal | 22846 | 20961 | 127 | 141 | 16975 | 97 |

### Why the store keeps both indexes

- **Pending rows.** Adding an index on the counter where
  `liken_sealed = 0` cost another 4,347 WAL bytes per single text
  insert. A caller can ask for changes including sealed rows, so
  that index cannot replace the unrestricted one.
- **Known leaves.** A partial leaf index where `liken_leaf IS NOT NULL`
  saved 6,211 bytes per single text insert on the original layout.
  The first seal sets leaf, checksum and sealed flag in one UPDATE.
  A subsequent edit clears only the flag. Filtering on the flag
  would lose the lookup for rows whose old checksum is still in the
  tree. A single index on (counter, leaf) or (leaf, counter) would
  only serve one of the two range lookups.
- **Counter as rowid.** This puts seals next to each other and saves
  the separate sequence index. With known leaves it cost 121 bytes
  per seal against 122 with a stable rowid. But changing the rowid
  also rewrites the key and leaf entries of a sealed row. Single text
  updates then cost 25,596 bytes against 20,961 with a stable rowid.
- **Insert only.** Removing the conflict arm entirely on INSERT
  gave 34.4 µs per bulk text insert against 31.4. SQLite already
  skips that arm for new keys. Even this optimistic case ignores
  tombstones and replacements. A separate probe would have to check
  for them.
- **Queue only.** A separate table of key, counter and deleted mark
  with a counter index took 25.5 µs and 227 bytes per bulk text
  insert. This excludes the drain and the cost of preserving versions.
  Two edits before a drain can have different clocks or extend a run.
  The key alone cannot recover those facts or answer a program
  reading the shadow in its transaction. The queue would need the
  very version the shadow already holds.
- **Key order.** Sorting each 5,000-row batch by key before calling
  Seal took 62.1 µs against 53.3 for text, including buffering.
  It reduced WAL bytes from 965 to 426. The stable rowid and known
  leaves together did better without buffering or changing the
  caller. With integer keys the order was already the same.
- **Skipping the second write.** The queue measures a program
  doing less work than the contract requires. A program cannot
  produce the checksum with the allowed SQL. Storing it elsewhere
  would still require a write,
  a link to the exact version and another lookup for change reads.
  The store keeps that write but uses the connection's change count
  to reject stale seals without materializing a RETURNING result.

The clock, size check, existence check and history rules stay.
The existence check covers a TEMP trigger that undoes an insert
before the store's trigger runs. The clock is still julianday.
Changing a version rule for a gain smaller than the timing variation
would also break agreement with `replica.Next`.

## Repeating the comparison

Run `go test -run '^$' -bench '^BenchmarkWrites$' -benchtime=1x ./store/`
from the component. Repeat in alternating builds with the same
benchmark files. The benchmark includes plain and replicated tables
with 14,000 initial rows. For the larger scale use
`-bench '^BenchmarkMillionRows$/^seal$'`. Start a fresh process for
each seal to avoid measuring a second seal of the same rows.
The diagnostic variants above were temporary changes to the SQL.
Only the working store and benchmarks remain.

## Correctness

The unchanged model compared 300 seeds of 400 steps to
`replica.Next` on each build. A new test checks the WAL pages
written for a fresh integer key. It found five on the original and
four with the partial index. A second test reads the last change
and the previous checksum through a leaf after an edit. SQLite
reports no full scan or sort for either lookup. Indexing only
currently sealed rows made that test report a scan.

The power-cut tests tried 2,565 cuts. The three safe configurations
kept every promised commit. The two deliberately unsafe ones refused
259 damaged files. No opened file had a gap or a wrong checksum.
The concurrent writer kill test passed with 25 kills. Only the Go
SQLite build ran here. The trigger text did not change and the new
partial index uses syntax available before SQLite 3.24.

On the shared machine the ordinary store suite took 34.855 s, then
78.831 s with verbose timing and 29.317 s on the final run. In the
verbose run the model took 24.69 s and the slowest group of cuts
took 31.40 s. The race run passed in 515.363 s. The 30-second
target is not reliable here. No seed, power cut or kill was removed.
