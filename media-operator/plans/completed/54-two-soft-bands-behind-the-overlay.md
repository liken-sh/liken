# 54, Two soft bands behind the overlay

Proposed and built on 2026-12-27, in the display. No drill has run on a
cluster.

On 2027-01-02 the cast row got back its layout from before this plan: a solid
card for each person, with the film between them. This plan had put the row
and its heading, "In this scene", on one card, because the heading stood above
the bottom band, where a bright scene hid it. The heading is gone, because a
portrait with a name, a character, and an age explains itself. The cards are
inside the bottom band, so the row no longer moves the film's subtitles.

## The problem

The overlay's words stand on the film, and the display cannot read the film's
pixels, because they are in mpv's surface. So each part of the overlay had a
shade of its own, as dark as the brightest film could need. The shades were
flat black with short ramps, and they added up: with the cast row open, a
bright film kept less than half of its light, and a dark scene, which needs
no shade, was darkened as much.

## The bands

One module now owns all of the shade over the film: a band at the top and a
band at the bottom. They never meet, and the middle of the film is untouched.

- **The scene decides how dark they are.** The preview thumbnail nearest the
  current time says how bright the film is under each band's words. A dark
  scene gets no shade at all. The most a band hides is 62%. On pure
  white, most words then read at 4.5:1. The time over the bar stands where the
  band is lighter, and it reads at 3.8:1.
- **A band holds.** It takes its strength when the overlay appears, and a
  brighter scene raises it over seconds, so a cut never makes it flicker.
- **A film with no thumbnails gets 50%**, about what a bright scene needs.
- **The ramps are long and eased at both ends**, and they are dithered, so
  neither end shows as a line.
- **Everything else is a solid card**: the cast row, the volume, the track
  panels, the skip button, and the up-next card. An open track panel is the
  only thing on the screen, and the bands leave.
- **The film's subtitles rise above the bottom band**, so the band never dims
  them.

The display reads a sheet of thumbnails when the film moves onto it, about
once in 17 minutes, whether or not the overlay is up. It keeps a few
kilobytes of brightness for each thumbnail and not the picture.

## What was set aside

- **An outline or a shadow around each letter.** It is a hard edge on every
  letter, and it looks heavy on a dark scene.
- **The film made smaller, with the controls in the black around it.** It
  needs no shade, but the film moves each time the controls appear.
- **A shader or a brightness control in mpv.** The player hands decoded frames
  straight to the display, and neither one acts on them there.

With no thumbnails, the words on a scene that is pure white read at about
3:1, because the 50% is a guess. More shade on every such film would be
the harsh band again.
