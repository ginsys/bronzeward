# Settings decided by place: does the machine configuration stay the same?

Investigation for [ginsys/bronzeward#1726](https://github.com/ginsys/bronzeward/issues/1726), part of
[ginsys/bronzeward#1686](https://github.com/ginsys/bronzeward/issues/1686). 27 December 2026. Program and output:
[experiments/settings-by-place](../../../experiments/settings-by-place/README.md).

## Answer

- **Places give today's bytes for a split state unless a fragment attached before clashes with a moved setting.** Only
  the proposal code's split was also compared with the import before it; five hand-built ones were not. A clash is
  another value or list (refused), or a block or address given again with less in it (another result, silently;
  section 3). The build has to compare every machine's bytes, before the split and after.
- **Neither the "small" nor the "large" mechanism gives the expected result in every case.** A third, **write out**,
  does: 38 of 38 cases, on contracts v1.14 and v1.15, when it also reads the generated base as its weakest text. Build
  that one.
- **The price is in attached fragments.** A single value is answered by one setting in own text. Where lists add up
  across fragments, converting means changing what is attached.

Words: a **place** is all machines, control planes or workers, an own group, or one machine. **Own text** is the
fragment a place (a machine, a group) holds for itself; a **library** fragment is shared. A **thinned import** is a
machine's imported text with the shared settings taken out.

## The rules measured

The issue's rules: the narrowest place wins a single value; an own fragment beats a library one at the same place; a
list given differently at two places is refused; `$patch: delete` means absent. The measurement had to add six:

- The generated base is weaker than every place: what a place sets replaces it, a list whole.
- An empty block is a setting: for Talos a block can count by being there (`.machine.features.imageCache`,
  `.cluster.discovery`; [old fields](20261226-talos-old-config-fields.md)).
- A null says nothing: the wider value stays, as today's composition has it (Talos `merge.go` lines 158 and 215),
  except on the two plain yes/no settings, where a stored fragment's null gives `false` today, so reading stored state
  as places has to write `false` there. Whether a person who types null gets a refusal is for the second build step.
- A delete of a block or document takes out what wider places set inside; a setting inside at a place as narrow or
  narrower is refused (documents: write out only). Write out also refuses two documents of one kind and name in a text.

## 1. The cases

Each expected result is written by hand from the rules (`cases_test.go.txt`). Most predate the mechanisms; some were
added or corrected after a run, as the file's history shows. Talos machinery v1.15.0.

- **Small**: the texts go to Talos from wide to narrow, with only this cut out: losing lists and deletes, values under
  a winning 0 or empty text, and whatever would override a setting the thinned import wins.
- **Large**: each text is cut to the settings it wins, then composed.
- **Write out**: the rules pick each winning setting, the base's included, and one text holds them, one document per
  identity. Talos lays nothing over anything, so none of its merge rules can change a winner.

| Mechanism | Cases | Fails on |
| --- | --- | --- |
| small | 35 of 38 | yes/no left out; address with fewer parts; the base's list |
| large | 36 of 38 | yes/no left out; the base's list |
| write out | 38 of 38 | |

- **Yes/no left out.** All machines: container `web` with `security: {machinedAccess: true}`. One machine: the same
  container with `security: {profile: restricted}`. Expected both; Talos gives `machinedAccess` absent, because the
  narrower text resets it by not saying it.
- **Address with fewer parts.** All: `url: https://example.test/a.yaml?v=1`; machine: `url: https://example.test`.
  Talos merges an address part by part, so the path and query stay.
- **The base's list.** The generated base exempts `kube-system` from pod security; a machine sets `[apps]`. Laid over
  the base, as composition lays fragments on a new cluster, Talos gives both, for write out too (37 of 38). **The
  build must hand the base to write out as one of its texts**, weaker than every place, its lists giving way instead
  of being refused, and compose the result with nothing under it. That took a few lines here. "Small" and "large" were
  not tried that way.

Three wrong expectations were corrected after a run: empty text over a text field reads `""`, not absent; a null is
accepted; a delete of the labels block takes the control-plane label too. All three mechanisms had to drop a winning
`$patch: delete` of a setting nothing holds, which composition refuses (of an absent document, it skips it). Reviews
found faults, now fixed: `version` was dropped, `/` split a key, key order made equals differ, block deletes did nothing.

## 2. What "small" would have to take out

Read from the types of all 107 document kinds (`types_test.go.txt`); the numbers count settings in the types, and the
program's output lists them, the last row's aside.

| A setting of this kind | Count | When two places give it |
| --- | --- | --- |
| list, appended or merged by a key | 120 + 5 | must take out the wider one |
| map, copied key by key | 12 | nothing to do: a key given replaces, even with empty text |
| plain number or text | 250 | must take out the wider one under 0 or empty |
| plain yes/no | 2 | cannot: leaving it out resets it |
| merged part by part (the disk size matcher among them fails instead) | 15 | must take out the wider one |
| merged by its own code, or free form | 44 + 27 | unknown from the types |
| replaced whole | 35 | nothing to do, unless the narrower block is empty |
| behind a pointer or in a map, where 0, empty and false count | 218 | nothing to do |

So "small" is not small: it needs the types, and cannot keep a plain yes/no. A type's own merge code is unread.

## 3. Stored states read as places

Layers global, site and cluster become all machines, role the role, workload a group, override the machine. The
thinned import is the machine's own. The 19 shapes were chosen to probe this; the counts are of these shapes, not a
share of real clusters. Today's result is composed in the order a publication uses; "same bytes" means the same
configuration digest (trailing newlines aside), without the hostname a publication adds last.

**Shapes where trimming the own text of what the fragments set is not enough: small 8, large 9, write out 10, of 19.**
Small has fewer because it keeps Talos's habits above. Write out's other 9 include the five thinned imports built by
hand (the proposal code would keep their mixed labels in the import; they show what composition does with that state).

A proposal moves a whole list as one setting (`internal/ingest/proposal.go`) and puts each setting in one group
(`internal/propose/classify.go`), but it keeps the fragments already attached (`internal/propose/project.go`). Its
acceptance compares both sides under today's composition only (`internal/api/proposals.go`), never under places. So a
split on a cluster with fragments of its own has to be compared under places too. `proposed_test.go.txt` runs the
proposal code on four machines (54 settings moved on each, a list, a yes/no and a per-role value too): same bytes.

| Shape (write out) | Keeps the bytes, fragments attached | Fragment settings still shared: taken out / detached |
| --- | --- | --- |
| thinned import over an attached fragment with another value | own text says today's value | |
| global and cluster give one label two values | own text says today's value | |
| two profiles, or a profile and the own selection, differ (2 shapes) | own text says today's value | |
| cluster address with a query, role address without | own text says today's address | |
| cluster sets a container yes/no, role restates the container | own text says `false` | 3 of 4 / 2 of 4 |
| thinned import over an attached fragment with another list | no: take the list out | 0 of 2 / 0 of 2 |
| global and cluster each add time servers | no: take the list out | 1 of 3 / 0 of 3 |
| import holds time servers, a fragment adds one | no: take the list out | 1 of 2 / 0 of 2 |
| cluster and role each add a file to a keyed list | no: take the list out | 1 of 3 / 0 of 3 |

"Own text" is the trimmed import plus that setting. As stored, the yes/no and address shapes silently give another
result and the other eight are refused; silently too, the two shapes where a fragment sets what the untrimmed import
holds, and the import-and-fragment list after a trim alone. For a list:

- **Take out** of each fragment the list, and give the whole of it as own text to each machine that needs it. This was
  composed and gives the same bytes. It changes a shared fragment: a new library version, which also concerns other
  clusters that use it, or a copy as the place's own fragment, which no longer follows the library.
- **Detach** the fragment from that machine. Only counted, not composed. It can then not stand at its place any more:
  every other machine of the place needs it attached one by one, or through an own group, which ranks above all and
  role and so changes what wins. A new machine does not get it. Which way the build offers is not decided here; the
  other machines of the place are not measured, as each shape has one.

## 4. Does each case fail when the mechanism is broken?

Nine deliberate breaks: order turned round, widest wins, losing list left in, wider value kept under 0 or empty,
nothing cut, refusals off, library beats own, delete ignored, null taken as a value. Every case that is not a control
(3 controls) fails under some break of some mechanism, not always the break of its own rule: in "small", order decides
a plain value, so "widest wins" changes only what is cut, and "null over a value" shows none there. In write out,
which cuts nothing, "nothing cut" lets a later text overwrite the winner; its own two breaks, dropping a winner and
writing a loser, fail 25 and 20 cases. Its texts in reverse order give the same bytes or the same refusal in 38 of 38.

## 5. Time

One comparison is 100 machines, each composed today's way and by places, from 10 texts (the import and 9 one-setting
fragments). 20 runs each, on 20 logical x86 processors shared with other work (load 3 to 5, in the output). Fastest /
median / slowest: small 1.16 / 1.19 / 1.31 s, large 1.17 / 1.20 / 1.37 s, write out 1.11 / 1.14 / 1.26 s. The spread
of one mechanism is wider than the difference between them; all sorted readings are in the program's output.

## What write out knows and loses

- It knows which keys name a document (`apiVersion`, `kind`, `name`, and `version` in the old main document only; 57
  of 107 kinds are named, and no other kind has a top-level `name`), `$patch: delete`, and an empty block. No merge
  rule, no type.
- An unknown kind reaches composition, which refuses it; references and embedded documents stay unresolved (3 cases).
- **A composition refusal names the written text, not the fragment the author wrote.** The build needs to map it back;
  it knows which text won each setting.
- It is the longest: 102 lines of code against 48 for "large" and 51 for "small", not counting what they share. About
  28 of them handle whole documents, inputs the other two were not tried on.

## Not tried

No server, database, schema, web page or real configuration. Not old and new Talos field forms together
([ginsys/bronzeward#1705](https://github.com/ginsys/bronzeward/issues/1705)), a profile's own clash rule, a send to a
node, or a map against a single value. Worker shapes use a control plane's generated base.
