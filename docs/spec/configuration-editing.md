# Editing and showing configuration in the web console: structured forms and a parsed display

**Status: accepted by the owner on option A, on 28 November 2026 at 10:49 CET** (answer on the status
page; [section 8](#8-decisions-and-questions)). It answers
[ginsys/bronzeward#1234](https://github.com/ginsys/bronzeward/issues/1234). It specifies no code and
changes no page. Issues for the build items are filed after this document merges.

It changes the web console only. The API, the stored documents, the compiler and the command-line
client stay as they are. Where this specification differs from an earlier accepted text,
[section 2](#2-what-this-changes-in-the-accepted-text) says so.

## 1. What a person meets today

The facts below were read in the web client and the specifications at `origin/main`, commit `0d5375d7`.

- **A fragment is one free-text box.** The fragment editor shows a layer list, a `Document` text area
  of 16 rows, and a `Marks` text area of 3 rows (`web/src/drafts.tsx`, the fragment pane). The text is
  YAML. Save sends the layer, the document, the marks and the declarations in one write. Beside the
  boxes the editor shows two structured tables that already exist: the references in the document
  (kind, version, encoding, state) and the embedded documents (path and format).
- **A profile is not a text box.** A profile is an ordered list of pinned fragment revisions. The
  profile editor already shows it as a list of fragment names with *Move up*, *Move down*, *Remove* and an
  *Add* list (`web/src/composition.tsx`). An assignment is a list of selections in the same way.
  The owner's test words, "just a text box", describe the fragment only. This specification changes
  neither list.
- **An imported configuration is a read-only text area.** *Show imported configuration* reads the stored
  document on request and shows it in a read-only text area of 24 rows, under a notice that it is a
  protected document that can hold a secret nobody has recognised yet (`web/src/claim.tsx`). The page keeps
  it in memory only and drops it when the person leaves. For a Talos template it is the whole raw text,
  with every commented example.
- **Parsing exists only in small parts.** The page already parses documents with the `yaml` package in
  two places: to find the place a refusal points at, and to list the string values of a review as
  candidates to mark as secret (`web/src/position.ts`, `web/src/marks.tsx`). Nothing shows a document as
  fields.
- **A refusal points into the text.** A refused save names a reference, a mark position or a path, and the
  editor selects that spot in the text area. A form must keep this: see [section 4](#4-the-editing-model).

**What the owner said.** In a hands-on test on 27 November 2026 the owner wrote that "Add fragment" and
"Add profile" are "just a text box fo json, no forms", that the imported configuration shows "not parsed
forms", and "better forms and displaying of structured config, not just json boxes". On 28 November 2026
the owner said how to read those words: "My message, how you quote it was not a request for the design,
but was a statement about how it is now, meaning that is wrong." So they describe the console as it is
today, and say that it is wrong. The code bears this out for the fragment editor and for the imported
configuration. For "Add profile" it shows a list of pinned fragments, not a text box (above), and this
specification does not change that list. The words are the first usability measurement of the editor, and
the measurement that the accepted choice in section 2 said was missing.

## 2. What this changes in the accepted text

[Operator experience](operator-experience.md#12-alternatives-and-recommendations), choice C3, reads:
"Native YAML for documents and structured controls for metadata only", because "a schema form would be a
second model to keep in step with every Talos version". Its status is "accepted; usability unmeasured".
Section 6 of the same document repeats it.

The owner decided to amend C3 on 28 November 2026 at 10:49 CET ([section 8](#8-decisions-and-questions)).
The same change adds the amendment, with its date and the owner's words, to the status of C3 and to that
sentence of section 6. What C3 recorded stays as it was written. Build item 7 brings the rest of the
document in line once the forms exist.

Three accepted rules bound this specification and stay as they are:

- The configuration of a machine is native Talos configuration, and "platform metadata selects and orders
  fragments but does not redefine Talos fields" ([design §6.1](../design/Talos_Configuration_and_Machine_Management_Design.md#61-canonical-model)).
- The design lists "No proprietary Talos replacement schema": Bronzeward does not rebuild every Talos option
  behind its own model ([design §1.3](../design/Talos_Configuration_and_Machine_Management_Design.md#13-explicit-non-goals)).
- Original sanitized text keeps the editing form; the parsed form supports diffs and queries
  ([design §7.2](../design/Talos_Configuration_and_Machine_Management_Design.md#72-relational-revision-model-and-backend-contract)).

## 3. Where the structure comes from

**The Talos configuration schema, for the Talos version of the cluster being edited.**

- Talos publishes a JSON Schema of its configuration. In the pinned module
  `github.com/siderolabs/talos/pkg/machinery` at v1.14.7 it is the file `config/schemas/config.schema.json`.
  Read from the module archive on 28 November 2026: 483,234 bytes, JSON Schema draft 2020-12, 167 type
  definitions, 89 document kinds in its top-level choice, 896 descriptions and 205 lists of allowed values.
  The module generates it from its own types (a `go:generate` line in `config/config.go`) and ships it in
  the module archive. Only one of the module's tests embeds it, so the compiler does not carry it as a
  run-time asset: the web build carries a committed copy of the file (below). The same file is in the upstream
  repository at the tag v1.14.7, and the two have the same SHA-256 digest. That digest is also the one at
  v1.14.5, where the counts above were read, so they hold at v1.14.7.
- **Which version.** The version in use is the cluster's contract, for example `v1.14`. The cluster record
  holds it and the compiler pins it to the running minor of the nodes
  ([compilation §10.2](compilation.md#102-pinning-and-refusals)). The list of supported contracts holds
  v1.14 and v1.15. Only a contract on that list has a schema in the web build.
- **How it reaches the page.** The content policy allows no third-party fetch
  ([client contracts §10.2](client-contracts.md#102-script-and-content-policy)). So the schema is a build
  asset of the web console, one per supported contract, copied from a Talos module of that contract's
  minor. The page never reads the Talos documentation site. Build item 1 made it a committed copy of
  the module's file (`mise run web-schema`). A test in the compiler's package keeps the files equal to
  the supported contracts, and a file equal to the pinned module's where the two have the same minor.
  Where the pinned module is newer than a supported contract, that contract's committed file stays as
  generated: the form reads it, while the compiler and renderer use the newer module.
- **Secrets: the schema does not say which fields hold a secret, and the module holds no list that does.**
  *Correction of 28 November 2026, not a new decision.* The first text of this specification said the
  compiler takes the secret fields from a `RedactSecrets` field list of the module, and that the build
  asset would carry that list too. The module holds no such list. `RedactSecrets` is code, written by hand
  for each document kind, and the compiler finds the secret leaves of one document by encoding it with and
  without redaction (`internal/compile/render.go`, `schemaLeaves`; `compilation.md` section 2.4 names
  what that identification does not promise). So the schema asset carries
  no secret flag. **How the form learns which fields are secret: decided, built as item 5a.** Serge's
  decision of 28 November 2026, 15:15 CET, typed in the comms session (decision `BW-1271-secret-field-list-2`):
  "Option A, plus a short hand-kept addendum of the known gaps + allow a user to mark certain fields
  himself". Three parts:
  1. **A generated list** (built, item 5a). A Go generator on the same machinery pin as the compiler fills
     every document kind of the contract's schema with sentinel values, encodes the document with and
     without `RedactSecrets`, and keeps the leaves that differ. It reads the leaves through the compiler's own
     function (`schemaLeaves`), so form and compiler share one source. The result is a committed file per
     contract with a schema asset, `web/src/talos-secret-fields/<contract>.json`, made by
     `mise run web-secret-fields`. It is keyed by the schema definition name that placing a document returns
     (`network.WireguardConfigV1Alpha1`, `v1alpha1.Config`). A path is relative to the document; `*` stands for
     one list row or one map key (`/peers/*/presharedKey`), because the form's address of a field holds names,
     list indexes and map keys as plain tokens. A listed path covers itself and **every path below it**. A map
     key that is literally `*` also matches. A match that is too wide only shows a reference control where a value
     box could have been, which is the safe direction.
  2. **A hand-kept addendum** (built, item 5a): `<contract>.addendum.json`, a short table of the known gaps of
     the generated list, each row with the kind, the path and the reason. Most rows are the classes Talos does
     not mark ([compilation §2.4](compilation.md#24-what-identification-does-not-promise)), where the schema
     describes them: a file's content, an inline manifest, a registry user name, an annotation and a header of an
     external manifest's download. Two rows are secrets Talos does mark and the generator cannot reach: the etcd
     encryption document (`k8s.KubeEtcdEncryptionConfigV1Alpha1`) redacts every key named `secret`, at any depth,
     inside its free-form `config`, so the row names the whole `/config`; and the SideroLink document redacts the
     join token inside its `apiUrl`, so the row names the whole URL. A manifest URL (`KubeExternalManifestConfig`,
     `cluster.externalCloudProvider.manifests`) can carry a credential too and has no row: it is almost always a
     public address, and a row would take the plain box from every one. An environment variable's value has none
     either. A row changes the form only: the review and the diff hide what Talos redacts and what is marked, not
     what this list names; the diff may also hide an older value beside a redacted one
     ([limits](../operator/limits.md)). A field the schema does not describe is never a
     form field (it shows under *Other settings*), so it needs no row. A test fails when a row names a kind or a
     path the schema lacks. The table of v1.15 has two rows more, for the cloud-init `metaData` and `networkConfig`
     of a virtual machine document.
  3. **A pre-save list of the other text values, and the person's own marking** (built, item 5b). Directly
     above *Save*, in the form and in the text editor, the page lists every string value of the held text that
     is not empty, not a reference and that no mark takes in whole, not only the values changed in this edit. A string that
     only marks for a document embedded in it take in is listed too, and said to be marked in part: its other parts are
     stored as written; it offers no button, and the marks box is the route. A value
     with a local tag is not listed either: the server refuses such a tag, so no save stores it. A row is the
     value's path, never the value, with *Mark as secret*; a listed secret field that still holds a plain value
     is flagged. The `apiVersion`, `kind` and `version` that name a document are left out, because a mark on one
     refuses the input. Every such value is listed, with no cap. The list takes no press of its own: *Save* is
     the one press, under a sentence that says what it stores. A number or a yes-or-no value is never listed,
     and a value under a key that holds a line break or `|` is counted, not listed. A text that does not parse
     says that its values cannot be listed.

  **What the files promise.** Each kind of the generated file has a status. `complete` means every field of
  the typed document that has a YAML name was set, and nothing more: it never means that every secret was
  found. `partial` lists the fields the fill could not set. `unfilled` is a kind that could not be loaded, with
  the reason. For contract v1.14, generated with machinery v1.15.0, of the 89 kinds in the schema: 73 are complete, 15
  are partial and 1 is unfilled; 17 kinds hold secret fields (40 paths). For contract v1.15, of the 106 kinds in the
  schema: 89 are complete, 16 are partial and 1 is unfilled; 21 kinds hold secret fields (45 paths). Every partial kind misses only fields of
  free-form interface type, such as a Kubernetes resource list or an audit policy body. **A document's own
  redaction can reach inside such a field**, and the generated list does not show it. So a test finds every kind
  that redacts and has a field the generator did not set, and fails unless a table in the test records what a
  person read in that kind's redaction and the addendum names each path it reaches. In machinery v1.15.0 four
  kinds are on that table: the legacy document, the authorizer and the credential provider documents, whose
  redaction touches typed fields only, and the etcd encryption document above. The table does not notice a changed redaction in a kind already on it, and a
  redaction that acts only on some values is seen only if the generator's sentinel meets its condition.
  The unfilled kind is `network.KubespanEndpointsConfigV1Alpha1`: the schema
  lists it and the module does not register it, so it cannot load. The generator was tried on the
  machinery's own documents, not on real configurations, and nothing measures how many fields it marks that
  hold no secret. The generated paths of the legacy document include some the module's schema does not
  describe (for example `/cluster/secret`); the form never meets those, because the schema cannot place them.
  The same holds for three paths that machinery v1.15.0 adds, fields that contract v1.14 does not have: an
  authorizer's kubeconfig, a credential provider's file content and a BGP neighbor's password. The list of v1.15 holds
  them, as it holds the key of an etcd CA document.
  **No option promises that every secret is found:** a secret that Talos does not mark, the addendum does not
  name and nobody marks is stored as a plain value, exactly as in today's text box. A test in
  `internal/compile/secretgen` fails when the committed file differs from a fresh generation, when a contract
  with a schema asset has no list (it is named, never skipped), and when an addendum row does not resolve in
  the schema. A contract older than the pinned minor is regenerated from its committed schema asset, so its list
  follows what the pinned module redacts, which is what the server extracts.
  **A contract with no list**, or a list file that cannot be read when the page loads it: the editing form shows
  the text editor and its sentence for that contract, never a value box.
  The parsed display of [section 5](#5-showing-an-imported-configuration-as-fields) needs no list: a secret in
  stored text is already a `!bwref` reference and shows as its name.
- **When the version is not known** (no contract, a contract not on the list, a missing asset, a
  document the schema cannot place): the page shows the text editor and one sentence that says why there
  is no form. It never guesses a nearby version, because a field can move between minors
  ([compilation §10.2](compilation.md#102-pinning-and-refusals), "a fragment revision records no contract").
- **A fragment revision records no contract.** The stored revision has a layer, text and declarations, and
  nothing else. The form uses the contract of the draft's cluster when the person edits. A shared fragment
  is edited inside a draft of one cluster, so that cluster's contract applies
  ([persistence and API §3.1.1](persistence-api.md#311-shared-fragments-and-profiles-the-library-scope)).
  The editor says that other clusters that adopt the fragment may run another version. This was decided
  from those rules, not left open.

## 4. The editing model

**The stored document stays the authority. The form is a view that reads and writes it.**

1. **Read.** The page parses the stored text with the `yaml` package into a document tree that records
   where each node sits in the text. A fragment is a stream of documents: each document is matched to
   a Talos document kind by its `apiVersion` and `kind`, which the schema gives as lists of allowed
   values. A document with neither `apiVersion` nor `kind` is read as the legacy `v1alpha1` document, whether
   or not it has a `version` key: a fragment is a partial patch, and the API accepts and saves one such as
   `machine:` with a `token` under it and no `version` key. The form shows it with the legacy schema and
   never adds a discriminator to its stored text.
2. **Show.** Each matched document shows as grouped fields: a heading per object, a labelled control per
   field, the schema's description as help text, a list of allowed values as a choice list, a list as rows
   with *Move up*, *Move down* and *Remove*, a map as rows of key and value. Fields the fragment does not
   set are not shown as set; a fragment is a partial patch, so a missing "required" field of a document the text holds is never an
   error. A document the form writes new is the one case that asks for its required fields (item 11).
3. **Write.** A form edit replaces the text of the node it addresses, at the place the parser recorded, or
   inserts the lines of a new key or row beside its siblings. It never writes the whole tree back, because
   printing a tree can re-indent, re-quote or re-fold text nobody touched. So the bytes outside the edit are
   unchanged by construction, and the tests of item 6 prove it. A case that cannot be written this way
   is shown as *Other settings* and is edited as text. Save sends the edited text through the existing
   write. The form sends no new request and adds no field to the body. Whether the parser's recorded
   positions are enough for every field kind was measured in build item 3, not assumed here: for the single
   field kinds it is ([section 10](#10-build-items), item 3).
   **Adds, as built (item 4b).** Under a document, an object, a list or a map the form can add one thing at a time: a setting
   the schema describes and the text does not hold (picked by name, with its description), a row at the end of a list, or a
   key and its value in a map. An object, map or list that is absent is only the way to a value: the person picks down to
   one value or reference, and one press writes the whole new lines, so no empty or placeholder node reaches the text. The
   lines go after the last row of a block collection, at its column and with its line ends, or behind the last item of a
   flow one. An empty `[]` or `{}` that ends its key's line is opened into block lines; any other is filled where it
   stands. Whether the new value is secret is decided from its whole new path, a typed map key included, before any value
   box shows (item 7): a listed path takes the name of a secret only, with its declaration in the same write, and nothing
   below it is offered. A key is written as a string, quoted where YAML would read it as a number, a yes or no or a null.
   Not added in the form: a null value or anything under one, a value the schema gives a choice of types, an object with
   no described settings, anything in a map that holds a merge key or a `$patch` directive or in a flow collection with a
   comment, a key or value with `#` into a collection that stays flow (*Remove* leaves such a collection to the text),
   `version`, `apiVersion`, `kind` or another one-value setting, an empty text value, a key that is empty, begins
   or ends with a space, holds a line break, another control character or `|`, or is `<<`, `$patch` or already there. A
   new document is not an add of this kind: item 11 writes one. An add is also refused where a typed mark or a declaration of an embedded document already names the
   new node or something under it, because the new text would take that name. A list takes its row at the end, so an add
   renumbers no row.
4. **What the form cannot show** stays in the text and shows as an *Other settings* row with the raw lines:
   a key that is not in the schema, a choice the form cannot resolve, a `$patch` directive, an anchor or
   alias, a tag other than the reference tag, a comment, an embedded document, a value of another type than
   the schema says. The row is read-only in the form and editable in the text fallback. The form never drops,
   reorders or rewrites it.
5. **The text editor stays.** Every fragment can be opened as text, for what the form cannot hold and for a
   person who prefers it. Switching keeps the unsaved edit: the text and the form read one held document.
   The conflict view (*Their text* beside *Your text*) and *Revert to base* stay text.
6. **Round trip.** A form edit followed by Save must not drop, reorder or rewrite anything the person did not
   touch. The build checks this with tests, never by eye:
   - Open and Save with no edit sends the stored text byte for byte, on every fixture and on the Talos
     templates of each document kind.
   - One edit per field kind (text, number, yes or no, choice, list row, map row, reference) changes only the
     lines of that node. The test compares the text before and after.
   - An edit and its undo return the original bytes.
   - A fragment with no `version`, `apiVersion` or `kind` key, such as a partial `machine:` patch, opens
     with the legacy schema and is saved with no key added.
   - A mark set on a row still names that row after the row is moved, and after a row above it is removed.
     A mark on a removed row blocks Save.
   - A document that the parser reads with an error keeps the text editor and nothing is written.
   Fixtures hold synthetic values only
   ([client contracts §11.5](client-contracts.md#115-test-artifacts)).
7. **Secrets** (built, item 5b). A field the form knows to be secret shows no value box. It knows from the generated list and
   the hand-kept addendum of [section 3](#3-where-the-structure-comes-from) (built as item 5a, read by
   `web/src/talos-secret-fields.ts`), and from nothing else. When a contract has no list, or its file cannot be
   read, the form shows the text editor and its sentence for that contract, never a value box. It shows a reference control: the person
   types the reference name and declares it (kind, version, encoding), as the references table does
   today. The page writes the tag `!bwref <name>` and the declaration together, in one save. The
   name grammar is the one of [compilation §5.1](compilation.md#51-syntax).
   **As built.** The reference name must be one the draft's cluster already holds with that kind and version: the
   server refuses any other (`unknown-reference`), and the form has no way to enter a new secret value, which a
   person writes in the text editor and marks. One button writes the reference and its declaration to the held
   text, and drops the declaration of the name the field held before where nothing else uses it; *Save* sends
   both. The control writes where the field's value is a scalar on one line with no anchor and no other tag; any
   other field is edited as text. A listed field that stores a plain value says so and does not show it. A
   shared fragment holds no secret, so it gets neither the control nor *Mark as secret*. An *Other settings* row
   that is, or holds, a listed or marked value prints no line. A document of a kind whose list is `partial` says
   that the list does not cover every field; a kind that is `unfilled`, or that the list does not know, shows no
   field and no line, only that there is no list for it. The fields show only once the schema and the list are
   both loaded. The text editor, the conflict view, an imported configuration and a document the schema cannot
   place still show stored text as it is. A field the form does not
   know to be secret, but typed with a secret, still goes through marks and extraction as today, and the form
   says that an unmarked value outside what it knows carries no promise of detection
   ([compilation §2.4](compilation.md#24-what-identification-does-not-promise)). Every example, placeholder and
   fixture of the form holds a reference where a secret belongs, never a value.
8. **Go to the problem** (built, item 6). A refusal that names a reference, a mark position or a path moves focus to the
   matching field, or to the *Other settings* row, or to the text when the field has no form. It uses the
   same positions as today.
   **As built.** In the form, one press of *Go to field* moves the focus to what shows the place: a field's control, a
   secret field's reference name box (the field itself where it takes none, still with no value), also for a place
   under that field, a list, a map, a group or a document, or the *Other settings* row that is or holds the place. A
   path into an embedded document goes to the field that holds it. Of several paths the first counts, and of several
   uses of a reference the one the text view
   selects: the first use in the text itself, before any in an embedded document. A reference that no secret field
   holds gets the focus on its row. Where the form has no place (a path that names no node or has `<redacted>` for a
   key, a reference under a key that is a list or a map or that is spelled like another key beside it, a name or a
   line number instead of a path, an empty list, a refusal that names none of the three) the text opens and the place
   is selected as before. A path is a position in the text that was sent: where the text changed
   since, the form moves nothing and says that the page cannot tell which field the refusal means, and to save again.
   A reference is a name, so it goes to its first use in the text now held. A mark position goes to its line
   of the marks box, and the text view selects its places as before. A fragment's Save as the server answers it now
   names no mark position: a mark refusal names one only for a mark added to a paused ingestion
   ([compilation §3.6](compilation.md#36-operator-review)). The page adds no path, key or reference name to the markup
   for this.
9. **Marks** (built, item 5b). A form field offers *Mark as secret*, which adds the field's path to the marks list. The marks
   box stays as the typed route. **As built:** each single field and row offers it; a reference, a one-value
   setting, a list (the server refuses a mark on a sequence), a whole map and an object do not, and the marks
   box is the route for a map. A field a mark takes in, typed or chosen, shows no value box and no value; the
   line removed from the marks box brings it back.
10. **Marks follow their nodes.** A mark is a position, `doc[n]` and a path, read against the text as sent
    ([compilation §2.2](compilation.md#22-addressing)). A form edit that moves, inserts or removes a row, or a
    document, changes positions. So before Save the page re-addresses each typed or chosen mark to the node
    it was set on. A mark whose node was removed, or that the page cannot re-address with certainty, leaves the
    marks and is shown as needing the person's confirmation, and Save is refused until each is confirmed or
    removed. **The two cases are not offered the same choice.** A mark on a removed node offers *Remove mark* only:
    the path would now name the row that moved into its place, or nothing, so keeping it could mark another
    node. *Keep mark* is offered only for a mark the page cannot place with certainty (a path under an edited
    list whose index is not a plain number, such as `01` or `-`), where the person's own typing is the evidence.
    The page never sends a mark that now points at another node, because the intended secret would then stay
    unmarked. A mark that no edit of the form can move (another list, another document, the list itself, or text
    that names no document) is left as typed.

11. **A new document** (built, item 8; [ginsys/bronzeward#1359](https://github.com/ginsys/bronzeward/issues/1359)). A new
    fragment starts as a form: where the held text holds no document, the editor offers the kinds of document of the draft
    cluster's contract in place of the text box, and *Edit as text* stays one press away. Where it holds one, the same
    choice sits behind *Add another document* under the fields. The text of the document is never typed first.
    - **The kinds** are every document kind of the schema's top-level choice (89 for v1.14 and, without
      `InlineDataVolumeConfig`, 105 for v1.15, so the list is tested against the schema), by name and the first line of its description, in the schema's order within a group, with a search over both.
      The server takes no `InlineDataVolumeConfig`
      ([compilation §2.3](compilation.md#23-pipeline), step 2), so it is not offered. The legacy `v1alpha1` document is one of them, named *v1alpha1 configuration*. The schema writes some line breaks of a
      description as the two characters backslash and `n`; the form reads them as line breaks, for these lines and for field
      help alike.
    - **The groups** ([ginsys/bronzeward#1543](https://github.com/ginsys/bronzeward/issues/1543)) put the kinds under
      headings, so a person who knows what they want to set finds it without reading 89 names. A kind stands in the group of
      the Talos package the schema names it in (the part of its definition name before the dot), so no kind is placed by hand:
      *Network* (`network`), *Kubernetes* (`k8s`), *etcd* (`etcd`), *Disks and volumes* (`block`, `storage`), *System and
      runtime* (`runtime`, `hardware`, `extensions`, `security`, `container`), *Virtual machines* (`hypervisor`), *Images and registries* (`cri`), *Discovery and SideroLink*
      (`cluster`, `siderolink`) and *The whole configuration, old form* (`v1alpha1`). A package no group names stands under
      *Other kinds*, so a later Talos version's new package is listed and never lost; the tests of v1.14 and v1.15 assert that
      none stands there. A search hides a group with no match.
    - **The marks** ([ginsys/bronzeward#1543](https://github.com/ginsys/bronzeward/issues/1543)). A kind that a machine of
      the draft's cluster already sets carries *already set*, read from `GET /clusters/{id}/document-kinds`
      ([persistence API, section 3.2.5](persistence-api.md#325-the-document-kinds-a-clusters-machines-set), API revision 48): the
      kinds of the documents in the machines' import bases, and the legacy document for *v1alpha1 configuration*. One line
      above the groups, shown where at least one kind of the contract is marked and kept while a search hides the marked
      ones, says so, and that a kind with no mark may still be set, for example by a fragment. The mark hides and disables nothing. A shared fragment made for another Talos version shows the
      same marks, which are about the draft's cluster. While the read is out nothing is added. Where it fails, nothing is
      marked and one line says the marks could not be read, so a missing mark is never read as "no machine sets this kind".
      A server below revision 48 is not asked, and the list stands without marks.
    - **The words of the form** say, in the fragment form and before the first control that depends on them, what a person
      cannot tell from the names. They stand in the console's word list (`words.ts`) and state only what the specifications
      already say. *Who gets a fragment:* a machine gets a fragment only when its assignment selects it, by name or through a
      profile, and saving a fragment sends it to no machine (persistence API, section 3.1); the form never says a fragment
      targets machines. *What the layer does:* the layer is the fragment's place in the merge order, global first and override
      last, a later layer taking precedence; a machine can select the fragment only in its own layer, and once it is published
      its name keeps that layer. A line under the layer says what the chosen layer is for: *cluster* for settings every machine
      of the cluster takes, *role* for the control planes or the workers, *override* for one machine's own settings, and one
      line each for *global*, *site* and *workload*. These are conventions of use, which nothing enforces: reach is decided by
      the assignments alone; the line for *override* says only that the layer is merged last, because two fragments of one
      layer are ordered by position and the later one wins.
    - **The contract** of a cluster's own fragment is the draft cluster's, as section 3 decided, and its revision records
      none. A shared fragment whose revision records a version is read with that one, and its editor says so. The editor
      says which Talos version the kinds are from. In a draft no control chooses a contract; New fragment in the library
      asks for the Talos version and no cluster ([operator experience](operator-experience.md)).
    - **One press writes the document**: its `apiVersion` and `kind` (never typed, never edited afterwards, as in item 3)
      and every field the kind requires, in the schema's order, each with the control an add of item 3 would give it (a value, a
      first list row, a first key of a map, a reference where the list names a secret). The press takes the fields as they stand:
      no field has a step of its own, and what is typed or chosen at that moment is what is written. A required field that is
      empty, or that holds something that cannot be written (a number that is not whole, a reference that is no name or has a declared version below 1, a value with a line or paragraph separator), is named
      with its field (the legacy document's first setting by the setting's own name, for example `extraTags`) and nothing is
      written, so no empty or placeholder node reaches the text. A number field that holds such a separator is named as holding
      a separator, not as not whole. A declared version below 1 is also refused after the press: *Save* sends nothing while the
      references table holds a declaration with one, and names the reference. This is the one place the form asks for
      required fields: a document the text holds keeps item 2. The legacy document requires none and starts from one setting
      the person picks, since a document holds at least one line.
    - **The text before is never reprinted.** The document follows the text as it stands, after a `---` line and with the
      text's own line ends; a text with no document yet (empty, or only comments) takes it with no separator. The write is
      refused unless the result parses to the old documents and one more, and the references it uses are declared in the same
      held state, so one *Save* sends both.
    - **A kind the form cannot write** stays in the list and says why in one sentence, then leaves the text to the person, with
      one press that opens the text editor: a required field with no way to add it (an object with no described settings), a
      required object or rows of objects that have required settings of their own (the one-setting control cannot collect
      them, so the form would write the object half done), a kind the secret list cannot read (an `unfilled` kind, which the
      list names), or, in a shared fragment, a required field that is or holds a secret, since a shared fragment holds none.
    - **What the press writes is checked against what was asked**: the new document must read, value types included, as the
      pairs given (an older YAML directive can read `yes` as a boolean), the text before it must read as it did, a mark or a
      declaration of an embedded document that already names the place the document takes refuses the add, and a declaration
      the references table already holds is never replaced by the one a field was set with.
    - **A contract with no schema in the build**, a cluster with no recorded contract, an unreadable secret list and a text
      that does not parse show the text editor and its sentence, as item 7 says, and no chooser.

**Profiles and assignments do not change.** They hold no Talos document: a profile pins fragment revisions
and an assignment selects names and layers. The pin list is already a list of named rows with keyboard moves,
and a Talos schema says nothing about it. A later change may show what each pinned fragment contains; that is
a use of the parsed display of section 5 and is not part of this specification.

## 5. Showing an imported configuration as fields

- *Show imported configuration* keeps its rules: read on request, held in page memory only, dropped on
  leaving, on `pagehide` and on sign-out, no copy, download or print, the protected-document notice above it
  ([client contracts §11.4](client-contracts.md#114-web-review-and-document-input)). The parsed view is a second
  way to show the text the server already returns. It adds no route.
- The default view is the parsed fields, read-only, grouped as in section 4. Talos's commented examples are
  comments, so the default view hides them. A switch, *Show raw text*, shows the whole stored text as today,
  comments included.
- A field the schema does not know, or the view cannot place, shows under *Other settings* with its raw lines,
  as in the editor.
- A value already stored as a reference (the `!bwref` tag) shows as the reference name, never as a value, and
  the display needs no list of secret fields to do so (correction of 28 November 2026: an earlier text of
  this bullet named a list of secret fields, which the module does not hold, see
  [section 3](#3-where-the-structure-comes-from)). A value that nobody marked can still be in the stored text
  ([operator experience §9](operator-experience.md#9-secret-handling-in-the-clients)); the notice stays, and the
  parsed view makes no claim that it is clear of one.
- **The redacted configuration of a release** is shown the same way, read-only, on the release's rendered review and on a
  machine's page ("Configuration it would receive", the Desired release's review of that machine)
  ([console pages §2.4 and §5.12](../design/console-pages.md)). It adds no route: the text is the review's own
  `configuration`. Each redaction token
  ([compilation §8.3](compilation.md#83-redaction)) is a badge that says what it is, wherever the view puts it (a value, a
  mapping key, a list row or a raw line of Other settings), so no secret is drawn as text; the fields carry no help text;
  the text is one press away (Fields and Text), as served. The parser reads that text unchanged: every token stays in the
  view, and a token in a string field gives the fields and Other settings rows of the text with plain values, while a
  token in a field the schema types otherwise or lists values for (such as `machine.type`) moves that key to Other
  settings, shown as stored. The limits are those of this view: the schema is that of the
  cluster's current contract, so a release rendered under another one shows some fields under Other settings or as the
  text, and the contract's schema describes few keys of a document
  ([ginsys/bronzeward#1387](https://github.com/ginsys/bronzeward/issues/1387)). Nothing is dropped either way. The view
  names no fragment for a field: the server does not say which set it
  ([client contracts §14, L1](client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement)).
- The fragment revision pages are outside this specification. Their accepted display (the text in a `pre`, with its
  notice, [operator experience §12](operator-experience.md#12-alternatives-and-recommendations), choice C8)
  stays as it is; a parsed view there would amend that choice, and the owner can ask for it later.
- This specification does not touch which text gives a setting. That read is
  [persistence and API §3.1.2](persistence-api.md#312-reading-a-configuration-by-place), built;
  its page can use the same tree later. It replaces the draft render of
  [ginsys/bronzeward#336](https://github.com/ginsys/bronzeward/issues/336). This specification decides nothing about it, nor about the assisted proposals of
  [ginsys/bronzeward#919](https://github.com/ginsys/bronzeward/issues/919).

## 6. Where a form sits in the console layout

This section uses the blocks of the [console layout design](../design/console-layout.md)
([ginsys/bronzeward#1235](https://github.com/ginsys/bronzeward/issues/1235)). That design is itself a
proposal the owner has not accepted. The project works with that design's recommendations for now, and the
owner can reverse them. This section follows the blocks as the design proposes them, and follows any change
the owner makes to one. It redesigns nothing in the layout: it only says where the parts of this specification go.

- **The editor is a panel on the entry's own page.** The layout design opens an entry's editor in its own panel
  and leaves the fields to this specification (layout design, sections 2.2 and 3.1). Since
  ginsys/bronzeward#1542 that panel is the body of the entry's own page, under "Back to the draft", and no longer
  sits under the Entries panel. The form's groups from section 4 are the content of that panel, in one column.
- **The panel band** holds the panel's title (the fragment's name) and an *Edit as text* button, secondary.
  In text mode the same button reads *Edit as fields*. The layer list sits at the top of the panel body, under the
  sentence on who gets a fragment, and above
  the sentence on what the layer does and the line for the chosen layer (section 4, item 11).
- **The primary action.** *Publish this draft* is not on this page: press **Back to the draft**, then the draft's
  **Publish** step. *Save*, *Revert to base* and *Remove* stand together in one row at the end of the panel body,
  drawn as the console's ordinary buttons; *Remove* shows only for an entry the draft already holds. The one-sentence
  confirmation pattern with a destructive button in a panel of its own is the layout design's for *Discard this draft*,
  which sits on the draft's Publish step, not on the entry's page.
- **The free-text fallback.** The *Other settings* group is the last group of the panel, under the fields. The
  text editor opens in the same panel in place of the fields, with the references table and the embedded
  documents table below it, as today. Nothing opens in a second place, and the page does not need a second column.
- **An imported configuration** stays on its page in the *Protected document* panel, opened on request by the
  one *Open* button of the draft page. The protected-document notice shows once, above the content. The parsed
  fields replace the text area as the default view, and *Show raw text* is a secondary button in the panel
  band.
- **Text width.** A field's help text, and every sentence the form adds, is at most 72 characters wide as the
  layout design requires. The fields themselves can be wider. A text area for the fallback keeps its width.
- **Order.** Tab order is the markup order: the panel band, the layer, the groups in document order, *Other
  settings*, then the actions.
- **No panel is kept for the rendered configuration.** What a draft would give each machine, before anything is
  saved, is planned in [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731).

One point the layout design may want to settle: it says a panel with a form has "the form's one action", and
that the page has one filled button. This specification reads both together, so the form's action is outlined.

## 7. Keyboard and labels

[ginsys/bronzeward#447](https://github.com/ginsys/bronzeward/issues/447) covers the screen-reader passes. The
form keeps these rules, and each build item below keeps them:

- Every control has a visible label that is its programmatic name. A placeholder is never the label.
- A field's help text is tied to its control. Group headings are real headings, in order.
- Tab order follows document order. A list row's *Move up*, *Move down* and *Remove* are buttons with the row
  named in their label; after a move, focus stays on the moved row.
- An error is shown beside its field and in the page's one status line, in words, never by colour alone.
- A choice list is a native select; a yes-or-no field is a native checkbox.
- Autocomplete, spellcheck and capitalisation help are off on every field that can hold a value that may be a
  secret, as on the text areas today.

## 8. Decisions and questions

The question to the owner was whether to amend choice C3, with the recommendation yes. Three more
questions carried a recommendation each. Their answers are recorded here by who gave them.

**Decided by the owner.** On 28 November 2026 at 10:49 CET the owner answered the first question on the
status page: "A. Yes, amend it". As the project lead recorded it, option A is: the fragment editor and the
imported configuration get schema-driven forms and a parsed display, display first, editing second, secrets
by reference, and the text box stays as a fallback.

**Decided on the recommendation, which the owner can reverse.** One option was clearly recommended for each
of the other three questions, so the project lead took the recommendation as decided. These are not the
owner's answers.

- *Schema-driven forms, or hand-made forms for the common fields only?* Recommendation, taken: schema-driven
  (see the options below).
- *How much of the schema?* The legacy `v1alpha1` document first, with `machine` and `cluster`, or all 89
  document kinds. Recommendation, taken: `v1alpha1` first, the other kinds read through the generic field
  rules and shown under Other settings where they do not fit.
- *What happens to a field the form cannot show?* Recommendation, taken: keep it, show it under Other
  settings, never delete or reorder it.

**Decided in this document, from the rules above:** parse in the page; ship the schema as a build asset;
hide comments in the parsed display by default; use the contract of the draft's cluster for a shared
fragment; leave profiles and assignments unchanged.

### Options and trade-offs

| Choice | Option | For | Against |
| --- | --- | --- | --- |
| Source of forms | **A. Schema-driven**, from the pinned schema | One source with the compiler; a new Talos minor needs a new asset, not new forms; covers every field | A generic renderer for choices, maps and lists is real work; the schema carries no secret flag, and the module holds no list of secret fields to take it from (correction of 28 November 2026, [section 3](#3-where-the-structure-comes-from)) |
| | **B. Hand-made**, common fields only | Better labels and order for the few fields people change most | A second model that drifts at every Talos minor, which is what choice C3 feared; the rest stays text |
| First build | **1. Parsed read-only display first** | Proves the schema asset, the version choice and the round trip before anything writes; answers "not parsed forms" at once | The person still edits as text for a while |
| | **2. Editing first** | The text box is where a person edits today | Writes before the parser has a record |

*Recommendation, taken: A, and display first (1).* A bounded A covers scalars, choices, lists of scalars and nested
objects. Everything else is *Other settings*.

## 9. What is not built

- No change to the API, the stored text, the compiler, marks, declarations or the command-line client.
- No form for profiles or assignments, and no change to the fragment revision pages.
- No Bronzeward schema of its own, no translation of a field between Talos versions, no automatic move of
  marks or declarations to a new contract.
- No value check beyond what the schema states; the compiler and Talos still validate at publication.
- No fix of a document that does not parse: the text editor shows it and nothing is written.
- No second contract: only the contracts on the supported list have a schema.
- No render of the compiled result or per-field provenance, and no assisted proposals.
- No claim of usability. A person must try the built forms; the usability tasks of
  [operator experience §13](operator-experience.md#13-usability-and-accessibility-acceptance) measure it.

## 10. Build items

Small pull requests, in order. Each leaves the API contract and the format of stored text, marks and
declarations unchanged. The project lead files the issues after this document merges, one per behaviour.

1. **Schema asset and contract choice, no screen.** Carry each supported contract's schema in the web build
   (no secret list: see the correction of 28 November 2026 in [section 3](#3-where-the-structure-comes-from));
   pick the asset by the cluster's contract; say "no form" when there is none. Test: an asset's digest
   equals the pinned module's file where the two have the same minor.
2. **Parsed read-only display of an imported configuration**, with *Show raw text* and the hidden comments.
   Leaves the protected-document rules and the notice unchanged. *Built* in
   [ginsys/bronzeward#1270](https://github.com/ginsys/bronzeward/issues/1270). The page reads the cluster's contract through
   the machine's and the cluster's existing reads. A contract with no schema, a contract that cannot be read, and text
   the parser reads with an error show the text and one sentence that says why there are no fields. One document of a
   stream that the schema cannot place is an *Other settings* row of its raw lines, and the other documents still show
   as fields. The raw lines of an *Other settings* row leave out comments, as the default view does; *Show raw text*
   keeps them. The API gives no declarations, so a string that holds an embedded document shows as that field's text.
3. **Form editing of single fields in the fragment editor** (text, number, yes or no, choice) with the round-trip
   test table. Leaves the text editor, the conflict view and *Revert to base* unchanged. *Built* in
   [ginsys/bronzeward#1271](https://github.com/ginsys/bronzeward/issues/1271), its first pull request. The fields
   show by default where the draft's cluster has a schema, and *Edit as text* switches to the one held text; typing in
   the text area keeps it there. A control exists only for a setting the fragment already sets, inside an object that
   is present in the text: as first built the form added no key and created no object (item 4b adds them), and it removes no setting (clearing a text field writes
   an empty string, `''` or `""` by the node's spelling class). Every other setting the form cannot hold stays an *Other settings* row (lists and maps too, until item 4). A setting the schema
   allows one value for (`version`, `apiVersion`, `kind`) shows and is not a control. An edit replaces the text of
   one scalar at the range the parser recorded, in the spelling class the node has: plain (single quotes where the
   value needs quotes) or double quoted (always). A scalar is a control only where that is the spelling the edit
   would write for its value: `0x10`, `True`, an escape, a tag, an anchor, a block scalar, a scalar that runs over
   lines, a number past 2^53 and a single quoted value that needed no quotes are rows, so an edit and its undo
   return the original bytes for every control. A new spelling must also parse to the same documents with that one
   value changed (a flow map or a `%YAML 1.1` directive can read it otherwise), or nothing is written. *Measured:* the parser's positions are enough for
   the four single kinds. A synthetic document of each of the 89 kinds the pinned schema places holds 531 single
   fields; 348 are controls and 183 are the one-value settings above, and none falls back. The pinned `v1alpha1`
   schema describes few legacy settings (`version`, `debug`, `machine` with `type`, `token`, `ca`, `acceptedCAs`,
   `certSANs`, `features`, `logging` and `seccompProfiles`, and `cluster` with `token`, `etcd`,
   `externalCloudProvider` and `adminKubeconfig`), so the rest of a legacy document shows under *Other settings*.
   The form uses no list of secret fields yet and says so above the fields (the list is built as item 5a; item 5b
   makes the form read it).
4. **Lists, maps and nested objects**, with row moves. Leaves everything in item 3 unchanged. *Built in two parts*
   ([ginsys/bronzeward#1271](https://github.com/ginsys/bronzeward/issues/1271)): **first, move, remove, edit existing
   rows and marks follow (4a, built); then, after item 5, adding rows, keys and absent settings (4b, built; section 4
   item 3 says what it writes and what it leaves to the text).** An add followed by *Remove* of the added row or key
   returns the original bytes. An added setting has no such undo: the form removes no setting, and a new list or map
   whose only row is removed stays as `[]` or `{}`. *Revert to base* or the text editor is the way back.
   - A list or a map is rows where every row of it is a row the form can show (a scalar control, a reference or an
     object of such settings); one row it cannot show keeps the whole list or map an *Other settings* row, so no row is
     dropped or reordered. A list shows *Move up*, *Move down* and *Remove* on each row, the first row without the
     first and the last without the second; a map shows *Remove* on each row, and a key is not renamed (that is a
     remove and a new key in the text).
   - A move swaps the whole lines of two neighbouring rows, each with its own indentation and its own trailing comment;
     a remove deletes the whole lines of the row. Comment lines between rows stay where they are. The only row of a
     block list or map leaves `[]` or `{}` on its key's line, never a null. A flow list or map takes one separator with
     the item. Both are splices at the places the parser recorded, never a print of the tree, and both are written only
     where the new text parses to the old documents with that one change made to the parsed tree. A move and its reverse
     return the original bytes.
   - **Marks follow their rows** (section 4 item 10) in the same edit: each typed mark under a moved or later row is
     rewritten to its row's new place and the marks and the text change together; the rule for a mark that cannot
     follow is in item 10.
   - **A row an embedded-document declaration names is not moved or removed.** A declaration of an embedded document
     names its holder by the same `doc[n]` path as a mark, and this item re-addresses marks only. A move or remove that
     would leave such a declaration naming another place (the row it names, a row it swaps with, or a row after a removed
     one) is refused with one sentence, and the text editor, where the declaration is edited, is the route.
   - **Adding waited for item 5b.** The schema marks no secret field, so an add control for a text row would have
     offered an empty box where a secret could go. 4b therefore asks the secret list about every new path before it shows
     a box.
5. **The reference control for secret fields**, in two pull requests.
   - **5a (built): the list the form reads.** The generator, the generated list, the hand-kept addendum, the
     drift test and the typed reader `web/src/talos-secret-fields.ts` (section 3: decided 28 November 2026, 15:15
     CET). It builds no control, no marks button and no page change: the form still shows the "no promise of
     detection" sentence.
   - **5b (built): the control.** The reference control for a
     field the list names (kind, version, encoding, with the declaration written in the same save), *Mark as
     secret* on any field so that a person marks a field the list misses, and a list of the other text values
     before Save for the person to mark. It reads the reader of 5a. For a contract with no list it shows the text
     editor and its sentence (section 4 item 7). It lifted the wait of item 4b (adding rows, keys and objects),
     since built. Section 3 part 3 and section 4 items 7 and 9 say what was built.
6. **Go to the problem** (built) from a refusal into a field. Leaves the text positions unchanged. Section 4 item 8
   says what was built.
7. **Bring the rest of operator experience in line** with what items 1 to 6 built: the wireframe of the
   fragment editor and any other text that still shows a plain text box as the only editor. Choice C3 and
   the sentence of its section 6 were amended with this document. *Built*: the W4 wireframe and its prose,
   section 6 of operator experience and the accessibility target of its section 13.
8. **A new document as a form** (built, [ginsys/bronzeward#1359](https://github.com/ginsys/bronzeward/issues/1359)): a new
   fragment starts with the kinds of the cluster's contract to choose from, one press writes the chosen document with its
   required fields, and a second document is added the same way. Section 4 item 11 says what was built. It changes no API,
   no stored text and no declaration; the form writes text through the existing save.
