# Journey: edit fragments, profiles and assignments in a draft

**You want** to change what a machine's configuration is made of, without sending anything to a
machine. You collect the change in a **draft**, a set of changes to one cluster that stays open
until it is published or discarded. Publishing is [another journey](publication.md), and applying is
[a third](plan-and-approval.md). Other words of the guide are in [the word list](terms.md).

**You need** the `author` role for every write on this page. Reading a draft needs at least one role
(`viewer`, `author`, `publisher`, `warden` or `admin`). An automation token may edit a
draft, but it cannot record a cluster or a machine.

Three kinds of thing make up a machine's configuration, and a name for each helps:

- A **fragment** is a piece of configuration in a **layer**: global, site, cluster, role, workload
  or override.
- A **profile** is a named list of fragments. It stores the exact **revision** of each fragment,
  not the name.
- An **assignment** says what one machine uses: profiles, fragments by layer, or nothing at all.
  It stores names. Because of that, a later save of a fragment or profile named there changes what
  the machine composes.

## Command line

`draft create` starts a draft for a cluster. The three `set` commands write into it, and `draft
show` reads it. Flags are in the [reference](cli-reference.md#fragment-set); this page shows the
shape.

```bash {.bw-run .bw-db}
bronzewardctl draft create --cluster <cluster> --title "worker labels"
bronzewardctl fragment set worker-labels --draft <draft> --layer role --file worker-labels.yaml
bronzewardctl profile set workers --draft <draft> --fragments worker-labels,worker-sysctls
bronzewardctl assignment set <machine> --draft <draft> --profiles workers --fragment cluster=cluster-base
bronzewardctl draft show <draft>
```

Each write answers with what it saved and the draft's revision, for example "Fragment `<name>`
saved in draft `<draft>` as `<revision>` (revision `<number>`); draft revision 4." and "Assignment saved (draft
revision 6)." These sentences are read from the source; this page does not claim that a run
printed them. Three things to know:

1. **A profile pins revisions.** `profile set` takes a fragment name and pins the revision the draft
   holds for it. After you change a fragment, set the profile again to use the new one. The command
   says so: "A profile pins revisions: after changing a fragment, set the profile again to use it."
2. **A fragment's document never goes on the command line.** Give `--file <path>` or `-` for
   standard input; `--declarations <path>` adds the file that declares the document's references.
   `fragment set` runs on Linux only.
3. **`assignment set --none` selects no profile and no fragment.** The machine's configuration is
   then its import base (the configuration read from the machine, see [the word list](terms.md)),
   with one addition: publication may fill the machine's name in as its hostname, by the rules of the
   [compilation specification](../../spec/compilation.md), "Which hostname wins". A release can bind
   a machine only if the machine has an assignment at the revision the release was compiled from; an assignment that selects nothing is enough, and one that
   selects profiles or fragments works as well. Use `--none` only when you want the import base and
   nothing else from the draft.

`draft show` lists the draft's entries and marks which changed against their base. It does not
render any machine's configuration: nothing is rendered until the draft is published.

## Web

Steps:

<!-- bw-web-steps: editing -->

1. Open **Drafts and releases** in the navigation, and the **Create draft** form. Choose the
   **Cluster:**, fill in **Title:** and press the form's **Create draft** button. The form then
   says "Draft" and the draft's name as a link, "created", and its cluster. Press the draft's name
   to open it.
2. In the draft's **Entries** panel press **Open** on an entry's row to edit it, or press **Add fragment**
   in the panel's title bar. The editor opens on a page of its own, with **Back to the draft** at the top.
3. Edit the document in the fragment editor. Where the cluster's Talos version has a schema, it opens
   as fields: a labelled control for each setting the fragment already sets (a text box, a
   whole-number box, a checkbox or a list of allowed values), with Talos's description under it. Press
   **Edit as text** to edit the text itself and **Edit as fields** to come back; what you typed stays
   either way. A list shows as rows, each with **Move up**, **Move down** and **Remove**, and a map as
   rows of key and value with **Remove**; a row that holds a setting is a control like the others. To add
   something, open **Add a row to …** under a list, **Add a key to …** under a map or **Add a setting
   to …** under a document or an object. Choose the **Setting** or type the **Key**, fill in the value
   and press **Add**. A list takes the new row at its end. Where the setting is an object that is not
   there yet, keep choosing down to one value: nothing is written until you give it. A new field the
   console lists as secret, also one a typed key makes so, takes only a **Reference name** with **Add
   this reference**. An empty value, a null, a setting with a choice of types and a new document are
   written in the text editor, and so is a place a mark or a declared embedded document already names.
   **Remove** takes an added row or key away again; there is no button that removes an added setting, so
   use **Revert to base** or the text editor. A setting the schema does not
   describe, a list or a map with a row the form cannot show, and a reference show as they are stored
   under **Other settings**, or as the reference name, and are edited as text. A mark you typed follows
   its row when you move or remove rows. A mark whose row you removed leaves the marks and waits under
   them with **Remove mark**, and one the page cannot place waits with **Keep mark** as well; **Save**
   sends nothing until each is decided. A row that holds a declared embedded document, or sits above
   one, is not moved or removed in the form: its declaration names it by position, so edit the text and
   the declaration. A field the console lists as secret has no value box. To put a reference there, type
   the **Reference name** of a secret this cluster already holds, choose its **Kind**, **Version** and
   **Encoding**, and press **Use this reference**; **Save** sends the reference and its declaration
   together. The form takes no new secret value: write it in the text editor and mark it. **Mark as
   secret** beside a field adds its path to the marks, and the field then shows no value. Above **Save**,
   **Text values not marked as secret** names by path each text value you have not marked, with the same
   button; numbers and yes or no values are not in it. The list of secret fields does not find every
   secret: mark any other value that is one. A shared fragment holds no secret, so it offers neither
   button. Where there is no schema or no list of secret fields, or the text does not parse, the text
   shows with one sentence that says why.
   Where **Save** is refused and names a reference or a place in the text, **Go to field** under the refusal moves to
   that field, or to its row under **Other settings**, and opens the text with the place selected where the fields have
   none. After a change to the text since that **Save**, a refusal that names a place moves nothing in the fields and
   asks you to **Save** again.
   Press **Save** (needs `author`). **Revert to base**
   restores the base text of the entry, and **Remove** records a proposed removal of the entry in
   the draft. The entry stays in the draft, and publishing the draft clears the entry's current
   revision, while a release that used it still names it.
4. For a profile, build its list: **Add to profile** adds a fragment, and each row has buttons to
   move it up or down or remove it. The same buttons work from the keyboard. The list is not saved
   until you press **Save** (needs `author`).
5. For an assignment, the list of profile names and each layer's list of fragment names work the
   same way, and also need **Save** before you switch entries or go on. The machine is the entry's
   name.
6. Press **Show composition and references** to read the order in which the lists compose and, for
   each fragment, each reference with its declared kind and version and whether it is declared, carried
   and not declared, or declared and not in the document. It shows no document and no secret value.
7. Press **Back to the draft**, then the draft's **Publish** step. **Discard draft**, alone in the last panel of that
   page, drops the whole draft. One press sends it.

## The refusal you will meet: the draft changed

Another author, or you in another window, changed the draft after you read it. The client then saves
nothing and says so. This protects the other change from being overwritten without being seen.

- **Command line:** "The draft changed since you last read it (you saw revision N, it is now
  revision M). Nothing was saved. Review the change before writing again:" followed by a `draft
  show` command to run. The client never re-reads the draft and repeats your write for you.
- **Web:** for a discard, "Not discarded: someone changed this draft since this page read it." with
  a **Show their change** button. If the editor holds unsaved text, it says "Not read: the fragment
  editor holds unsaved text. Save it or switch entries first." Save your text, or leave the entry,
  and then read their change.

After reading, repeat the write if it is still right.

The command line sends the draft's version (its ETag, see [the word list](terms.md)) from the last `draft show` or write of that
draft, or the one you give with `--if-match`. That is why a draft someone else changed is refused. A
write whose outcome is unknown (the answer never came) is repeated with the flags the client prints in
its outcome-unknown block, `--if-match` included. The [reference](cli-reference.md#fragment-set)
lists them.

## What this page does not establish

- A saved entry is a change to a draft. It is not published, not planned and not applied. No machine
  has received anything.
- A profile that saved shows its pins; it does not show that the fragments it names still say what
  you read.
- "Saved" does not show that the configuration is valid for a machine. That shows when the draft is
  published and a machine's configuration is rendered.

This page has no screenshot: an editor page shows configuration text, and no screenshot of one is
kept in this documentation.

To use one fragment in several clusters, see [sharing a fragment between clusters](shared-fragments.md).

Next: [import a machine's configuration under review](protected-import.md), or, when the draft is
finished, [publish it](publication.md).
