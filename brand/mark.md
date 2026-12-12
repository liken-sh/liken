# The mark

`liken`'s icon is a patch of lichen, drawn as hexagonal tiles.

![The liken mark](liken.svg)

Look closely at a patch of lichen on a rock. What looks like a
single organism is a fungus living with an alga or a cyanobacterium.
They live so closely together that we give the lichen itself a name
and classify it as a unit.

The mark connects that partnership to the design of `liken`. The Linux kernel and `k3s`
have separate upstream projects. On a `liken` machine they boot
together as one system.

Lichens can be among the first things to grow on bare rock.
They survive heat and drought and help turn rock into soil.
`liken` can start with a machine that has nothing installed and
run a Kubernetes cluster on machines with 1 GB of memory.

## The tiles

Many crustose lichens grow flat against rock. As they age, and as
repeated wetting and drying shrinks the crust, the surface cracks into
small polygonal plates. Each plate is called an *areole*, and a
thallus built this way is *areolate*. The icon draws that mosaic, one
areole to a tile.

The areoles are drawn as hexagons because the Kubernetes community
uses hexagons, in Helm's logo and in the backdrops of community
talks. So the same picture refers to lichen on rock and to
Kubernetes.

One tile is orange and the rest are green. *Xanthoria*, one of the
most common rock lichens, is a vivid orange, and the single orange
tile gives the mark a focal point.

The tiles get smaller toward one edge to suggest a colony spreading
across the rock. In a real lichen, cracks tend to form first in the
older center, so you can't count on finding the smallest areoles at
the edge.

## The colors

The greens come from crustose lichens on stone, from deep moss to
pale sage. The orange tile comes from *Xanthoria*.

| Name | Hex |
| --- | --- |
| Deep moss | `#4a5d3a` |
| Mid sage | `#6e8352` |
| Light sage | `#93a877` |
| Pale sage | `#b4c49a` |
| Xanthoria | `#e0872f` |

The mark has a transparent background, so it works on both light
and dark surfaces. Every tile is one flat color with no gradient or
effect, so the mark stays legible at favicon size and would print
in one ink.

`liken.css` uses these colors for its link color and for `--warm`,
its second accent. The comment at the top of `liken.css` lists the
shade of each in the light and the dark scheme.

## The files

To change the mark, edit `liken.svg`, run `make`, and commit the
files that change. The `Makefile` lists the tools you'll need and
the files they generate, including `favicon.ico`, the `liken.png`
avatar for GitHub, and the copies in `static/` and `assets/`.

We commit the generated files so you can use the images without
installing a rasterizer. Sites that use the theme can serve them
without a separate build step.

See [Motion](motion.md) for when and how to animate the mark.

## Sources

These references describe how lichens grow and which organisms live
together in a lichen.

* Irwin M. Brodo, Sylvia Duran Sharnoff, and Stephen Sharnoff,
  *Lichens of North America* (Yale University Press, 2001), the
  standard field reference for the symbiosis and for growth forms.
* [British Lichen Society: Lichen
  Morphology](https://britishlichensociety.org.uk/learning/lichen-morphology),
  for areoles and the areolate crustose thallus.
* [Crustose lichen](https://en.wikipedia.org/wiki/Crustose_lichen) and
  [Lichen](https://en.wikipedia.org/wiki/Lichen), Wikipedia, for the
  mycobiont/photobiont symbiosis and the pioneer role in primary
  succession, both with citations to the primary literature.
