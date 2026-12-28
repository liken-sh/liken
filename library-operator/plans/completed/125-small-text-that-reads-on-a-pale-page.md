# 125, Small text that reads on a pale page

Proposed and built on 2026-12-28, in the media browser. Nobody has looked at
it on a TV yet.

## The problem

`library-operator` plan 124 gives the page of a film or a series the color of
its own art, with dark text on a pale page. The colors pass 4.5:1, but a
person across the room could not read the small text on a 1080p TV.

The ratio of two flat colors is not the ratio that a person sees. The renderer
blends the edge of a letter in linear light, which makes a thin dark stroke on
a pale ground paler than its ink. A stroke of small text is one or two pixels
wide at 1080p, so most of it is edge. On one real page, the plot had a mean
contrast of 5.4 over its inked pixels, the facts 4.2, the status line 3.9, and
the headings of the rows 3.8. The large title had 7.7, and the light words on
the dark buttons had 10. That page is darker than the six in the table at the
end, so its figures are lower than the ones there.

## The design

On the pale page of a title:

- **The ink is darker.** Text is near black in the page's hue. The quiet text,
  such as the facts and the headings, takes the color that the text had.
- **Small upright text is semibold.** Small is every size under the title's.
  The title stays regular, and so do the words on the dark buttons.
- **Italic lines only get the darker ink**, because the browser has no
  semibold italic face.

The weight is a part of the ink. An ink's text colors are pens, and a pen is a
color with a weight, so a view that draws with the page's ink draws in the
page's weight. Everything that measures text takes the face it draws in. A
semibold line is about 3% wider, so a page wraps, cuts, and places its words
for its own weight.

A page can open before its ground is ready. The weight changes in the same
frame that the ground lands, while the ground is still black, so no line moves
in sight.

These stay as they were:

- dark pages, the black walls, and every other screen
- the color of the page, and the stored images of the pages
- the home page's banner, which can also be pale
- the strip with the clock. It takes the page's darker color after the
  picture has scrolled away, and it keeps its regular weight, so the clock
  has one width on every screen.

## What was set aside

- **Darker ink alone.** The strokes stay as thin, so the edge still takes most
  of the gain. The italic lines show how much the ink gives without the
  weight: 4.3 became 5.3.
- **A paler page.** It adds contrast, but a pale page glares in a dark room.
- **The renderer's other blend, iced's `web-colors`.** It makes dark strokes
  heavier, but it changes the text and the colors of every screen.

## What was measured

The mean contrast of the inked pixels on a film's page at 1080p, on six flat
page colors. A pixel is inked at 1.5:1 or more against the page.

| Text | Before | After |
| --- | --- | --- |
| plot | 5.9 to 6.8 | 7.7 to 8.9 |
| cast names | 5.3 to 5.9 | 7.4 to 8.5 |
| facts | 4.6 to 5.1 | 6.9 to 8.0 |
| status line | 4.2 to 4.6 | 6.8 to 7.8 |
| headings of the rows | 4.2 to 4.5 | 6.3 to 7.2 |
| roles, in italic | 4.1 to 4.6 | 5.2 to 5.8 |
| tagline, in italic | 5.6 to 6.3 | 6.1 to 7.0 |

A headless test draws the page in each of the six colors and holds a floor
between the two columns for every row but the tagline, whose two ranges
overlap.

A dark film page was the same to the pixel before and after, at 1080p, at 4K,
and at 1366 by 768. So was the home page with a pale banner.
