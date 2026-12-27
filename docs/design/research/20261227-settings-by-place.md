# Settings decided by place: does the machine configuration stay the same?

Investigation for [ginsys/bronzeward#1726](https://github.com/ginsys/bronzeward/issues/1726), part of
[ginsys/bronzeward#1686](https://github.com/ginsys/bronzeward/issues/1686). 27 December 2026. Program and output:
[experiments/settings-by-place](../../../experiments/settings-by-place/README.md).

## Answer

- **The five split shapes measured keep the same bytes** (two as published, three edited afterwards). A proposal
  cannot leave another kind: no two of its texts say one setting (section 3). None is among the 8 of 17 chosen shapes
  where a machine needs its whole result as own text. The build still has to compare every machine.
- **Neither the "small" nor the "large" mechanism gives the expected result in every case.** A third, **write out**,
  does: 33 of 33 cases, on contracts v1.14 and v1.15, when it also reads the generated base as its weakest text. Build
  that one.
- **The price is in hand-written layers.** Where lists add up across layers, or a later fragment reset a yes/no
  setting, converting means changing what is attached, not only adding own text.

Words: a **place** is all machines, control planes or workers, an own group, or one machine. **Own text** is the
fragment a place (a machine, a group) holds for itself; a **library** fragment is shared. A **thinned import** is a
machine's imported text with the shared settings taken out.

## The rules measured

The issue's rules: the narrowest place wins a single value; an own fragment beats a library one at the same place; a
list given differently at two places is refused; `$patch: delete` means absent. The measurement had to add five:

- The generated base is weaker than every place: what a place sets replaces it, a list whole.
- An empty block is a setting: for Talos a block can count by being there (`.machine.features.imageCache`,
  `.cluster.discovery`; [old fields](20261226-talos-old-config-fields.md)).
- A null says nothing: the wider value stays, as today's composition has it (Talos `merge.go` lines 158 and 215;
  "small" passes that case by leaving it to Talos). Whether a person who types null gets a refusal is for the second
  build step.
- Write out refuses two documents of one kind and name in one text, and a document deleted at one place and set at a
  place as narrow or narrower.

## 1. The cases

Each expected result was written by hand from the rules before the mechanisms existed (`cases_test.go.txt`); the
base's list and the empty block came later, before the change that answers them. Talos machinery v1.15.0.

- **Small**: the texts go to Talos from wide to narrow, with only the losing lists, losing deletes and values under 0
  or empty text cut out.
- **Large**: each text is cut to the settings it wins, then composed.
- **Write out**: the rules pick each winning setting, the base's included, and one text holds them, one document per
  identity. Talos lays nothing over anything, so none of its merge rules can change a winner.

| Mechanism | Cases | Fails on |
| --- | --- | --- |
| small | 30 of 33 | yes/no left out; address with fewer parts; the base's list |
| large | 31 of 33 | yes/no left out; the base's list |
| write out | 33 of 33 | |

- **Yes/no left out.** All machines: container `web` with `security: {machinedAccess: true}`. One machine: the same
  container with `security: {profile: restricted}`. Expected both; Talos gives `machinedAccess` absent, because the
  narrower text resets it by not saying it.
- **Address with fewer parts.** All: `url: https://example.test/a.yaml?v=1`; machine: `url: https://example.test`.
  Talos merges an address part by part, so the path and query stay.
- **The base's list.** The generated base exempts `kube-system` from pod security; a machine sets `[apps]`. Laid over
  the base, as composition lays fragments on a new cluster, Talos gives both, for write out too (32 of 33). **The
  build must hand the base to write out as one of its texts**, weaker than every place, its lists giving way instead
  of being refused, and compose the result with nothing under it. That took a few lines here. "Small" and "large" were
  not tried that way.

Two expectations were wrong and were corrected after the first run: empty text over a text field reads `""`, not
absent; a null is accepted, not refused. All three mechanisms also had to drop a winning `$patch: delete` of something
that nothing holds, which composition refuses.

## 2. What "small" would have to take out

Read from the types of all 107 document kinds (`types_test.go.txt`); the numbers count settings in the types, and the
full list is in the program's output.

| A setting of this kind | Count | When two places give it |
| --- | --- | --- |
| list, appended or merged by a key | 120 + 5 | must take out the wider one |
| map, copied key by key | 12 | must take out wider values under empty text |
| plain number or text | 249 | must take out the wider one under 0 or empty |
| plain yes/no | 2 | cannot: leaving it out resets it |
| merged part by part | 15 | must take out the wider one |
| merged by its own code, or free form | 44 + 27 | unknown from the types |
| replaced whole | 35 | nothing to do |

So "small" is not small: it needs the types, and it still cannot express a yes/no. The reading does not show what a
type's own merge code does.

## 3. Stored states read as places

Layers global, site and cluster become all machines, role the role, workload a group, override the machine. The
thinned import is the machine's own. The 17 shapes were chosen to probe this; the counts are of these shapes, not a
share of real clusters. Today's result is composed in the order a publication uses, and compared byte for byte.

**Shapes that need the whole result as own text: small 6, large 7, write out 8, of 17.** Small needs fewer because it
keeps Talos's habits above. For write out the other 9 give the same bytes: the five split shapes (the published ones
with a list and a yes/no among the moved settings), one where two layers agree, one with an empty block, and two where
a fragment sets what the import still holds, once the own text is trimmed.

