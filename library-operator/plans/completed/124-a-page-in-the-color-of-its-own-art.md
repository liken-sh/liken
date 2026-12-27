# 124, A page in the color of its own art

Proposed and built on 2026-12-27, in the media browser. A survey of 216
backdrops chose the numbers.

## The problem

The page of a film or a series drew its text over the whole backdrop, and it
needed shade to read: a scrim behind the text column, another behind the
rows, a third under the strip, and a near-black ground under each caption.
Each one was drawn alone, so they added up where they met. Their edges
showed as lines, and a bright picture lost most of its light.

Softer shade does not fix this. In a survey of 763 backdrops, light text read
at 4.5:1 with no shade on 10% of them. A bright picture needs about 85% of its
light taken away, and a person sees a change of that size whatever the shape
of its edge.

## The page

The text no longer stands on the picture. The picture is at the right, 70% of
the page's width, and the rest of the page is one color that comes from the
picture's own left edge. The left side and the foot of the picture fade into
that color, so the picture looks as if it carries on.

- **The page is one opaque image.** A decode worker composes it once for each
  title and size and stores it with the rest of the scaled art. Nothing is
  laid over art when a frame is drawn, so nothing can add up.
- **The color is the median of the art's left 6%**, smoothed from top to
  bottom, and mixed in OKLab. An edge with a lightness over 0.60 makes a pale
  page, at 0.82 or lighter, with dark text. Any other edge makes a dark page,
  at 0.30 or darker, with light text. The color keeps the strength of the art,
  up to a chroma of 0.16.
- **Every color of text on a page is opaque.** A translucent dark grey loses
  its contrast on a pale page.
- **Text ends at 796 of 1920 pixels.** On 141 of the 216 backdrops the picture
  would still reach the ends of the lines, so the fade starts later on those,
  by 136 pixels at most, until each part of the column reads at 4.5:1.
- **The fade is over by the middle of the page.** It was half as wide again at
  first, and on a television a person who stood left of the middle was lost in
  it. 27 of the 216 backdrops have a face in the part it no longer covers.
- **The picture scrolls away with a film's page.** Rows are then always on the
  plain color. On a series page the picture ends above the stills.
- **The clock, the people, and the search glass keep their place** at the top
  right, over the picture. The clock is at one point of the panel on every
  screen of the browser, in the player, and on the idle screen. The strip's
  words are dark or light by the picture behind them and not by the page, and
  about half of the backdrops need no more than that. On the others, the
  picture gives up only what is in the way of the words. The bright parts come
  down behind light words, or the dark parts come up behind dark words, until
  the words read at 3:1, which is the ratio for large text. The change is made
  in the composed picture and runs out over some 300 pixels. Once the picture
  has scrolled away, the strip takes the page's colors.
- **The rows under a film are in one order**: cast, crew, set, franchises, more
  like this, more from a studio. Almost every film has a cast, so the first row
  is nearly always a full one.
- **A logo that the page hides is drawn as text.** Under 60% of its pixels at
  2:1, a logo is a smudge. A logo can also lose one of its lines, so each third
  of its height that holds 18% of the pixels or more needs 40% of them at 2:1.
  About one logo in five becomes text.
- **The home page's banner is a card in its own color.** The rest of that page
  stays black. A white card beside black is the brightest thing in a dark
  room, so the card's light has a limit.

The pages are stored as PNG. The store keeps other opaque art as JPEG, which
removes the dither, and a flat color without its dither shows bands. A page is
about 3 MB at 1080p and 10 MB at 4K, so the pages have a quarter of the cache
on the disk, and opening many titles does not push out the posters.

The ground and the logo of the page on the screen are decoded before any other
art. The queue served the newest request first, and a page asks for its ground
before its portraits, so a page could stay black until every portrait had
landed. A page that is still not ready after 0.4 seconds draws its words on
black, and the picture then rises under them.

On a franchise's page, each card stands on a blurred copy of its own art. That
copy is darker now, 7.5% of the art's light in place of 18%, and the words on it
are a lighter grey. On white art, the facts were at 2.5:1.

## What was set aside

- **The clock at the left of a title's page.** It was built, to keep the clock
  off the picture. The clock then moved between a wall and a title, and that
  was worse than a small change to the picture.
- **One quiet tone behind the clock.** The whole corner moved toward one tone,
  so a flat color that the clock already read on got a cloud on it.
- **A shade that measures the art and takes only what it needs.** It was
  built, and it was still too harsh, for the reason above.
- **A dark page for every title.** Beside a white picture it draws the same
  hard band that the scrims did.
- **A blurred or recolored picture behind the text.** It loses the art that
  the page is there to show.
- **A picture with its sides swapped, or text at the right**, where the
  subject stands at the left. The clock and the title would jump from page to
  page.

A picture with its own title in it shows the title twice, and the fade can cut
through the letters. Enrichment already prefers a backdrop with no text.
