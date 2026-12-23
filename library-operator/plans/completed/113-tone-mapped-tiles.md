# 113, Tone-mapped tiles

Proposed and built on 2026-12-23. The trickplay worker tone maps the
tiles of an HDR video, and a volume with tiles from before this change
gets new ones for its HDR videos. It adds to the worker of
[plan 58](58-trickplay-on-the-gpu.md). No drill on a real cluster has
run.

## The problem

The worker scaled each frame and wrote it as a JPEG, with no change to
its values. An HDR video stores its picture on the PQ or the HLG curve,
in BT.2020 color. A JPEG reader takes the same values as SDR, so the
thumbnails were gray and had little color. The tiles of Dolby Vision
profile 5, whose planes are not even YCbCr, were green and purple.

## The filters

The tone mapping is a chain of `zscale` and `tonemap`, between the
scale and the grid. The ffmpeg base image has both, so the image does
not change. The chain works on a frame of 320 pixels every ten seconds,
so it adds little to a decode that reads every frame.

It takes the frame to linear light where 1 is 203 cd/m², the reference
white of BT.2408, converts it to BT.709 primaries, and compresses it
with the `mobius` curve from a peak of 1000 cd/m². The peak is a
constant. Many files state none, and `tonemap` reads the ones that are
stated against another reference white.

The measure was the difference from mpv's own rendering of the same
frame, over real frames at tile size and over color bars.

- `hable` at a white of 100 cd/m² and `reinhard` were darker than mpv
  on bright scenes.
- The perceptual intent of ffmpeg's own `scale` filter needs one filter
  and no more, and was the darkest on bright scenes.
- `mobius` was the closest. Its default desaturation was a little
  closer on one bright frame, and it faded bright colors to white on
  HLG color bars, so the chain turns it off.
- `libplacebo` is what mpv uses, and it is in the image. It needs a
  Vulkan device, and a worker with no GPU has none. Two paths would
  give two looks in one library.

An SDR video keeps the filters it had, so its tiles are the same bytes.

## The memory of the decode

Each decoder thread holds frames, and ffmpeg starts one for each core. A
4K HEVC film took 990 MiB with 16 threads, above the container's limit
of 768Mi, in software and through VA-API. The worker decodes on four
threads, where the same film took at most 696 MiB, page cache included.
A 4K decode is slower on a node with many cores.

## Which videos

The probe's record of the file decides, by the video stream with the
most pixels, and the worker tells ffmpeg to decode that stream.

- **PQ and HLG** are tone mapped. HDR10+ is PQ, and its metadata is
  not read. Where the tags leave out the primaries or the matrix, or
  give ones that no HDR video uses, the chain states BT.2020, because
  `zscale` refuses a frame that has none.
- **Dolby Vision with a base layer** is treated as that layer: PQ, HLG,
  or SDR.
- **Dolby Vision profile 5** is known by its Dolby Vision record, more
  than 8 bits, and no transfer function. Its planes are IPT, and
  metadata in each frame gives the curves that restore them. The worker
  applies one fixed curve for brightness and two for color, and then
  Dolby's matrices. The brightness curve hardly changed between the
  scenes measured. The color offsets did, so a scene can have a tint.
  The curves come from the scenes of one series, and another studio's
  files can differ more.
- **A video with no transfer function** is SDR, as it is to a player.
  A guess from the bit depth would be wrong for the many 10-bit SDR
  videos.

## Tiles that a volume already has

The trickplay ledger's attempt records `toneMapping`, the version of
the filters, as the probe records the version of each measurement. The
walk drops a found attempt of a lower version when the probe's record
says the video is HDR. The gap then holds each HDR video that has no
found attempt, along with each video that has no tiles.

The catalog keeps the path of the old tiles, so the seek bar shows gray
thumbnails, not none, until the worker replaces the directory. A decode
that fails leaves the old tiles in place.

Since the tiles stay, a failed decode does not take the video out of the
gap. The worker writes an error attempt before the decode starts, so a
container that the kernel kills still leaves one, and a ledger that
takes no write costs no decode. A second unfinished decode in a row
leaves a miss, which holds for 30 days. An error keeps the
version of the tiles that are there.

The worker replaces a directory only if its one entry is the worker's
layout folder and ffmpeg wrote the first sheet, which it knows by the
`Lavc` comment. Jellyfin writes its sheets with Skia and they have no
such comment. The ledger could not decide this, because a second visit
to this worker's own tiles records them as already there. So tiles that
a person made with ffmpeg in the same layout are replaced. A directory
from another tool is visited once, kept, and recorded at the current
version.

A change to the filters that a person can see raises the version, which
costs one decode of each HDR video.
