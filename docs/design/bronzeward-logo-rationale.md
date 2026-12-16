# Bronzeward: Logo and Rationale

## Decision

Bronzeward's visual identity is four vector assets in [`logo/`](logo/):

| Asset | File | Use |
|---|---|---|
| Logo | [`bronzeward-logo.svg`](logo/bronzeward-logo.svg) | The emblem and the name together; the default mark |
| Emblem | [`bronzeward-emblem.svg`](logo/bronzeward-emblem.svg) | The mark alone, where the name is already shown or space is small |
| Wordmark | [`bronzeward-wordmark.svg`](logo/bronzeward-wordmark.svg) | The name alone |
| Bronze Sentinel | [`bronzeward-sentinel.svg`](logo/bronzeward-sentinel.svg) | The mascot, for illustration; too detailed for small sizes |

![Bronzeward logo](logo/bronzeward-logo.svg)

The artwork follows from the [project name](bronzeward-name-rationale.md): the name points at Talos,
the bronze guardian of Crete, and the logo draws that guardian.

---

## The Bronze Sentinel

![Bronze Sentinel](logo/bronzeward-sentinel.svg)

The Sentinel is Talos drawn as a friendly bronze robot. It carries the two ideas of the name:

- **Bronze**: it is the bronze guardian, the same figure the [name rationale](bronzeward-name-rationale.md#the-talos-mythology)
  describes patrolling Crete.
- **Ward**: it stands upright and on watch, guarding its domain.

Its pose shows what Bronzeward does, not only what it guards:

- The **tablet** in its anatomical left hand (at the viewer's right) is the bronze tablet of the
  laws of Minos. In the name rationale's [mapping](bronzeward-name-rationale.md#architectural-meaning)
  those tablets are the published Talos configuration releases.
- Its **open right hand** welcomes the viewer. Bronzeward is operator-owned: the guardian works for
  the operator and does not keep the operator out.

## The emblem

![Bronzeward emblem](logo/bronzeward-emblem.svg)

The emblem is the Sentinel's helmet seen from the front, simplified to a symmetric shield. A helmet
names the guardian, and a shield names the act of guarding, so the one shape carries both halves of
"Bronzeward". The charcoal insets are the visor openings. It uses only the bronze and charcoal of
the palette, so it still reads at favicon size.

## The wordmark

![Bronzeward wordmark](logo/bronzeward-wordmark.svg)

The name is set in lowercase, rounded, geometric lettering in charcoal. Lowercase keeps the mark
plain and close to how the name appears as a command and a repository (`bronzeward`), which the
name rationale's [naming conventions](bronzeward-name-rationale.md#naming-conventions) prefer. The
lettering is converted to outlines, so the file needs no font.

---

## Palette

The assets use palette B, "deeper bronze": a darker, browner bronze than a shiny metal tone, so the
mark stays legible on a light background and does not read as gold.

| Colour | Hex | Role |
|---|---|---|
| Deeper bronze | `#8B5C39` | Main body of the emblem and the Sentinel |
| Light bronze | `#A07047` | Highlights and inner bands |
| Highlight bronze | `#B27D49` | Brightest surfaces of the Sentinel |
| Shadow bronze | `#6F482D` | Shaded surfaces of the Sentinel |
| Charcoal | `#202B2E` | Wordmark, visor insets and outlines |
| Deep charcoal | `#142024` | Darkest shadows of the Sentinel |
| Muted teal | `#5F928D` | The Sentinel's joints and chest core; the only colour that is not bronze or charcoal |

---

## File format

Every asset is a self-contained SVG: vector paths only, a transparent background, no embedded
raster image, no external font and no external resource. Each file carries a `<title>` and a
`<desc>` for screen readers.

An SVG scales to any size, so its file size depends on how many points its paths have, not on the
size it is displayed at. An earlier set of these assets was traced automatically from raster
artwork. Tracing produced the same design with uneven edges and thousands of fractional
coordinates: the Sentinel alone was 430 KB. The set kept here was redrawn with clean, integer
geometry. It renders sharper, is symmetric where the design is symmetric, and is three to twenty
times smaller (the Sentinel is 135 KB). The traced set and the raster originals are not kept.