A split is safe because a proposal moves a whole list as one setting (`internal/ingest/proposal.go`), puts each
setting in one group (`internal/propose/classify.go`) and is accepted only if each machine composes the same
(`internal/api/proposal_acceptance.go` line 137). So places have nothing to decide. A split makes none of write out's
8; each needs fragments written by hand, which today's pages allow (all six layers, and profiles).

| Shape | Why | Own text enough while fragments stay? | Settings still shared: taken out / detached |
| --- | --- | --- | --- |
| cluster sets a container yes/no, role restates the container | reset yes/no | no, the fragment's true wins | 3 of 4 / 2 of 4 |
| cluster address with a query, role address without | merged part by part | yes | |
| global and cluster give one label two values | order between two that differ | yes | |
| global and cluster each add time servers | lists add up | no, refused | 1 of 3 / 0 of 3 |
| import holds time servers, a fragment adds one | lists add up | no, refused | 1 of 2 / 0 of 2 |
| two profiles of one layer differ | order between two that differ | yes | |
| a profile and the own selection differ | order between two that differ | yes | |
| cluster and role each add a file to a keyed list | lists add up | no, refused | 1 of 3 / 0 of 3 |

All but the first two are refused by the rules themselves until converted, so nothing changes silently. The first two
compose without a word and give another result: **the conversion must compare every machine's bytes.**

Where own text is not enough, two ways were measured to give the same bytes:

- **Detach** the fragment from that machine. It can then not stand at its place any more: every other machine of the
  place needs it attached one by one, or through an own group, which ranks above all and role and so changes what
  wins. A new machine does not get it. In these 4 shapes 6 fragments would leave their place.
- **Take out** of the fragment only the list or setting the machine cannot take, and give it as own text to each
  machine that needs it. This changes a shared fragment: a new library version, which also concerns other clusters
  that use it, or a copy as the place's own fragment, which no longer follows the library. The list is then held once
  per machine; the reset yes/no needs no copy, as absent means false. More stays shared than with detaching, in all 4.

Which one the build offers is not decided here; a split needs neither. Not measured: the other machines of the place,
as each shape has one.

## 4. Does each case fail when the mechanism is broken?

Nine deliberate breaks: order turned round, widest wins, losing list left in, wider value kept under 0 or empty,
nothing cut, refusals off, library beats own, delete ignored, null taken as a value. Every case that is not a control
(5 controls) fails under some break of some mechanism; "null over a value" shows none in "small", where Talos does the
work. Write out has two breaks of its own: dropping a winner fails 23 cases, writing a loser fails 19. Its texts in
reverse order give the same bytes or the same refusal in 33 of 33.

## 5. Time

One comparison is 100 machines, each composed today's way and by places, from 10 texts (the import and 9 one-setting
fragments). 20 runs each, on a 20-core x86 workstation busy with other work (load 11 to 16). Fastest / median /
slowest: small 1.54 / 1.89 / 3.69 s, large 1.50 / 1.90 / 2.25 s, write out 1.55 / 1.80 / 2.13 s. The spread of one
mechanism is wider than the difference between them; all sorted readings are in the program's output.

## What write out knows and loses

- It knows which keys name a document (`apiVersion`, `kind`, `name`, `version`; 57 of 107 kinds are named, and no
  other kind has a top-level `name`), `$patch: delete`, and an empty block. No merge rule, no type.
- A kind this Talos library does not know passes through and composition refuses it.
- Secret references and embedded documents come out as written, nothing resolved (3 cases).
- **A composition refusal names the written text, not the fragment the author wrote.** The build needs to map it back;
  it knows which text won each setting.
- It is the longest: 102 lines of code against 48 for "large" and 51 for "small", not counting what they share. About
  28 of them handle whole documents, inputs the other two were not tried on.

## Not tried

No server, database, schema or web page, and no real configuration. Not old and new Talos field forms together
([ginsys/bronzeward#1705](https://github.com/ginsys/bronzeward/issues/1705) holds that), not a profile's own clash
rule, nothing sent to a node, not a map in one text against a single value in another. The split shapes were cut by
hand, not by the proposal code. Worker shapes use a control plane's generated base.
