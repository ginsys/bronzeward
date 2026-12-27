# Settings decided by place: does the machine configuration stay the same?

Investigation for [ginsys/bronzeward#1726](https://github.com/ginsys/bronzeward/issues/1726), part of
[ginsys/bronzeward#1686](https://github.com/ginsys/bronzeward/issues/1686). 27 December 2026. Program and output:
[experiments/settings-by-place](../../../experiments/settings-by-place/README.md).

## Answer

- **The splits measured keep the same bytes where no fragment attached before sets a moved setting differently**: one
  made by the product's proposal code, five built by hand. Where one does, today the later one wins and places refuse
  the two (section 3). The build has to compare every machine's bytes.
- **Neither the "small" nor the "large" mechanism gives the expected result in every case.** A third, **write out**,
  does: 34 of 34 cases, on contracts v1.14 and v1.15, when it also reads the generated base as its weakest text. Build
  that one.
- **The price is in attached fragments.** A single value is answered by one setting in own text. Where lists add up
  across fragments, converting means changing what is attached.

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

Each expected result is written by hand from the rules (`cases_test.go.txt`). Most predate the mechanisms; some
were added or corrected after a run, as the file's history shows. Talos machinery v1.15.0.

- **Small**: the texts go to Talos from wide to narrow, with only the losing lists, losing deletes and values under 0
  or empty text cut out.
- **Large**: each text is cut to the settings it wins, then composed.
- **Write out**: the rules pick each winning setting, the base's included, and one text holds them, one document per
  identity. Talos lays nothing over anything, so none of its merge rules can change a winner.

| Mechanism | Cases | Fails on |
| --- | --- | --- |
| small | 31 of 34 | yes/no left out; address with fewer parts; the base's list |
| large | 32 of 34 | yes/no left out; the base's list |
| write out | 34 of 34 | |

- **Yes/no left out.** All machines: container `web` with `security: {machinedAccess: true}`. One machine: the same
  container with `security: {profile: restricted}`. Expected both; Talos gives `machinedAccess` absent, because the
  narrower text resets it by not saying it.
- **Address with fewer parts.** All: `url: https://example.test/a.yaml?v=1`; machine: `url: https://example.test`.
  Talos merges an address part by part, so the path and query stay.
- **The base's list.** The generated base exempts `kube-system` from pod security; a machine sets `[apps]`. Laid over
  the base, as composition lays fragments on a new cluster, Talos gives both, for write out too (33 of 34). **The
  build must hand the base to write out as one of its texts**, weaker than every place, its lists giving way instead
  of being refused, and compose the result with nothing under it. That took a few lines here. "Small" and "large" were
  not tried that way.

Two expectations were wrong and were corrected after the first run: empty text over a text field reads `""`, not
absent; a null is accepted, not refused. All three mechanisms also had to drop a winning `$patch: delete` of something
that nothing holds, which composition refuses. A review found two faults in the program: it dropped a document's own
setting called `version`, and took list entries whose keys are in another order for different ones.

## 2. What "small" would have to take out

Read from the types of all 107 document kinds (`types_test.go.txt`); the numbers count settings in the types, and the
full list is in the program's output.

| A setting of this kind | Count | When two places give it |
| --- | --- | --- |
| list, appended or merged by a key | 120 + 5 | must take out the wider one |
| map, copied key by key | 12 | nothing to do: a key given replaces, even with empty text |
| plain number or text | 250 | must take out the wider one under 0 or empty |
| plain yes/no | 2 | cannot: leaving it out resets it |
| merged part by part | 15 | must take out the wider one |
| merged by its own code, or free form | 44 + 27 | unknown from the types |
| replaced whole | 35 | nothing to do |

So "small" is not small: it needs the types, and it still cannot express a yes/no. The reading does not show what a
type's own merge code does.

## 3. Stored states read as places

Layers global, site and cluster become all machines, role the role, workload a group, override the machine. The
thinned import is the machine's own. The 19 shapes were chosen to probe this; the counts are of these shapes, not a
share of real clusters. Today's result is composed in the order a publication uses, and compared byte for byte.

**Shapes where trimming the own text of what the fragments set is not enough: small 8, large 9, write out 10, of 19.**
Small has fewer because it keeps Talos's habits above. The 9 that write out answers include the five hand-built splits.

A proposal moves a whole list as one setting (`internal/ingest/proposal.go`) and puts each setting in one group
(`internal/propose/classify.go`), but it keeps the fragments already attached (`internal/propose/project.go`). Its
acceptance compares both sides under today's composition only (`internal/api/proposals.go`), never under places.
So a split on a cluster with fragments of its own has to be compared under places too. `proposed_test.go.txt` runs the
proposal code on four machines (54 settings moved, a list, a yes/no and a per-role value among them): same bytes.

| Shape (write out) | Keeps the bytes, fragments attached | Fragment settings still shared: taken out / detached |
| --- | --- | --- |
| split over an attached fragment with another value | own text says today's value | |
| global and cluster give one label two values | own text says today's value | |
| two profiles, or a profile and the own selection, differ (2 shapes) | own text says today's value | |
| cluster address with a query, role address without | own text says today's address | |
| cluster sets a container yes/no, role restates the container | own text says `false` | 3 of 4 / 2 of 4 |
| split over an attached fragment with another list | no: take the list out | 0 of 2 / 0 of 2 |
| global and cluster each add time servers | no: take the list out | 1 of 3 / 0 of 3 |
| import holds time servers, a fragment adds one | no: take the list out | 1 of 2 / 0 of 2 |
| cluster and role each add a file to a keyed list | no: take the list out | 1 of 3 / 0 of 3 |

"Own text" here is the trimmed import plus that one setting. The yes/no and address shapes compose without a word and
give another result; the rest are refused until converted. For a list there are two ways:

- **Take out** of each fragment the list, and give the whole of it as own text to each machine that needs it. This was
  composed and gives the same bytes. It changes a shared fragment: a new library version, which also concerns other
  clusters that use it, or a copy as the place's own fragment, which no longer follows the library.
- **Detach** the fragment from that machine. Only counted, not composed. It can then not stand at its place any more:
  every other machine of the place needs it attached one by one, or through an own group, which ranks above all and
  role and so changes what wins. A new machine does not get it.

Which one the build offers is not decided here. Not measured: the other machines of the place, as each shape has one.

## 4. Does each case fail when the mechanism is broken?

Nine deliberate breaks: order turned round, widest wins, losing list left in, wider value kept under 0 or empty,
nothing cut, refusals off, library beats own, delete ignored, null taken as a value. Every case that is not a control
(4 controls) fails under at least one break, not always the break of its own rule; "null over a value" shows none in
"small", where Talos does the work. In write out, which cuts nothing, "nothing cut" lets a later text overwrite the
winner; its own two breaks, dropping a winner and writing a loser, fail 24 and 20 cases. Its texts in reverse order
give the same bytes or the same refusal in 34 of 34.

## 5. Time

One comparison is 100 machines, each composed today's way and by places, from 10 texts (the import and 9 one-setting
fragments). 20 runs each, on 20 logical x86 processors busy with other work (load 11 to 20, in the output). Fastest /
median / slowest: small 1.37 / 1.51 / 2.90 s, large 1.36 / 1.48 / 1.78 s, write out 1.37 / 1.50 / 1.84 s. The spread
of one mechanism is wider than the difference between them; all sorted readings are in the program's output.

## What write out knows and loses

- It knows which keys name a document (`apiVersion`, `kind`, `name`, and `version` in the old main document only; 57
  of 107 kinds are named, and no other kind has a top-level `name`), `$patch: delete`, and an empty block. No merge
  rule, no type.
- A kind this Talos library does not know passes through and composition refuses it.
- Secret references and embedded documents come out as written, nothing resolved (3 cases).
- **A composition refusal names the written text, not the fragment the author wrote.** The build needs to map it back;
  it knows which text won each setting.
- It is the longest: 102 lines of code against 48 for "large" and 51 for "small", not counting what they share. About
  28 of them handle whole documents, inputs the other two were not tried on.

## Not tried

No server, database, schema or web page, and no real configuration. Not old and new Talos field forms together
([ginsys/bronzeward#1705](https://github.com/ginsys/bronzeward/issues/1705) holds that), not a profile's own clash
rule, nothing sent to a node, not a map in one text against a single value in another. Only one split came from the
proposal code, on generated configurations. Worker shapes use a control plane's generated base.
