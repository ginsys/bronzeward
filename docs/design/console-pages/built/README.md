# Rows 1 and 8 as built: the cluster page, the machine page and the configuration as sections

Pictures for [ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352), each reduced to a fixed
palette.

## Renders on synthetic data

The real page components and stylesheet in headless Chrome at 1280 and 1600 px, on made-up answers for a ten-machine
cluster "orchard". **They are not the running console and show no live behaviour**; the header and navigation around
the page are written by hand, without icons. They were drawn before two corrections: the up-to-date sentence now says
that the applied configuration matches the selected release's, and where the machine picture reads "by adopt" a server
reports an adoption as "adoption".

| State | 1280 px | 1600 px |
| --- | --- | --- |
| Imported, not managed | [imported](imported-1280.webp) | [imported](imported-1600.webp) |
| Adopted, no fragment yet | [adopted](adopted-1280.webp) | [adopted](adopted-1600.webp) |
| One plan waits, one machine frozen | [mixed](mixed-1280.webp) | [mixed](mixed-1600.webp) |
| Up to date | [up to date](uptodate-1280.webp) | [up to date](uptodate-1600.webp) |
| One machine with a waiting plan | [machine](machine-1280.webp) | [machine](machine-1600.webp) |

![One plan waits and one machine is frozen, 1280 px, synthetic data](mixed-1280.webp)

## Row 8 as built: the configuration as sections

The same kind of render for the machine page and the release review, in PNG reduced to 40 colours, on a synthetic
machine "oak" and a synthetic redacted configuration. Every secret is a badge; no value is in any picture. The sections
show what the contract's schema describes and the rest under Other settings, as stored
([ginsys/bronzeward#1387](https://github.com/ginsys/bronzeward/issues/1387)). The header and navigation are written by
hand, and the machine page's identifier line stays until row 5.

| Page | 1280 px | 1600 px |
| --- | --- | --- |
| The machine page, "Configuration it would receive" | [machine](config-machine-1280.png) | [machine](config-machine-1600.png) |
| The release review, "Rendered configuration" | [review](config-review-1280.png) | [review](config-review-1600.png) |

![The machine page with its configuration as sections, 1280 px, synthetic data](config-machine-1280.png)

## Row 2, part A: the one-draft page

The real draft page component and stylesheet in headless Chrome at 1280 and 1600 px, on made-up answers for the same
ten-machine cluster "orchard": three imports for the adopt picture, nine machines applied and one plan waiting for the
published one. **They are not the running console and show no live behaviour**; the page's own header and navigation
are left out. The Entries table still reads "What changes" as before: the entry differences are a later part (A2).

| State | 1280 px | 1600 px |
| --- | --- | --- |
| Open, nothing to adopt: Publish is the one filled button | [open](draft-open-1280.png) | [open](draft-open-1600.png) |
| Open, holding imports: Adopt is the one filled button | [imports](draft-imports-1280.png) | |
| Published: one plan waits, the release, what it did | [published](draft-published-1280.png) | [published](draft-published-1600.png) |
| Discarded | [discarded](draft-discarded-1280.png) | |

![A published draft: one plan waits, 1280 px, synthetic data](draft-published-1280.png)

## Row 2, part B: the lists, one release and apply

The real page components and stylesheet drawn at 1280 px, as PNG reduced to 128 colours, on made-up answers for "orchard":
a release with one plan waiting, one approved and one machine not applied, and the apply page after Apply was pressed
for one machine. **They are not the running console and show no live behaviour**; the header and navigation are left out.

| Page | 1280 px |
| --- | --- |
| Drafts and releases, the open drafts | [lists](lists-1280.png) |
| A release with a plan waiting | [release](release-waiting-1280.png) |
| Apply, after the press | [apply](apply-after-1280.png) |

![A release with one plan waiting, 1280 px, synthetic data](release-waiting-1280.png)

## The running console

The two-node fixture, onboarded with imports, in headless Chrome at 1280 px. The console in this one picture was built
just before the change that puts the state badge beside the cluster's name, so the badge stands under it.

![The cluster page of the two-node fixture, freshly imported](live-fixture-1280.webp)

# Row 3 as built: the plan list and the plan page

Pictures for [ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352), as PNG reduced to 128 colours.
The real page components and stylesheet in headless Chrome at 1280 and 1600 px, on made-up answers for the cluster
"orchard": seven plans with at least one in each group, one plan that waits for approval, and one that ran. **They are not the running
console and show no live behaviour**; the header and navigation are written by hand, without icons, and each picture is
cut at the shell's height. A plan's title is the one the lists and the command line use, so it reads longer than the
design's picture.

| Page | 1280 px | 1600 px |
| --- | --- | --- |
| The plan list, one group of each | [list](plans-list-1280.png) | [list](plans-list-1600.png) |
| A plan that waits for approval | [waiting](plan-waiting-1280.png) | not drawn |
| A plan that ran | [done](plan-done-1280.png) | [done](plan-done-1600.png) |

![The plan list, 1280 px, synthetic data](plans-list-1280.png)

![A plan that ran, 1280 px, synthetic data](plan-done-1280.png)

# The Grants pages (§5.26)

Pictures for [ginsys/bronzeward#1346](https://github.com/ginsys/bronzeward/issues/1346), as PNG reduced to 48 colours.
The running console in headless Chrome at 1280 px, on a disposable server with the fixture issuer and two synthetic
clusters: the browser case `web/e2e/auth/grants.e2e.ts` takes them when `BW_SCREENSHOTS` names a directory. The person
granted has not signed in with a name, so the pages show the subject.

| Page | 1280 px |
| --- | --- |
| The grant form, before the press | [form](grant-new-1280.png) |
| The list | [list](grants-list-1280.png) |
| One grant, with Revoke grant | [grant](grant-1280.png) |

![The grant form on named clusters, 1280 px, synthetic data](grant-new-1280.png)
