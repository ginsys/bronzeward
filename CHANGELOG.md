# Changelog

Each release has a section here, headed by its version and date. A change records itself as a file
in `changelog.d/` (see its README); a release turns those files into its section. Every release is
a pre-release (`v0.N.0-alpha.M`): its files on GitHub Releases, its images and deployment artifact
on `ghcr.io`.

## [Unreleased]

## [0.1.0-alpha.4] - 2027-01-01

### Added
- A change that waits can attach a profile to a place of a cluster, or detach one (server, API
  revision 69). The comparison of each machine reads it. No page or command writes it yet. Refs
  ginsys/bronzeward#1731.
- `bronzewardctl config cards` lists the network cards of one machine, with what waits for each and why a card cannot be changed. `bronzewardctl config card` gives one card its addresses, default gateways and DHCPv4 as one change that waits; it sends nothing where an address or a gateway of the card would go that the command does not name. Both need API revision 67. Refs ginsys/bronzeward#1731.
- The web client changes a network card's address. On a machine's Configuration page, **Show network
  cards** lists each card with its addresses, gateways, DHCPv4 and which text says so. **Change** at a
  card, or **Add a card**, writes its addresses, one gateway for IPv4 and one for IPv6, and DHCPv4, as
  a change that waits. No machine gets it yet. Refs ginsys/bronzeward#1731.
- The comparison of a machine warns, on the page **Changes** and in `bronzewardctl changes show`, where the waiting changes take an address from the machine's settings: no card that leads out gets one of its own, or Talos asks for one only on cards that the settings do not name. A warning stops nothing (API revision 68). Refs ginsys/bronzeward#1731.

### Changed
- An update from v0.1.0-alpha.3 adds one database step that changes no table (schema version 5).
  Every release adds a step, so that two releases can run side by side during an update.
  Refs ginsys/bronzeward#1598.
- The Machines page shows each machine in the same state, word and colour as the page of its cluster, with counts above
  the list and, on a changed machine, "Decide on the change". It reads one position for each machine shown.
  `bronzewardctl machine list` uses the console's words for an adopted and for a changed machine. A reading that
  matches no release says which release it differs from. Fixes ginsys/bronzeward#1832.

### Fixed
- A write of a network card is now refused where a default route of the card goes to IPv6 through an
  IPv4 gateway or the reverse. It is also refused where a fragment that waits to be attached holds a
  password or key for the card under another name: in a VLAN inside another card's setting, in a card
  chosen by its hardware, beside a second name for a card, or in a fragment that writes a setting under
  a tag such as `!!binary`.
  Refs ginsys/bronzeward#1731.

## [0.1.0-alpha.3] - 2026-12-31

### Added
- A cluster can have Talos v1.15: you can add it, import its machines, publish and apply, with Kubernetes
  1.33 to 1.38. A new shared fragment preselects its Talos version only where your clusters give one answer.
  Changing an existing cluster from v1.14 to v1.15 is not possible yet. Refs ginsys/bronzeward#1212.
- A manual page, "Configuration": how to find which text gives a machine another value than the others, on the page
  and with `bronzewardctl config show`. Refs ginsys/bronzeward#1730.
- The console shows the configuration of a cluster by place: for all machines, the control planes or the
  workers each setting that a fragment gives, its value, the fragment that gives it, what that beats, and
  which machines set it otherwise. Refs ginsys/bronzeward#1730.
- `bronzewardctl config show` prints what the machines of a cluster get, all of them, one role or one
  machine: each setting, the fragment or the machine's own settings that give it, and what that beats.
  Refs ginsys/bronzeward#1730.
- The console shows the configuration of one machine: each setting, the text that gives it, the machine's
  own settings included, and what that beats; a setting that today's order decides or that Talos puts
  together says so, and a machine that cannot be read says why. A name on the Configuration page or the
  "Configuration" link on a machine's page opens it. Refs ginsys/bronzeward#1730.
- `GET /clusters/{id}/configuration?machine=` answers what one machine gets, setting by setting, with
  the text that gives each setting and what that text beats (API revision 54). Refs
  ginsys/bronzeward#1730.
- `GET /clusters/{id}/configuration?place=` answers what the fragments give at one place of a cluster, all
  machines or one role: each setting with the machines that get it, what it beats, and what narrower places
  say otherwise (API revision 56). Refs ginsys/bronzeward#1730.
- On the page **Configuration** of the web client, **Add a setting**, above the settings, finds a
  setting by part of its name and writes a change for it, also where the page shows no line for it. A
  change that waits and has no line stands under **Waits here**, with **Undo**.
  Refs ginsys/bronzeward#1731.
- The API attaches a shared or own fragment to a place, or takes it off, as a change that waits (API
  revision 65), compares each machine with it and undoes it. The page **Changes** and
  `bronzewardctl changes show` list it. No page writes it yet. Refs
  ginsys/bronzeward#1731.
- `bronzewardctl config attach` and `config detach` write a change that waits for a whole fragment, at all machines, one role or one machine. Where the cluster and the library both have the name, `--from` says which is meant. `changes show` names the fragment and its version. Nothing is sent to a machine. Refs ginsys/bronzeward#1731.
- On a cluster's **Configuration** page you can attach a fragment to all machines, the control planes, the workers or one
  machine, and detach it. The page says what the press does before you press. The change waits; no machine gets it yet.
  Refs ginsys/bronzeward#1731.
- The API stores the address of one network card at one machine as one change that waits (its
  addresses, default gateways and DHCPv4 choice, API revision 64), compares it and undoes it. The page
  **Changes** and `bronzewardctl changes show` list it by what it sets. No page or command types it
  yet. It refuses a write that would drop a default route of the card without a gateway, or an address
  that cannot be read, and a write that changes no gateway but would change which default route Talos
  installs for another card. It also refuses a card typed after a waiting attach that brings a password
  or key for it under the card's own name. Refs ginsys/bronzeward#1731.
- The API compares what one machine gets from the stored cluster with what it would get with the
  changes that wait, setting by setting, at API revision 62 (`GET
  /clusters/{id}/changes/comparison`). A machine is compared also where a waiting change meets a
  setting that today's order of composition decides, as on an imported cluster. A typed value or a
  newly attached item takes such a setting only where its place wins it. Else the value of today stays.
  One case is still not compared: the texts write both a value and a block at one setting, as they can
  in the extra configuration of the kubelet, today's order decides there, and a waiting change meets
  it. Refs ginsys/bronzeward#1731.
- The web client's page **Changes** says for each machine of the cluster what it gets today and what
  it would get with the changes that wait, and what cannot be compared or saved, with the reason.
  Refs ginsys/bronzeward#1731.
- The comparison of a machine warns, on the page **Changes** and in `bronzewardctl changes show`, where two default gateways have the same priority, and where a list of eviction limits switches other limits off. A warning stops nothing (API revision 66). Refs ginsys/bronzeward#1731.
- `bronzewardctl` writes, lists and undoes the changes that wait: `config set`, `config unset` and `config leave-out` for all machines, one role or one machine, `changes show` and `changes undo`. Nothing is sent to a machine. Refs ginsys/bronzeward#1731.
- `bronzewardctl changes show` says what each machine would get with the changes that wait, one line for each machine (only the named ones where every change is for one machine), and with `--machine` each setting of one that a change touches or changes, today and with the changes. Refs ginsys/bronzeward#1731.
- A cluster's page has a button **Changes**: the web client lists the changes that wait and undoes
  one. A change that waits cannot be saved or sent to a machine yet.
  Refs ginsys/bronzeward#1731.
- The API reads the network cards of one machine where `cards=true` asks for them (API revision 67):
  each card's addresses, default gateways and DHCPv4 choice, and why it cannot be changed. No page
  or command shows the cards yet. Refs ginsys/bronzeward#1731.
- The API stores a change that waits (the `set` of a setting at a place of a cluster), lists the
  waiting changes and undoes one, at API revision 55. A change that waits cannot be saved or sent to
  a machine yet. Refs ginsys/bronzeward#1731.
- The page **Configuration** of the web client changes a setting that it shows: **Change**, **Leave it
  out here**, and on a machine's page **Remove this machine's setting**. The change waits: nothing is
  sent to a machine, and saving comes later. While you type in a field, the page can hold back a newer
  answer of the server, and then offers **Read again**. It does not hold back every answer: one that
  hides a value from you, for example, can come up, and then a field can close or move, and its text
  can be gone or stand under another line of the same setting. Refs ginsys/bronzeward#1731.
- The API stores two more changes that wait: "Use the wider value" (`unset`) and "Leave it out
  here" (`leave-out`), at API revision 58.
  A typed value with a YAML alias, or nested more than 64 deep, is refused (`not-a-setting`), and
  so is a pointer of more than 64 steps (`too-long`). Refs ginsys/bronzeward#1731.
- The server saves a library fragment with no draft and no cluster, and takes one out
  (`PUT` and `DELETE /library/fragments/{name}`, API revision 57).
  Refs ginsys/bronzeward#1732.
- The web console has a Library page, in place of Fragments and profiles. New fragment and a shared
  fragment's own page save into the library with no draft, cluster or layer, and name the profiles
  that keep the older version. Refs ginsys/bronzeward#1732.
- The web console makes and changes library profiles with no draft, saves the profiles that hold a
  fragment together with it, and lists what each fragment sets. A library entry's saved states are
  called versions. Refs ginsys/bronzeward#1732.
- The server saves a library profile with no draft and no cluster, and takes one out
  (`PUT` and `DELETE /library/profiles/{name}`, API revision 59). A profile whose fragments
  speak of one setting is refused. Refs ginsys/bronzeward#1732.
- The server saves a library fragment together with profiles that hold it, all or nothing
  (`profiles` on `PUT /library/fragments/{name}`, API revision 61), and a shared fragment shows
  which profiles hold it (`heldBy`). Refs ginsys/bronzeward#1732.

### Changed
- Where a cluster's contract is not supported, `cluster discover` and `cluster onboard` now name the
  contracts the client supports. Refs ginsys/bronzeward#1212.
- The refusal of a publication whose machines name different Kubernetes versions names two of the machines
  with their versions, and the refusal of an `InlineDataVolumeConfig` document says why Bronzeward does not
  take it and what to do. Refs ginsys/bronzeward#1212.
- The web client treats the SideroLink API URL and each header of an external manifest as a password
  or key: the form of a text takes a reference there and no plain value. The URL can hold a join
  token, and a header can hold a credential for the download. Refs ginsys/bronzeward#1731.
- `bronzewardctl` finds and reads the shared library: `fragment list`, `profile list`, `show <name>` (with
  `fragment show <name> --document` for a text to edit) and `uses`, which also names the profiles that hold a
  fragment. `fragment adoptions` and `profile adoptions` are gone: use `uses`. Refs ginsys/bronzeward#1732.
- `bronzewardctl` saves and removes shared fragments and profiles with no draft and no cluster: `fragment save` (with `--profile` for the profiles that hold it), `profile save`, and `fragment rm` and `profile rm` with `--base` and no `--draft`. The `--library`, `--following` and `--contract` forms of `set`, and `rm --library`, are gone. Part of ginsys/bronzeward#1732.

### Removed
- A draft in the web console no longer offers to make a new shared fragment or profile; make them in
  the Library. The fields of a new document now ask before you leave them. Refs ginsys/bronzeward#1732.

### Fixed
- On a cluster's page the header buttons no longer move when **Share settings between machines** appears.
  Refs ginsys/bronzeward#1730.
- A mark inside an embedded document is no longer refused as `reserved-text` when the text starts
  with empty documents. Refs ginsys/bronzeward#1732.
- A fragment or imported text that holds only empty documents, such as `---` alone, is refused as
  `schema-unloadable` instead of failing as an internal error. Refs ginsys/bronzeward#1732.
- A refused draft write or import whose text starts with empty documents names each document as the
  submitted text numbers it, where a secret or a reference is refused. Refs ginsys/bronzeward#1732.
- The recovery page, `bronzewardctl` and the guides say that a restore forgets what happened after
  the moment restored to, not after the backup; the upgrade, Kubernetes and install pages describe
  `v0.1.0-alpha.2`, and a dead guide link on the recovery page works. Fixes ginsys/bronzeward#1760.
- A text with a YAML alias that holds more than 512 KiB written out, its indentation not counted
  (`text-too-large`), and a text that nests more than 128 deep (`text-too-deep`), are refused, at
  API revision 60. This stops the short texts that repeat one block many times. Reading a
  configuration put together from very many texts can still take much memory (ginsys/bronzeward#1809).
  A text already stored over a bound is not written out: its readers say that it cannot be read, and a
  publication names it. Refs ginsys/bronzeward#1767.
- The links above a page's title no longer sit in a filled box with a border: that look is the main navigation's only.
- On the page of one cluster, buttons no longer move down after the page is shown: what stands below the next
  step appears once the machines' states are read, and a warden's administrator access once the Talos access read
  has ended. Fixes ginsys/bronzeward#1773.
- A document that holds a `$patch: delete` and gives a `name`, but no `kind` and no `apiVersion`, is
  refused when you save it: Talos skips that delete and keeps the setting. Take the `name` line out.
  An empty value counts as not given. Refs ginsys/bronzeward#1774.
- A document that holds a `$patch: delete` and also uses a YAML alias, or that writes a delete under a
  merge key (`<<`), is refused when you save it: Talos can remove another setting than the text reads
  as removing. Write the aliased value out, and the delete where the setting is. Refs
  ginsys/bronzeward#1774.
- A text with very many settings or list items, or with them deep or under long names, is now
  refused (`text-too-large`) when the paths of its keys and list items, with the indentation of its
  further lines, come to more than 4 MiB, at API revision 63: a text of 508 KB built a
  configuration of 62 MB. Some texts that were taken before are refused now, such as a flat list of
  250,000 items. A text already stored over the bound is named by a publication.
  Refs ginsys/bronzeward#1774.
- Thinning an import base that holds an empty document no longer stores a text that cannot be read
  back, and a removal that leaves only empty documents is refused. A thinned text that is already
  stored wrong is repaired by thinning again in that draft. Fixes ginsys/bronzeward#1780.
- `bronzewardctl -o yaml` writes a bidirectional control character as `\uNNNN`, as `-o json` does, and not
  as itself. Fixes ginsys/bronzeward#1787.
- In the editor of a fragment in a draft, what you typed into a field stays when the page reads again, for
  example after your browser lost the connection for a moment. The form, the chosen kind of a new document
  and the focus stay too. The same holds when the Save of a shared fragment is refused because somebody else
  published meanwhile; until the published fragment is read, "Add this document" adds nothing and says so.
  Fixes ginsys/bronzeward#1801.
- In the editor of a shared fragment, once a draft removes the fragment, the Talos version that the removed
  entry recorded is no longer used: the form and a later Save go by the published fragment.
- A renewal of a server's registration that the database did not confirm is logged as tried again, not as
  "the run stops". No line about an unconfirmed commit says "the run stops" any more, a run's own line
  included. Fixes ginsys/bronzeward#1803.

## [0.1.0-alpha.2] - 2026-12-28

### Added
- `bronzeward check-library` also judges what an adopted machine was imported with, until something is
  applied to it. A fragment can replace a value there that the new Talos library refuses, so the check
  passed although the machine still ran that value. Refs ginsys/bronzeward#1212.
- `bronzeward check-library` says, before an update that changes the Talos library, which stored
  configurations and open drafts the new library refuses, with cluster, machine and reason. Run it from
  the new release while the old servers still run; the upgrade guide has the steps, also for Kubernetes.
  Refs ginsys/bronzeward#1212.
- The included OpenBao on Kubernetes can unlock itself through another OpenBao: `secretStore.seal.type:
  transit`, with `seal.settings`, a token under `VAULT_TRANSIT_SEAL_TOKEN` in `seal.credentialsSecret` and
  optionally `seal.caSecret`, or the component `options/openbao-transit-seal` with the plain manifests. Losing
  the other OpenBao's data or key loses this one's data. The other seals stay refused. Refs ginsys/bronzeward#1613.
- After a database restore, the recovery entry releases every machine that passes every check. A
  machine stays closed while a check fails. Refs ginsys/bronzeward#1716.
- The Recovery page and `recovery status` show for each machine where the server's release
  stands, and a machine's history says where the server acted. On the page, a machine the
  server is still handling keeps its controls behind "Do it by hand instead". Refs
  ginsys/bronzeward#1716.
- `GET /recovery` says for each machine whether the server releases it itself, what it waits for,
  or why a person has to (API revision 53). Refs ginsys/bronzeward#1716.

### Changed
- After an update that brings another Talos library, the comparison of a release with the applied one, and the
  proposals for shared settings, work at once. Before, no machine could be compared until it had been published and
  applied once more. "Same" means the same under the server's own library. Under a library newer than the cluster's
  Talos version, a release whose sources set a container's `entrypoint` or `args`, or a volume's `maxSize`, more than
  once can stay undecided. If that is the applied release, publish and apply one that sets it once.
  Refs ginsys/bronzeward#1212.
- Two configurations that could be saved before are now refused. The first has a merge key (`<<`) beside a key that
  is not a plain string, such as `1` or `true`: Talos versions do not agree on which value wins. Write the key in
  quotes, or write the merged keys out. One that is already stored stops the publication of its machine, and the
  library check names it. The second is a document of kind `InlineDataVolumeConfig`: no supported Talos version
  knows the kind, and some of them were dropped without a word. Remove the document. The web page of a refused
  import now shows the server's explanation. Refs ginsys/bronzeward#1212.
- Bronzeward uses the Talos library v1.15.0; machines and the supported contract stay v1.14. Before the update, run
  the new release's `bronzeward check-library -config <file>`: it names each configuration that the next publication
  would now refuse. It reads no machine. Before the update, repair a machine that has a `UserVolumeConfig` and an
  `ExternalVolumeConfig` of one name, or a volume size of `NaN%`: the new library cannot load its configuration, so
  Bronzeward can neither read nor repair it. A few settings that a v1.14 node refuses, such as `grow` on a
  whole-disk user volume, now pass publication and are refused at the apply. After the update, a machine whose
  configuration was split into fragments can show "pending" after the next publication although nothing was changed,
  because the new library writes some values with quotes; an apply clears it and changes no setting. Refs
  ginsys/bronzeward#1212.
- When a machine answers and this server's Talos library cannot load its configuration, the failed import, the machine
  page and `bronzewardctl machine show` now say so, and say to repair the configuration with `talosctl` or to run a
  release whose library loads it. Before, they showed only a code or that the machine could not be read. Refs ginsys/bronzeward#1212.
- When a machine refuses a document of its configuration as invalid at the first attempt, the apply now ends `rejected`,
  and the web console and `bronzewardctl` name the kind of the document: "the main document
  (v1alpha1.Config)" or, for example, "the UserVolumeConfig document". Before, only a refusal of the main document
  did; any other left the operation unresolved and was retried. Nothing else the machine said is stored or shown.
  This covers the document kinds of Talos v1.14. A check that depends on the machine's own state ends the operation
  the same way when its refusal names a document, and a new plan is then needed once the machine is put right; one
  that names none leaves the operation unresolved, as before. Answers recorded before this change keep their class.
  Fixes ginsys/bronzeward#1653.
- The web console's "Reference for a bug report", once opened, shows the text that its Copy button
  copies, identifiers included. It stays closed at first, and where the browser will not copy, you
  can now select the text. Fixes ginsys/bronzeward#1675.
- A publication is refused when it would give a machine a list of its imported configuration twice, once
  from the import and once from a fragment. The answer names each list and the fragments that hold it. This
  also stops a cluster whose applied release already holds such a list, until the machine selects a
  fragment without the repeated entries, or stops selecting the fragment. Fixes ginsys/bronzeward#1687.
- The same refusal now covers network interfaces: the packet size, DHCP, the kind of link and an ignored
  interface, given in the old form by one text and in a link or DHCP document by another. Part of
  ginsys/bronzeward#1705.
- Where Talos refuses a newer document beside an old field itself, the answer now also names, where it
  can show them, the texts that hold the two. Closes ginsys/bronzeward#1705.
- A publication is refused when one text gives a machine a setting in the old form of the Talos
  configuration and another text gives the same setting in a newer document that Talos accepts beside
  it. The machine would not get both as written. The answer names the setting and both texts: take one
  of the two off and publish again. Run `check-library` before the update to see which stored texts
  clash. Part of ginsys/bronzeward#1705.
- After a restore, recovery mode ends by itself once every machine scope is released. A machine
  added after the backup is not in the restored database and is added again. Refs
  ginsys/bronzeward#1716.
- The recovery guides show the short way first: one entry, after which the server releases each machine that passes its checks; the steps by hand follow, for a machine that stays closed. Refs ginsys/bronzeward#1716.
- A restore keeps the grants, automation tokens and standing rules of the backup: entering recovery
  mode no longer ends them, and no rule approves until recovery mode ends. One you revoked after the
  backup works again, so list a revoked person or service in `auth.deniedSubjects` before you start
  the server on the restored database. Those that an earlier version's recovery entry ended stay
  ended. Refs ginsys/bronzeward#1716.
- After a restore, the server takes on a machine with an open operation from the backup only after the normal restart, once that operation has ended, and `recovery status` says so. Refs ginsys/bronzeward#1716.
- The web UI and `bronzewardctl` say what a restore keeps. In recovery mode an active standing rule
  reads "Approves nothing until recovery mode ends.", and a grant or rule shown as "Earlier epoch"
  says that a recovery entry of an earlier version ended it. Refs ginsys/bronzeward#1716.

### Fixed
- The install page's commands to verify a release work: `gh attestation verify` needs
  `--signer-workflow`, and the release check now refuses an edited, renamed or removed released
  migration. Refs ginsys/bronzeward#1611.
- Kubernetes: with an included PostgreSQL the app now waits until the database is ready, so `migrate`
  no longer starts before it. Both containers now wait 10 seconds before they stop, for a gateway that
  still sends to a pod being replaced (needs Kubernetes 1.30 or later).
  Refs ginsys/bronzeward#1612.
- An assignment edit or an ingestion start no longer deadlocks with a publication and another
  request on the same machine, such as a drift observation, an adoption or a bulk approval. Some
  requests now wait less; no answer changes. Two proposal acceptances that name the same fragments
  in opposite orders no longer deadlock. Fixes ginsys/bronzeward#1643.
- A sign-in whose access token lives longer than the server accepts now says so, with the two values
  and the two settings, in `bronzewardctl` and the web console, and `bronzewardctl login` says it at
  once (API revision 51). Fixes ginsys/bronzeward#1652.
- `bronzewardctl` accepts a cluster's name or ID wherever a command takes a cluster. `draft create`,
  `machine add`, `cluster first-key`, `cluster show`, `machine list`, `draft list` and `release list`
  took only the ID. A repeat of a write now takes the ID, and `draft create` and `machine add` without
  `--cluster` send nothing. Fixes ginsys/bronzeward#1665.
- A sign-in refused because the identity provider gave an access token without a signed JWT's three
  dot-separated parts now says so in `bronzewardctl` and the web console, and no longer asks you to
  sign in again. Fixes ginsys/bronzeward#1673.
- Connecting a cluster says what is wrong: a chosen file that reads as 0 bytes is named, also on the
  import page; a refused endpoint is named with the form it needs; a machine that does not answer
  names a closed network (TCP 50000 from the server) as one possible cause. The command line says
  the first and the last too, and no longer prints what stands before an `@` in a failed talosconfig
  endpoint. Fixes ginsys/bronzeward#1674.
- The web console no longer says "not applied yet" or puts Apply forward after machines are adopted: it says
  Adopted and that adopting sent nothing, and a draft offers Adopt only for a machine with nothing applied; where the machines cannot be read, Adopt
  stays and the page says so. A
  published draft, a release and the empty Fragments and Profiles lists say what they are. Fixes ginsys/bronzeward#1683.
- A split of a machine's imported configuration into fragments now counts for later releases once it is
  published, also before it is applied. Before, the next release went back to the whole imported
  configuration, and a list that you had moved into a fragment appeared twice. Refs ginsys/bronzeward#1687.
- A standing rule no longer approves an apply plan of a machine after another imported configuration was
  published for it and not applied. The next release could lack the settings that a split had moved into
  fragments, and the rule sent it with no person involved. Refs ginsys/bronzeward#1696.
- A configuration with a mapping key that is not a plain string, such as a pod label `1`, or with a date or time
  written without quotes, inside a free-form setting no longer stops the server when it is imported. The import or
  the fragment save is refused and names the lines: write each such key or value in quotes and try again. Any other
  panic of the Talos library now refuses the input or the publication instead of stopping the server.
  Refs ginsys/bronzeward#1706.
- Two texts were saved and then missing from every release, without a word: a document with a `kind` or a `name`
  and nothing else but a `version`, without an `apiVersion`; and an entry whose key is null (`~`, `null`), for example
  under `machine.sysctls`. Both are now refused when they are saved and when they are imported: write a complete
  document (`apiVersion`, `kind` and its fields, no `version` line) or remove it; write the key in quotes or remove the
  entry. A delete directive under a null key, which did delete, is refused too: write the key in quotes, which deletes
  the same entry. A text that is already stored stops the publication of its machine, and the library check names it.
  Fixes ginsys/bronzeward#1707.

### Security
- When the configuration file is not valid YAML or holds a value of the wrong type, the error no longer quotes that
  value. Before, a connection string or a password written where another setting belongs could appear, whole or cut, on
  the terminal and in the server's log. The error still names the line and what was expected there, or what to look for.
  A key of up to 32 letters and underscores is still shown, so that a mistyped setting can be found. Refs ginsys/bronzeward#1212.
- A publication refused for a fragment no longer shows a secret value as that fragment's name where its message
  redacts the name: where the name is a value of a secret reference, or holds a text value of six bytes or more.
  The refusal and `bronzeward check-library` then give the name as `<redacted>`. A refusal stored before this change
  keeps what it was stored with. Fixes ginsys/bronzeward#1703.

## [0.1.0-alpha.1] - 2026-12-24

The first pre-release of the configuration-control proof of concept: the `bronzeward` server for
Linux, the `bronzewardctl` CLI for Linux and macOS, and the web interface as static files with a
reference Caddy configuration.

### Added
- The specification now covers a preview of what a draft would give a machine, before publication, with
  the source that last changed each field. It reads no secret value, shows references by name, and is
  not a check that publication will succeed. It is not built, and not yet shown to work on a real
  imported configuration. Refs ginsys/bronzeward#336.
- CI's clean-install run now adds a context from the client configuration file with a private certificate authority and signs in with the device flow against the fixture's issuer, from the operator pages' blocks. Refs ginsys/bronzeward#405.
- CI now runs the operator pages' blocks marked to run: the archives of a fresh build at `v0.0.0-dev` are installed in a clean container, and the pages' read commands run against a disposable server. Refs ginsys/bronzeward#405.
- CI now runs the command blocks of the client journey pages against a test server with a secret provider and a stand-in node. Refs ginsys/bronzeward#405.
- The specification now covers a check of whether a published release's configuration texts give a
  machine the same configuration as the applied release's. It reads no secret: a stand-in takes each
  key's place, so "same" is about the texts, not about what the machine receives. It answers only
  where no fragment holds a secret or writes where one stands. It also covers how a machine's imported
  configuration is made thinner by naming what to remove. Neither is built yet.
  Refs ginsys/bronzeward#918.
- The specification of an assisted proposal of shared fragments: which repeated settings move, what never moves, the check's verdict projected for each covered machine before a person accepts, one atomic acceptance into a draft, and the CLI and web journeys (specified, not built). Refs ginsys/bronzeward#919.
- `bronzewardctl release review` now says, for each machine, where the release's hostname came from and, for a name taken from the machine's name, how it differs from the release last applied and from the machine's current name; the `assignment set --none` help and the plan refusal for a machine with no assignment no longer say the import base is used alone. Refs ginsys/bronzeward#1040.
- Importing, onboarding or adopting a machine whose configuration holds a legacy `machine.network.hostname` equal to the machine's name now removes that key alone from the stored base, so a later rename reaches the machine with its next release; the key stays where its value differs, the configuration already holds a `HostnameConfig` document, `machine.features.stableHostname` is set or a reference, or a mark covers it. A review mark on `stableHostname` or its mapping, made after such a removal, is refused with the rule `mark-on-released-hostname`: import again with that mark at the start. Refs ginsys/bronzeward#1040.
- The web console's rendered review of a machine now says where the release's hostname came from and, for a name taken from the machine's name, how it differs from the release last applied to the machine and from the machine's current name; the empty-assignment sentence no longer says the machine's configuration is its import base alone. Refs ginsys/bronzeward#1040.
- The web console's rendered review of a machine now says, in one "Not checked" line, when a clash between the machine's Kubernetes node name and another machine's could not be checked: when the review hides an input to the node name, or when the release was made before clashes were recorded. Refs ginsys/bronzeward#1040.
- A `warden` can hide the stored copy of an imported configuration in which a secret value was found
  (`bronzewardctl import-base hide`, or the imported configuration's page; API revision 26, which
  both clients now require). Afterwards only a `warden` or an `admin` reads that copy and the machine
  reviews and plan changes compiled from it. The value stays stored, so rotate it. The database
  schema changed in place: create existing databases again.
  Refs ginsys/bronzeward#1084.
- The specification now covers fragments and profiles shared between clusters. A shared change creates a new
  revision and reaches no cluster by itself: each cluster adopts it in a draft of its own and sees it in its own
  plan diff, and a list shows every cluster still on an older revision. Refs ginsys/bronzeward#1095.
- A plan waits in words for another machine's hostname: where the last release applied to another machine records the Kubernetes node name this plan's release gives its machine, the plan page, the machine page, the apply page and `bronzewardctl plan show` and `apply` say so and name both machines, and `bronzewardctl release review` says when no node-name clash was checked. Refs ginsys/bronzeward#1149.
- A publication renders an import base's typed reference to the cluster's Talos CA key from the
  signer's path, under a new read grant of the compiler identity (`secret/data/access/talos-ca/*`);
  no import creates the reference yet. Refs ginsys/bronzeward#1191.
- The API now lists the clusters on a shared fragment or profile, with the revision each one is on, whether it is
  behind, the release that set it and the machines that use it. A release's sources now say whether each one is
  shared, and which revision the cluster used before. Refs ginsys/bronzeward#1193.
- A cluster's draft can adopt a shared fragment or profile at any of its revisions, stop following
  it, or detach it into a copy of its own, by API:
  `PUT` and `DELETE /drafts/{id}/adoptions/{kind}/{name}` and `POST` on its `/detachments`. A later
  entry for the same shared name replaces the earlier one. The CLI and the web UI list the new
  entries and write none. Refs ginsys/bronzeward#1193.
- Before publishing, the API now shows what a draft changes: for each fragment or profile in it, the machines of
  the cluster that gain, keep or lose it, and the other clusters that use the same shared name and stay as they are.
  The API revision is 19. Refs ginsys/bronzeward#1193.
- A draft's fragment and profile entries can be shared: `scope: library` on their `PUT`, and
  `?scope=library` on their `DELETE`. Publishing such an entry lets the draft's cluster use the
  shared fragment or profile; no other cluster can use it yet. A shared fragment holds no secret
  reference. Both clients show shared data and write none. Refs ginsys/bronzeward#1193.
- The web console's apply page now lists each shared fragment or profile whose adoption the release moved, with the revision before and after and the machines of this cluster it reaches, and names the other clusters that stay on the old revision as information only: they have no choice, plan or approval here, because one apply stays one cluster. Refs ginsys/bronzeward#1193.
- `bronzewardctl` now writes shared fragments and profiles: `fragment set` and `profile set` take `--library`, `fragment rm` and `profile rm` remove a shared entry with it, and `fragment adopt` and `fragment detach` and the same two for `profile` move one cluster onto a shared revision, stop it following the name or copy the revision into the cluster. A profile's fragment names resolve through the cluster's own view of a shared name, and a refusal about a shared name says the next step. Refs ginsys/bronzeward#1193.
- `bronzewardctl` now reads shared fragments and profiles: `fragment adoptions` and `profile adoptions` list each cluster with the revision it is on, the shared head, the release that set it and its machines (`--behind` lists only the clusters whose revision is not the head's), and `draft impact` lists, before publishing, what each fragment or profile entry of a draft changes for this cluster's machines and which other clusters stay unchanged. `profile adopt` no longer repeats the fragment sentence about a pin. Refs ginsys/bronzeward#1193.
- An operator guide page for shared fragments and profiles, with command blocks that run against a disposable server, and a client journey of two clusters: a change to a shared fragment reaches a cluster's plan only after that cluster's own draft adopts it, and the clusters and machines a change reaches are listed before and after publishing. Refs ginsys/bronzeward#1193.
- The web console's draft page now has a Shared names block: each shared fragment and profile with this cluster's view of it (adopted and whether behind, only reached through a shared profile, or not followed), and Adopt and Stop following, which record an entry in the draft only after saying what they record. The refusals of shared names (a secret in a shared document, a name held twice, two pins of one fragment, a removed shared name) and a stale adoption are worded with their next step, and revisions read as when they were saved. Refs ginsys/bronzeward#1193.
- The web console now shows shared fragments and profiles: the fragment and profile lists say which are shared, a shared fragment's or profile's page lists every cluster that uses it with the revision it is on and whether it is behind the shared head (a cluster that only reaches it through a shared profile is labelled as not an adoption), and a draft that holds a shared entry or an adoption lists what each reaches here: the machines that gain, lose or keep it and the other clusters it leaves unchanged. The page changes no cluster. Refs ginsys/bronzeward#1193.
- The web console's fragment and profile editors can now save and remove shared entries: a Shared (library) choice for a new entry, shared entries in the draft's list open their own editor, and Save and Remove say what they record before the press. A shared profile pins shared fragment revisions. The Shared names block also offers Adopt or Stop following again where another draft changed the cluster's adoption after the entry was staged. Refs ginsys/bronzeward#1193.
- Publication refuses a configuration that a node of the cluster's Talos contract cannot decode (rule
  `contract-decode`), naming the document kind and path, so a newer Talos library cannot add a field
  or document that such a node refuses. Refs ginsys/bronzeward#1212.
- First measurements with the Talos v1.15.0-beta.1 library and its prototype, as research
  evidence only: no supported version changes. Refs ginsys/bronzeward#1212.
- An automation token can now hold permissions beside its roles: `inventory`, `first-key` and
  `key-replacement`, none by default. `bronzeward token issue` and `rotate` take `-permissions`
  (`rotate` keeps what it is not given, and `none` clears them) and `token list` shows them. A route
  that names a permission admits a service only with it beside one of the route's roles; no route
  names one yet, so no token can do anything new. The schema changed in place: a database made by an
  earlier commit is refused and must be recreated. Refs ginsys/bronzeward#1223.
- An automation token that holds `author` and the `inventory` permission can now discover a cluster
  from a first key, record clusters and machines, and replace a machine's Talos endpoint and name
  through the API: `POST /discoveries`, `/clusters`, `/machines`, `/machines/{id}/talos-endpoints` and
  `/machines/{id}/names` are no longer human only. A token without the permission is refused `403`,
  and the answer names the missing permission, which `bronzewardctl` prints. A person with `author`
  is unchanged; the first key, import, approval and recovery stay people's. The server dials any
  address a request names, as it does for a signed-in author. API revision 21. Refs
  ginsys/bronzeward#1223.
- An automation token that holds `author` and a key permission can now supply and replace a
  cluster's Talos CA key through the API: `first-key` for a cluster with no stored key,
  `key-replacement` to replace a stored one. Either permission also reads
  `GET /clusters/{id}/talos-access`, which says whether a key is stored and never returns it. A
  token with neither is refused `403` with the new `permissions` member; one with the other
  permission is refused with `permission`, and nothing is stored. A person with `author` is
  unchanged; import, approval and recovery stay people's. A supply over a deleted latest key
  version now answers `503` instead of `409` (`403` for a token with `key-replacement` alone). A
  problem that says the key may have been stored without its act carries `keyMayBeStored: true`,
  and `bronzewardctl` reports it as an unknown outcome. API revision 22. Refs ginsys/bronzeward#1223.
- An automation can now renew its own token through the API: `POST /identity/token-renewals`, no
  body, for a service identity holding `viewer`, `author` or `publisher` (a human is refused). The
  new token holds the caller's roles and permissions and lives as long as the token it replaces, at
  most 90 days; the replaced token stops working at once, and a token an operator replaced or revoked
  meanwhile cannot renew. The token is in the answer once: a repeat of the request answers `409`, and
  an automation that loses the reply waits for the operator to run `bronzeward token rotate`. API
  revision 20. Refs ginsys/bronzeward#1224.
- A standing approval rule now approves a plan that fits it, as the plan is created (API revision
  24): an adoption, or an apply without a reboot, of a worker, whose composed revisions the rule
  lists. The controller then sends it as an approved plan. A control plane, a revert, a drifted
  machine and unlisted content wait for a person. A rule's revocation, expiry, its author's lost
  `approver` role or identity revocation revoke the plans it approved that are not committed.
  `POST /plans` takes `skipStandingRules`, which the web apply page, its "Adopt these machines"
  button and `bronzewardctl apply` send, so the approval of their plans stays the person's. The approval, the plan views and the timelines say "approved by
  rule …, written by …"; a client that reads an approval's `approver` must accept `null`. A database
  from an earlier build is recreated. Refs ginsys/bronzeward#1225.
- Standing approval rules can be written, read and revoked over the API (`POST` and `GET
  /approval-rules`, `POST /approval-rules/{id}/revocations`, API revision 23): a person with the
  `approver` role names a cluster, adoption or apply without a reboot, the approved revisions, the
  machines and an expiry of at most 30 days. A rule ends when it is revoked or when a request of
  its author arrives without the role. The command line and the web console do not write, list or
  revoke rules. A database from an earlier build is recreated. Refs ginsys/bronzeward#1225.
- The web console shows an imported configuration as parsed, read-only fields by default: a heading for each
  object, a labelled item for each setting with its Talos description as help, lists and maps as rows, and a
  reference as its name. Comments are hidden, and what the Talos schema does not describe is shown under Other
  settings with its raw lines. A secondary button, Show raw text, shows the stored text as before. Refs ginsys/bronzeward#1270.
- The web console carries the Talos configuration schema of the supported contract as a build file, copied from the pinned machinery module and tested equal to it, with a reader that answers "no form" for a contract it has no schema for. No page uses it yet. Refs ginsys/bronzeward#1270.
- The web console's fragment editor can add a row at the end of a list, a key and value to a map, and a
  setting the fragment does not set. One press writes the whole new lines and leaves the rest of the text
  as it was. A new field the console lists as secret takes the name of a secret only. The list before
  **Save** now also names a text value that is marked only for a document embedded in it. Refs
  ginsys/bronzeward#1271.
- The web console's fragment editor shows a list as rows with Move up, Move down and Remove, and a map as rows of key
  and value with Remove, where the cluster's Talos version has a schema. A move swaps whole lines and a remove deletes
  whole lines, so comments, order and every other line stay as stored. A mark typed in the marks box follows its row when
  a row moves or goes; a mark whose row was removed leaves the marks and waits to be removed, and Save sends nothing
  until each waiting mark is decided. Adding a row or a key stays in the text editor for now. Refs ginsys/bronzeward#1271.
- In the web console's fragment editor, a field the console lists as secret shows no value box. It takes
  the name of a secret the cluster already holds, with its declaration, in the same save. *Mark as secret*
  marks any single field, and a list above **Save** names the other unmarked text values by path, so you can
  mark them. The list of secret fields does not find every secret. Refs ginsys/bronzeward#1271.
- The web console's fragment editor opens a Talos document as fields where the cluster's Talos version has a schema: a
  labelled control for each text, whole-number, yes-or-no and choice setting the fragment already sets, with Talos's
  description as help. An edit replaces the text of that one setting and nothing else, so comments, order and
  every other line stay as stored, and Save sends the same request as before. Lists, maps and settings the schema does
  not describe stay under Other settings, and an Edit as text button opens the text. Refs ginsys/bronzeward#1271.
- The web console carries the list of Talos fields that hold a secret, made from the same detection the compiler uses, with a short hand-kept table of its known gaps; no page reads it yet. Refs ginsys/bronzeward#1271.
- `bronzewardctl rule list`, `show`, `create` and `revoke` read, write and revoke standing
  approval rules; `create` and `revoke` show what they record and ask y or N. They need a server
  of API revision 23 or later. Refs ginsys/bronzeward#1318.
- The web console lists a cluster's standing approval rules, shows one rule's page with its approved
  content by name, and lets an approver revoke it; the cluster page links the list, and "approved by
  rule" links the rule's page. Refs ginsys/bronzeward#1318.
- The web console writes a standing approval rule: it offers what a release composes for the chosen
  workers, with nothing ticked at first, and sends exactly the listed, ticked revisions. An ended
  rule's badge differs from an active one. Fixes ginsys/bronzeward#1318.
- The web console has a Grants page for `admin`: the stored grants with their state, one grant, a
  form that grants a role on the whole installation or on named clusters, and revocation with a
  reason. A role held on any cluster, not only on the whole installation, now enables the console's
  control, so that a grant of named clusters can be used there; the server refuses an act on another
  cluster. Refs ginsys/bronzeward#1346.
- `bronzewardctl grant create`, `list`, `show` and `revoke` grant a role to a person on the whole
  installation or on named clusters, read the grants with their state, and revoke one with a reason;
  `create` and `revoke` show what they record and ask y or N. Refs ginsys/bronzeward#1346.
- An admin can grant a person a role for the whole installation and revoke it, through new API routes
  (API revision 27). Revoking a `warden` or `admin` grant also ends the standing approval rules that
  person wrote, even when a group mapping still gives the role. A new server command,
  `bronzeward grant-admin`, gives the first `admin`, or one when no admin can act. Grants of named
  clusters are refused, and no client command or page for grants exists yet. Refs
  ginsys/bronzeward#1346.
- Each fragment, profile and assignment revision has a number, assigned by the database as the
  revision is stored (API revision 31), and the revision lists and revision reads serve it, so a
  revision can be named "network, revision 3" and compared with another. Refs ginsys/bronzeward#1353.
- The command line prints a revision's number beside its identifier ("frv_… (revision 3)") in
  `show`, `history`, a release's sources, a draft's entries, the adoption and impact tables and the
  answers of a write; a fragment, profile or assignment head, a release's source and a draft's source
  entry carry the number of their revision (API revision 33), and a head's revisions are listed in the
  order of their numbers. Refs ginsys/bronzeward#1353.
- In the web console, a change can start from what a person reads: Edit on a fragment's, profile's or
  assignment's page, Edit what it gets on a machine's page, and New fragment and New profile on the list.
  Each asks which draft takes the change, and makes a new one only on the press that says so. Where
  the chosen draft does not change the object yet, the editor opens with what is published for it;
  where it does, with the draft's own text. New opens an empty one. Where a later read of the followed shared names gets no answer, the editor now
  says so and offers to read them again. Refs ginsys/bronzeward#1355.
- In the web console, an open draft shows what each entry changes against what is published, and says which
  entry another publication changed since, before publication refuses it. `bronzewardctl draft show` says the
  same of an open draft's entries. Refs ginsys/bronzeward#1355, ginsys/bronzeward#1352.
- In the web console, a new fragment starts as a form. Where it holds no document yet, the page lists every kind of document
  of the cluster's Talos version, by name and one line, with a search. Choosing one shows the fields it requires, and one press
  writes it; a field left empty is named and nothing is written. Add another document does the same for a second one. A kind the
  form cannot write says why and leaves the text editor. The help of a field no longer shows the characters backslash and n
  where the Talos schema broke a line. Fixes ginsys/bronzeward#1359.
- The specification now covers deleting a cluster and its records: what goes, what stays, who may do
  it, and what the person reads first. It is not built. Refs ginsys/bronzeward#1365.
- A check that says whether a published release composes the same configuration as the one applied to a machine, without opening any secret: `POST /releases/{id}/machines/{m}/equivalence-checks` (API revision 34), `bronzewardctl release compare` and a button on the console's review page. It answers same, not the same with where they differ, or cannot tell with the reason, and same is about the texts and never about what the machine receives. Fixes ginsys/bronzeward#1373.
- A `warden` can thin a machine's applied import base in a draft, `PUT /drafts/{id}/import-bases/{machine}` with the paths to remove.
  The server derives the thinner base from the applied one, keeps every reference, stores no path, and carries it to publication; it is
  refused as stale if the machine's applied base moved first. A machine whose desired base is a thinner one than its applied base
  reports `pendingConvergence`, and an `adopt` plan of such a release is refused. `GET /import-base-revisions/{id}` names a thinned
  revision's `parent`, and the equivalence check accepts a thinned base of the applied one. The command line and the web console follow in
  a later change. Refs ginsys/bronzeward#1374.
- A `warden` can thin a machine's applied imported configuration from the command line
  (`bronzewardctl import-base thin <machine> --draft <draft> --remove <path>`, which needs API revision 37) and on the page of the
  imported configuration (**Thin this configuration**: tick documents and keys, choose a draft, press once). A key that holds a
  secret reference has no tick. The draft page, `draft show` and a refused publication say, in words, when the configuration an entry
  was thinned from is no longer the applied one. No path is stored or logged.
  Fixes ginsys/bronzeward#1374.
- A person can share the settings that a cluster's machines repeat. `bronzewardctl proposal list`,
  `show` and `accept`, and the console page "Settings your machines share" (the cluster's page links
  it once two machines have a release applied), show the fragments Bronzeward proposes, with the
  machines each covers and the machines it leaves out, and put the ones a person accepts into an empty
  draft or a new one. Accepting changes nothing on a machine until the draft is published and a plan
  is approved. `list` prints no text of an imported configuration, and `show` works on a terminal
  only.
  Refs ginsys/bronzeward#1385.
- The server can propose fragments for the settings that a cluster's imported machines repeat
  (`GET /clusters/{id}/proposals`, API revision 39), each with the check's verdict for every machine
  it would cover, and a `warden` can accept proposals into an empty draft in one request
  (`POST /drafts/{id}/proposal-acceptances`). Nothing changes until the draft is published, planned
  and approved; no key is opened and no field marked secret moves. The CLI and web clients follow.
  Refs ginsys/bronzeward#1385.
- An `admin` who is a person can delete a cluster, from `bronzewardctl cluster delete` and from the cluster's page in the web console.
  Both show what the deletion removes, what stays and what refuses it now, then ask once. The cluster, its machines and its records are
  gone; Bronzeward changes nothing on a machine and removes nothing in the secret store, so the two places the cluster left there, its
  imported secrets and its stored Talos signing key, are named for the operator to remove. A first key or a draft update that meets
  the deletion now answers that no such cluster exists and says a key or a generation may remain in the secret store, where it
  answered `500`. Fixes ginsys/bronzeward#1418.
- A person can see which clusters were deleted, and by whom. The web console has a Deleted clusters page under Records, newest first, and the list of clusters names the latest deletions after a reload; the deletion page opens after a delete and says what went with the cluster and what is left in the secret store. `bronzewardctl cluster deletions` and `cluster deletion` read the same record. A page or table that names a deleted cluster or machine now reads its name followed by "(deleted)", and any other record that no longer exists "a deleted record", never an identifier. The one-shot notice that only the press itself could show is gone. Fixes ginsys/bronzeward#1419.
- The API lists and reads the records of deleted clusters, `GET /cluster-deletions` and `GET /cluster-deletions/{id}`, for a `viewer` or
  above with that role on the whole installation: who deleted each cluster and when, the cluster's and its machines' names, the number of
  records of each kind and the places left in the secret store. The `Location` a deletion answers now resolves. The command line and
  the web console follow in a later change. Refs ginsys/bronzeward#1419.
- The draft page lists, before Publish, each cluster profile that still pins an older revision of a fragment the draft
  saves, and moves that pin to the new revision in one press, so the publication is no longer refused after its 202 for a
  pin the page never mentioned. Fixes ginsys/bronzeward#1444.
- A plan change that cannot be shown now says why. The plan's diff carries `withheldReason`
  (`hidden`, `no-redacted-form`, `pending-convergence` or `unpairable`; API revision 38), and
  `bronzewardctl plan show`, a batch `apply`, the console's plan page and its Show apply step name
  that cause. A client that reads no reason
  (an older server, or a plan stored before this revision) keeps its older words. No secret and no
  path appears in the reason.
  Fixes ginsys/bronzeward#1455.
- A `warden` who is a person can get a cluster's administrator talosconfig with
  `bronzewardctl cluster talosconfig <cluster> --out <file>` or with **Download talosconfig** on the
  cluster page. The command writes the file with mode 0600, never over another one; the browser saves
  it as a download. Neither shows it, and both say that nothing revokes it before it expires.
  Fixes ginsys/bronzeward#1481.
- A `warden` of a cluster, or an `admin`, can have the API sign an admin talosconfig for it:
  `POST /clusters/{id}/talosconfigs` (API revision 40). The file is answered once, lasts 24 hours
  unless another lifetime is asked for, never past the cluster's Talos CA certificate, and each
  handout is an act. The new setting `handouts.maxLifetime` bounds the lifetime, 24 hours unless
  set. Nothing revokes a handed-out file before it expires. Refs ginsys/bronzeward#1481.
- A first key now keeps the cluster's whole Talos secrets set in the secret provider, at
  `secret/data/access/talos-secrets/<cluster id>`, which only the signer identity reads and writes;
  no route reads it yet. The first-key answer and `GET /clusters/{id}/talos-access` name the parts
  the document did not hold (`secretsMissing`, API revision 41), and a cluster deletion names the
  path among what it leaves in the provider. Add `create`, `read` and `update` on
  `secret/data/access/talos-secrets/*` to the signer's policy before upgrading: without it a
  first-key supply is refused. Clusters keyed earlier hold no set until their first key is supplied
  again. Fixes ginsys/bronzeward#1483.
- A `warden` who is a person can get a cluster's administrator kubeconfig with
  `bronzewardctl cluster kubeconfig <cluster> --out <file>` or with **Download kubeconfig** on the
  cluster page, beside **Download talosconfig** in the panel now named **Administrator access**. It
  gives full Kubernetes administrator access until it expires, whatever the cluster's role bindings
  say, and nothing revokes it. The Enter key in the hours field no longer downloads a talosconfig:
  press the button of the file you want. `bronzewardctl cluster talosconfig` now also warns that a
  file may be out when a repeat is incomplete or a Ctrl-C ends its first read, and the page says
  "1 minute" and "1 second" where it gave a lifetime's limit. After **Repeat exactly** returns a
  talosconfig that the browser will not save, the page says it reached the page, not that you did
  not receive it. Fixes ginsys/bronzeward#1486.
- A `warden` of a cluster, or an `admin`, can have the API sign an admin kubeconfig for it:
  `POST /clusters/{id}/kubeconfigs` (API revision 42). The certificate is of the group
  `system:masters`, is signed from the Kubernetes CA in the cluster's stored secrets set and is
  answered once, with the talosconfig's lifetime rules. Nothing revokes a handed-out file before it
  expires, and there is no command or page for it yet. The talosconfig handout now answers
  `malformed` for a stored CA text that holds anything but one certificate. Refs
  ginsys/bronzeward#1486.
- `bronzewardctl approve` takes several plans, `--cluster <a,b>` or `--all`, shows each plan with its
  self-approval prediction, asks one question and approves them all in one act. `--start` then starts each
  approved plan's apply. The web console has a page, **Approve plans**, that lists the proposed plans of
  the clusters you read, grouped by cluster, and approves the ones you tick in one press, with an option to
  start each apply. A plan whose change cannot be shown is listed and left unticked. Both clients need API
  revision 44 or later. Part of ginsys/bronzeward#1509.
- `POST /approvals` (API revision 44) approves the plans a `warden` was shown, of one cluster or several, in one
  act that records one approval per plan. The person needs `warden` on the cluster of each plan. If any plan cannot
  be approved, none is, and the answer names each plan with its reason. The audit trail shows the approvals under
  one act, `plan.approve-many`. Starting each apply stays `POST /plans/{id}/apply-starts`. The command and the web
  console follow. Part of ginsys/bronzeward#1509.
- A warden can give the start of an apply a time window (`POST /plans/{id}/apply-starts` takes `window` with `from` and `until`, API revision 45). The controller then commits the plan only inside the window; a plan that is still approved, with a current approval, when its window closes is not committed or sent and reads `window-closed`. A window ends in the future and by the plan's expiry. A window cannot be changed: to change one that has not opened, revoke the old plan first, then make, approve and start a new one. Refs ginsys/bronzeward#1514.
- `bronzewardctl plan apply`, `apply` and `approve --start` take `--from` and `--until` to give the start a window, and the plan page's **Start apply** and the **Approve plans** page have a start and an end field. The command shows the window in local time and UTC before its question; the pages take it in the browser's time zone and say it in both in the answer. All say that a window cannot be changed (revoke the old plan first, then make, approve and start a new one), and `plan show`, the plan page and the machine page say whether the window has not opened, is open, or closed before the plan was committed. The window bounds the commitment: a send begun just before the end can finish after it, a busy controller can miss the whole window, and every client says so. A time the clocks skip, an offset that does not exist (`+01:60`) and a web field typed in part are refused before anything is sent, and the line that repeats a lost act names the window as UTC instants. Refs ginsys/bronzeward#1514.
- A standing approval rule for an apply can carry a daily window, a start and an end time of day in a named time zone (API revision 46): the plans the rule approves are committed only inside the window (a plan committed inside it is sent at once, even after the window closes), a plan for which no window opens before it expires reads `closed` and is never committed, and a rule without a window still sends at once. The rule, the plan and the position carry the window. Refs ginsys/bronzeward#1528.
- `bronzewardctl rule create` takes `--window-from`, `--window-until` and `--window-zone`, and the Write a rule page offers a daily window for an apply rule: the plans the rule approves are committed only inside it (a plan committed inside it is sent at once, even after the window closes). `rule list` and `rule show` and the rules pages show the window, and the plan page and `plan show` say when a plan a windowed rule approved will be committed and that nobody starts it. Refs ginsys/bronzeward#1528.
- After adopting, the cluster page's next step is now "Split what you imported into shared parts", which opens the page of settings machines share; "Create draft" stays the second choice. The page shows what is common to all machines, to control planes and to workers, and a read-only "What stays on each machine"; the release page has "Check every machine", which checks each machine of the release against its applied configuration and shows a table. Refs ginsys/bronzeward#1541.
- The server now answers which document kinds a cluster's machines already set (`GET /clusters/{id}/document-kinds`,
  `kinds` and `legacy`), for the kind chooser's mark. An import base records its kinds when it is written, by the import
  and by thinning, and the read answers names only: it reads no stored copy, so a machine whose copy the caller may not
  read still counts. A kind set by a fragment or a profile does not. API revision 48. Refs ginsys/bronzeward#1543.
- A shared fragment now records the Talos version it is made for (`contract`, such as `v1.14`) on each revision. The
  first revision of a shared name must name it (`bronzewardctl fragment set --library --contract v1.14`), a later
  revision keeps it, and a cluster's own fragment has none. Fragment heads and revisions answer it. A cluster of another
  version can still adopt the fragment. API revision 47. Refs ginsys/bronzeward#1543.
- The web console's chooser for a new document now marks, as **already set**, the kinds that the imported
  configuration of a machine of the draft's cluster holds, and says so above the list. Where the read fails it says
  so and marks nothing; a server below API revision 48 is not asked, and the list stands without marks. Refs ginsys/bronzeward#1543.
- The web console's **New fragment** now opens a page that starts from a Talos version and a name, not from a cluster. The editor it opens lists that version's documents, says which version the fragment is made for, and sends that version with the first Save; where the draft's cluster is on another version it says so and refuses nothing. Refs ginsys/bronzeward#1543.
- A release that holds the same content as the one a machine has applied, differing only in how a value is quoted, no longer leaves the machine pending convergence: publication records the match per machine, and the machine read gains `contentEqual` (API revision 49). Digests, plans, drift and read-backs stay byte-based. Refs ginsys/bronzeward#1557.
- The server and `bronzeward orphans` can sign in to OpenBao with the pod's Kubernetes
  ServiceAccount token, one role per identity, so that no OpenBao token is stored: set
  `provider.kubernetesAuth` in place of the token files. Refs ginsys/bronzeward#1596.
- The setting `health.listen` starts a listener for probes: `/livez`, and `/readyz`, which answers 503 while the database does not serve this binary and, with pod sign-in, until each identity has signed in once. The Kubernetes ResourceSet sets it to `:8082`. A listener that fails stops the server as a signal does, and `serve` exits with an error. Refs ginsys/bronzeward#1597.
- Bronzeward renews the OpenBao tokens it reads from files, reads a replaced token file without a
  restart, and logs each identity's token status. Give each token a period and the `bw-token-self`
  policy; an existing token without it is logged `denied` and works until it expires.
  Fixes ginsys/bronzeward#1603.
- A Flux Operator ResourceSet template that installs Bronzeward, with an optional database and OpenBao
  and an optional route, from parameters. Refs ginsys/bronzeward#1606.
- A release builds two container images, `bronzeward` (the server) and `bronzeward-web` (Caddy and
  the web interface, which serves a renewed certificate without a restart), for linux/amd64 and
  linux/arm64, and lists them by digest in `images.txt`. Fixes ginsys/bronzeward#1609.
- Kubernetes manifests in `deploy/kubernetes/`, with an optional CloudNativePG database and an optional
  OpenBao that is unsealed by hand, its setup script and Job, and an operator page. Refs ginsys/bronzeward#1610.
- The included OpenBao can unlock itself after a restart with a key in a Secret
  (`deploy/kubernetes/options/openbao-static-seal`), with restart and snapshot restore tested. The web
  container no longer asks for an added capability. Refs ginsys/bronzeward#1610.
- A release publishes the Kubernetes deployment as a signed OCI artifact,
  `ghcr.io/ginsys/bronzeward/deploy`, under the release's tag. Flux verifies its signature from 2.8 on.
  Refs ginsys/bronzeward#1611.

### Changed
- Bronzeward is licensed under the Apache License 2.0. Release archives carry `LICENSE`, and
  `THIRD_PARTY_NOTICES.txt` says where to get the source of the listed components. Fixes
  ginsys/bronzeward#16.
- A release is now made by the shared release workflows of ginsys/.github: the version is the `VERSION` file, the changelog comes from the `changelog.d/` files, the release pull request and the tag are made by the workflow, and the checksums file now also lists the SBOM files. The licence stop stays. Refs ginsys/bronzeward#262.
- The specification states that importing a control plane configuration creates no secret generation of the cluster's Talos CA key: the import stores a typed reference to the signer's key after the signer confirms the imported value matches it, and the compiler gets a written read grant on the signer's path to render the key. Refs ginsys/bronzeward#889.
- The clients meet the setup rules of the client contract. A CLI context that signs in needs `oidc.scopes` and
  `oidc.audience`: `context add` stores `openid offline_access` when no `--scopes` is given and needs `--audience`
  (or a client configuration file that names one). A contexts file that already holds an OIDC context without
  them still loads and `context list`, `use` and `remove` still work, but every command that opens that context
  refuses with the missing field named and the line to add, before any request. The CLI now needs API revision
  10 or later for every command, and an interactive write prints its context before it sends. The web console
  shows a start mode it does not know as unknown, and `ingestWaitSeconds` in `bronzeward-client.json` sets
  how long it waits for an in-progress import. Fixes ginsys/bronzeward#1177.
- An import or drift adoption of a control plane configuration now verifies `machine.ca.key` against
  the cluster's stored Talos CA key and stores the typed reference instead of a copy of the key. A
  different key is refused `ca-key-mismatch`; a cluster with no readable stored key answers
  `talos-access-unavailable`, so supply a first key before the first import. A server configured
  without `signerTokenFile` can no longer import any control plane configuration.
  Refs ginsys/bronzeward#1191.
- Publication handles a draft's shared (library) fragment and profile entries: it moves the shared
  head and the author's cluster's adoption, refuses a release that would compose two revisions of
  one fragment name, and refuses a name a cluster would hold both as its own and as shared. No
  route creates such an entry yet. A database made from an earlier pre-release schema is
  recreated. Refs ginsys/bronzeward#1193.
- The database schema holds shared (library) fragments and profiles and each cluster's adoption of
  them, and a release compiles what its cluster has adopted. Nothing creates shared data yet. A
  database made from an earlier pre-release schema is recreated. Refs ginsys/bronzeward#1193.
- The specification now says a fragment revision records no Talos contract: the cluster that composes it supplies one,
  so a shared revision adopted by clusters on different minors is judged once per adopter, at its publication. A lab
  comparison of the secret-field lists of v1.14.7 and v1.15.0-rc.0 found no field lost. Refs ginsys/bronzeward#1212.
- A CI test compares what the Talos machinery module renders from committed inputs, so the
  dependency bot's configuration allows its patch and digest updates to merge automatically with CI
  green; a patch still needs a person's commit for the three CLI transcripts that name the library
  version. An ordinary minor or major stays behind the dependency dashboard tick and does not merge
  automatically. A security fix may merge automatically too with CI green, this test and the
  transcripts included. Refs ginsys/bronzeward#1212.
- The Talos contracts Bronzeward supports are an explicit list, apart from the version of the Talos
  library it is built with. The list holds v1.14 only, so adding a cluster, publishing and discovery
  behave as before. A listed contract newer than the library is still refused, and the Kubernetes
  version window is the cluster's contract's, not the library's. Refs ginsys/bronzeward#1213.
- A publication records on each release machine the role its compiled configuration names,
  `controlplane`, `worker` or none; nothing reads it yet, and no route serves it. The schema changed,
  so a database migrated by an earlier build is refused and recreated. Refs ginsys/bronzeward#1225.
- Connect a cluster asks the cluster's name on its first screen, and each of its two screens says which
  step it is and what it asks; the second screen's button is Connect this cluster. Refs ginsys/bronzeward#1232.
- The imported configuration explains a worker's empty CA key, the empty Fragments and Profiles lists say
  why they are empty and how to add one, and the draft and imported configuration pages show a name where
  they showed an identifier. Refs ginsys/bronzeward#1233.
- The web console's draft page is laid out in panels: a header with Publish this draft as the page's one filled button, Entries as a table with Add fragment, Add profile and Add assignment in its title bar, the opened entry's editor directly under it, then Shared names, Adopt these machines, the rendered configuration and Discard this draft, which is outlined red and alone in the last panel. The page's note shows one line with the whole note behind "What is this page?", and an imported configuration is one Open link that goes to the page that shows its text. Refs ginsys/bronzeward#1255.
- The web console's cluster page, Clusters list, Machines list and operation page use the console layout blocks: a page header with the page's one filled button, the note as one line with the whole note behind "What is this page?", the cluster's endpoint, contract and ID in a Details panel, and each table in a bordered panel with the list filters on top. The words stay. Refs ginsys/bronzeward#1257.
- The web console's Drafts and releases, Plans, Operations, Imports, Fragments and profiles and Audit pages use the console layout blocks: a page header (Create draft and Start import are the one filled button of their pages), the note as one line with the whole note behind "What is this page?", and each table in a bordered panel with the filters on top. The words stay. Refs ginsys/bronzeward#1259.
- The web console's plan page, apply page, drift page and the operation page's details and Attempts use the console layout blocks: a page header, the note as one line with the whole note behind "What is this page?", and each section in a bordered panel. Approve and Apply are the one filled button of their pages, the drift page has none, and Revoke approval and Cancel plan are outlined red in a panel of their own at the end. The words stay and every control does what it did. Refs ginsys/bronzeward#1261.
- The web console's machine page, release page and rendered review use the console layout blocks: a page header, the note as one line with the whole note behind "What is this page?", and each section in a bordered panel. The machine page's links to its plans, operations and imports and to Import this machine are outlined buttons in the header, and the two forms on it (Name this machine or Rename machine, and Change endpoint) are in their own panels with outlined buttons. The release page's Apply this release to machines is its one filled button, in the header. The words stay and every control does what it did. Refs ginsys/bronzeward#1263.
- The web console's fragment, profile, assignment, revision, dependency, import and imported configuration pages use the console layout blocks: a page header (with the identifier's detail line under the title where the page has one), the note as one line with the whole note behind "What is this page?", and each section in a bordered panel. An import is Details, Claim and Progress, with its state alerts above them; its claim buttons (Review import, Continue import, Take over import, Mark as secret, Send marks) are outlined and Abandon import is outlined red, so no claim button is the filled one. The imported configuration's Show imported configuration is its one filled button, in the Protected document panel. The words stay and every control does what it did. Refs ginsys/bronzeward#1263.
- The web console's six entry forms (Create draft, Start import, Plan new, Add machine, Enter a cluster by hand and Connect a cluster) use the console layout blocks: a page header, the note as one line with the whole note behind "What is this page?", and the form in one panel with its fields in one column and its one action at the end as the page's one filled button. Connect a cluster has one panel for each of its two steps, with its members in a table, and one for the run. Start import's Create draft and Connect a cluster's Stop are outlined. The words stay and every control does what it did. Refs ginsys/bronzeward#1266.
- The web console's recovery pages (the recovery console, the enter-recovery page and the recovery page of one operation) use the console layout blocks: a page header, the note as one line with the whole note behind "What is this page?", and a panel for each part. The enter-recovery form keeps its fields one per line with Enter recovery as its one filled button; Mark, Release, Record accounting, Exit recovery, Revoke identity, Take over and Resolve as cancelled are outlined, since which one comes first depends on state. The words stay and every control does what it did. Refs ginsys/bronzeward#1268.
- In the web console's fragment editor, **Go to field** after a refused **Save** now stays in the fields: it
  moves to the field the refusal is about, or to its *Other settings* row, and opens the text only where the
  fields have no place for it. After a change to the text, a refusal that names a place moves nothing in
  the fields and asks to save again. Refs ginsys/bronzeward#1271.
- The disposable test identity provider and its login page now run ZITADEL v4.20.6 (both images pinned by digest) instead of v4.19.5, which carries the upstream login flaw that let a first-factor session enrol an authenticator without the second factor. This changes the test fixtures only. Refs ginsys/bronzeward#1274.
- Qualified the Talos v1.14.7 machinery module, talosctl and node image against the pinned
  v1.14.5 as research evidence only: no pin or supported version changes. Refs ginsys/bronzeward#1275.
- The Talos machinery the compiler links, and the `talosctl` and node image of the test fixture, move from v1.14.5 to v1.14.7. The renderer's contract stays v1.14 and a published release now records machinery v1.14.7. The one change in the module, the provider name written for an AES-CBC etcd key, sits in code no shipped binary reaches. Refs ginsys/bronzeward#1285.
- The roles are a ladder, `viewer`, `author`, `publisher`, `warden` and `admin`, each including
  those below it (API revision 25, which both clients now require). `warden` replaces `approver`, and
  `recovery-admin` folds into `admin`, which also approves. `auth.roles` refuses `approver` and
  `recovery-admin`, naming the replacement, so move their groups to `warden` and `admin`. A person
  needs `warden`, no longer `author`, to import, record inventory, supply a cluster's key or read
  whether one is held. The database schema changed in place: create existing databases again.
  Refs ginsys/bronzeward#1334.
- An `admin` can now grant a role on named clusters (`POST /grants` with `clusters`), and a group in `auth.roles` can give a role on named clusters (API revision 32); `GET /identity` lists the clusters where a person holds more than their installation-wide roles (`clusterRoles`). Breaking configuration change: each `auth.roles` entry is now `{group: <name>, installation: true}` or `{group: <name>, clusters: [cl_...]}`, and the server refuses a file that lists group names alone, naming the entry. To keep a role as it was, rewrite `warden: [bw-approvers]` as `warden: [{group: bw-approvers, installation: true}]` for every group of every role before you start the new binary. Refs ginsys/bronzeward#1346.
- The command line and the web console now confirm the epoch with `GET /identity`, which needs no
  role, instead of `GET /recovery`. A person who holds roles on one cluster only can then have a
  write repeated after a lost answer, as before. `bronzewardctl status` and the recovery banner show
  what they can without `GET /recovery` for such a person. Refs ginsys/bronzeward#1346.
- Every route above `viewer` that writes or acts now checks the caller's role on the cluster the request
  touches, so a person who holds a role on one cluster (a stored grant of clusters, which nothing can
  write yet) is admitted there and refused on any other; a lost `warden` role ends a rule only on the
  clusters where it was lost, and a library entry needs `author` installation-wide. Refs ginsys/bronzeward#1346.
- A list now holds only the rows of the clusters its reader may read, each page filled from them, and the
  adoption reads, a draft's impact and the refusal of a duplicate machine identity key leave out other
  clusters' names, so a person who holds a role on one cluster (a stored grant of clusters, which nothing
  can write yet) sees that cluster's rows and nothing of another's. A person with a role installation-wide
  sees every row, as before. Refs ginsys/bronzeward#1346.
- A read of one resource, and the read of a list under one resource, now needs a role on the resource's
  cluster, so a person who holds a role on one cluster (a stored grant of clusters, which nothing can
  write yet) reads that cluster's resources and is refused another's. A shared fragment or profile, the
  server and the principals' names are read with a role on any cluster; the lists, the dependency reads,
  the acts and the recovery read are unchanged. Refs ginsys/bronzeward#1346.
- A person's roles now come from stored role grants as well as from the mapped sign-in groups,
  though no route or command writes a grant yet. The database schema changed: recreate the database.
  Refs ginsys/bronzeward#1346.
- The web console's page for a cluster now says where the cluster stands and what to press next: a path strip the
  first time, one next step, counts that filter the machines, one state per machine and no identifiers. A machine's
  page shows the same state and next step under its title. The cluster page now reads the releases and each machine's
  position. Refs ginsys/bronzeward#1352.
- The web console now shows a machine's configuration as sections of key and value, with each secret as a badge and the
  text one press away: on the machine's page as "Configuration it would receive" (its Desired release's review, read once
  for that release) and on the release review in place of one block of text. It reads a release's redacted text with the
  parser of an imported configuration, adds no route, and shows what the contract's schema does not describe under Other
  settings. Refs ginsys/bronzeward#1352.
- The web console's page for one draft now says where the draft stands: a state badge, its four steps (Change, Publish, Approve, Applied), one next step, and, for a published draft, the release built from it and where each machine of that release stands. A published or discarded draft no longer lists its entries as pending or offers to publish it, and the publish panel is part of the draft's page, which `/publications/new` now opens. A refused publication for a profile's pin names the profile and the fragment. The page shows no revision number and, in its own parts and links, no identifier, also as hover text; the embedded editors still show a pinned revision shortened until revision numbers reach the web. Adopt and Publish hold each other while one runs. Refs ginsys/bronzeward#1352.
- The web console's plan list groups plans into Needs you, Waiting for Bronzeward, Ran and Will not run, and a plan's page shows its state, the next step and, for a committed plan, what its operation did, with no Cancel plan or Revoke approval once the operation has ended. Refs ginsys/bronzeward#1352.
- The web console's page of a committed plan now follows the plan's operation until it ends, so its badge no longer says "Running" after the operation ended, and its next step, result and the Cancel plan and Revoke approval buttons change with the badge; the end of a finished connect run points at the cluster's page. Refs ginsys/bronzeward#1352.
- In the web console, the draft list shows the open drafts first with what each holds and its next step, and a published
  one names its release where that is found; the release list and the release page say where the release's machines stand, and the page what
  to do next; the apply page says how many machines are applied and how many wait after Apply. Refs
  ginsys/bronzeward#1352.
- The web console's pages say three states they used to hide or word thinly. The cluster's badge on the cluster page and in the Clusters list now leads with a machine whose state was not read ("1 not read"), as the next-step bar already did, so a known change on another machine shows in the counts and on its own row until the read answers. A published draft's steps show "Approve (waits for a selected release)" where a machine has no selected release and no machine has a plan to approve, a release to apply or an adoption to do (a machine not read still comes first); where one does, Approve stays the current step. Where the server withholds the change of an apply plan for an adopted machine whose first apply has not converged, and has not hidden it from the reader, Show apply and the plan page say the machine still runs the configuration read from the node and later changes may be shown once the first apply has converged. Refs ginsys/bronzeward#1352.
- The web console shows a line of links above the title of every page that is not a top-level list, such as Clusters / orchard / Machines,
  built once for all of them; the draft page now names its cluster. The imports list has a Next step column and the import page a next-step
  bar, saying whether to review, continue, take over or abandon the import. Refs ginsys/bronzeward#1352.
- The web console's plan page no longer tells a warden to read a change that cannot be shown: it says nothing is left to read and that a warden decides whether to approve the plan without the change, or cancels it. The cluster page and the Clusters list keep each machine's state, count and endpoint when the drafts or the releases could not be read, and say which read failed instead of naming a step. Refs ginsys/bronzeward#1352.
- The web console has a Dependencies page in its navigation (what each outside thing is, where it is kept, its version, its state and the releases that need it), and Fragments and profiles no longer lists the dependencies. The Audit page says each act in words (when, who and their role, what was done, to what, through which route) and the Operations page says what each operation did, with its result and error as named fields. None of these pages shows an identifier. Refs ginsys/bronzeward#1353.
- No page of the web console shows a Bronzeward identifier any more: not in a heading, a list, a detail line, a `title` or an `aria-label`, and not in a message. A link whose name is not read says "name unavailable"; a release, plan or operation whose title cannot be built says what it is and its date; the detail lines with Copy, the Identifier columns and rows, the epoch and request numbers and the act and attempt identifiers are gone (an attempt keeps its sequence number), and the refusal's reference is only copied. A test mounts every page route on identifier-rich bodies to keep it so. Refs ginsys/bronzeward#1353.
- The web console says "revision 3" wherever it names a fragment, profile or assignment revision (revision
  lists, a head's current revision, a release's sources, provenance, rules, the plan page's assignment,
  pins and the pin refusals) instead of a shortened identifier, and needs API revision 33. A write
  conflict no longer prints the draft's counter, and an entry changed against its base says "changed".
  Refs ginsys/bronzeward#1353.
- The console's Recovery page now chooses the identity to revoke by name instead of asking for its
  identifier. The server answers the list to an `admin` (`GET /identities`, API revision 50); against
  an earlier server the page offers revocation by issuer and subject alone. `bronzewardctl identity
  revoke` is unchanged. Fixes ginsys/bronzeward#1397.
- The Clusters list shows each cluster's state, machine count and next step beside its Kubernetes endpoint, with no Talos cluster ID; the root address now opens it, and the navigation groups are Work, Configuration and Records. Fixes ginsys/bronzeward#1408.
- A release review's provenance table names the fragment, profile or assignment each secret reference came from, with its revision
  number ("Fragment office-labels, revision 3"), in the source column and in the "overridden by" entry. A name that is not read or
  not safe says so, and no identifier is shown. Fixes ginsys/bronzeward#1409.
- The server and `bronzeward orphans` now send every OpenBao request in the namespace set by the new
  `provider.namespace`, which defaults to `bronzeward`: the default changed from OpenBao's root
  namespace, so a deployment whose `secret/` and `transit/` mounts are in the root must add
  `namespace: ""` to its configuration. A read that finds a missing namespace or mount is now an
  error, not an absent secret. Fixes ginsys/bronzeward#1450.
- When the outcome of a `bronzewardctl` write is unknown, the block ends with one command line that
  repeats the request, in place of the flags to add to the same input. `apply` and `cluster onboard`
  print the command that carries the run on. `--endpoint`, `--talos-endpoint`, `--kubernetes-endpoint`
  and `--iss` refuse a value with userinfo (`@`), so no printed command holds a password typed in an
  address. Fixes ginsys/bronzeward#1472.
- A person's approval of an apply plan no longer sends it. The plan reads approved and waits until a
  `warden` starts its apply: **Start apply** on the plan page, `bronzewardctl plan apply <plan>`, or
  `POST /plans/{id}/apply-starts` (API revision 43). The web apply page and `bronzewardctl apply`
  approve and then start. A standing rule's approval and an adoption need no start. Scripts that
  call the approval route must call the start route after it. The web client and `bronzewardctl` of
  this version need a server of this version. Fixes ginsys/bronzeward#1487.
- The Talos machinery the compiler links moves from v1.14.7 to v1.14.8. The renderer's contract stays v1.14, the rendered test configurations do not change, and a published release now records machinery v1.14.8. Refs ginsys/bronzeward#1532.
- The Talos machinery the compiler links moves from v1.14.8 to v1.14.9. Its validation no longer quotes a cluster secret that is not base64 in its message. The renderer's contract stays v1.14, the rendered test configurations do not change, and a published release now records machinery v1.14.9. Refs ginsys/bronzeward#1532.
- The web console's draft page is a short list: each entry has an Open link to an editor page of its own, with "Back to the draft" at the top, and the list now names the machines each entry reaches. What the draft changes and its shared names are on a Change step, and Adopt these machines, Publish and Discard on a Publish step; the old `?edit=` address opens nothing. An assignment that selects nothing reads as a sentence, the empty Fragments and Profiles lists point to the page's New buttons, and the choice of a draft says a change is first collected in a draft. Refs ginsys/bronzeward#1542.
- The web console's fragment form now says in plain words who gets a fragment (only a machine whose assignment selects it; saving sends it to no machine), what its layer does (its place in the merge order, with a line for the chosen layer) and, for a new fragment, when to share it as Shared (library). A new fragment's document kinds stand under group headings (Network, Kubernetes, Disks and volumes and so on), and a search hides a group with no match. Marking the kinds the cluster's machines already set is not in this change. Refs ginsys/bronzeward#1543.
- With no open drift, the web console's machine page and `bronzewardctl machine show` say of a release
  equal in content that it holds the same settings, written differently, and that nothing needs
  applying, instead of saying it carries the applied configuration unchanged. The release review page
  says so too where no plan or operation is open on the machine. Refs ginsys/bronzeward#1557.
- Several servers on one database now start at most one drift check of each machine per `execution.driftInterval` between them, not one each. The initial schema gains a column for it, so a database from an earlier build must be installed again. Refs ginsys/bronzeward#1597.
- A server no longer takes over other servers' running applies when it starts. Each serving process registers and renews itself in the database, and another takes its applies over only once it has itself seen that registration lapsed for one of the stopped server's leases: about two leases after its last renewal where the other server is already running, one lease after its start for a replacement started once that registration had expired. The initial schema gains the registrations, so a database from an earlier build must be installed again. Refs ginsys/bronzeward#1597.
- A release is refused unless it adds a migration, names the previous release's schema version, and
  neither `bronzewardctl` nor the console declares a minimum API revision above the one the previous
  release's server serves. Refs ginsys/bronzeward#1598.
- A stopping server waits for a send to a machine in flight and records the answer, for at most
  `execution.maxTransportDeadline` plus 15 seconds; a second signal ends it at once.
  Refs ginsys/bronzeward#1598.
- CI runs the command line and the web console of two releases against each other's server, as
  they run during an update without a stop. Refs ginsys/bronzeward#1598.
- `bronzeward migrate` runs while servers of the previous release serve: the database records the
  lowest release that may still use it, `migrate` ends the sessions of older servers and refuses a
  skipped release unless `-servers-stopped` is given, and a server starts on a newer schema that
  still admits it. A database made before this change is recreated. Refs ginsys/bronzeward#1598.
- The upgrade page describes the update without a stop as the way to upgrade from the first
  published release on: when a stop is still needed, how far back a roll back goes without a
  restore, and what a session pooler must do. Fixes ginsys/bronzeward#1598.
- The web files of a release include the previous release's, so a page that is already open keeps
  working during an update; a missing file under `/assets/` answers `404`, and a page whose file does
  not load reloads up to three times, then says so. A host other than the shipped `Caddyfile` needs
  the same `404` rule. Refs ginsys/bronzeward#1598.
- The OpenBao setup script has `--dry-run`, and its guide is for an OpenBao you run yourself: your own
  login, with the rights in `operator-rights.hcl`, and no root token. A read that is refused or gets no
  answer now stops the script, and so the setup Job, which then retries; before, it was taken for
  something not there yet and the script went on to write. Refs ginsys/bronzeward#1612.

### Fixed
- After the page reloads for a new server epoch, keyboard focus that was on a control of the page goes to the page's main instead of falling to the document body; a field being typed in keeps its focus. Refs ginsys/bronzeward#1121.
- A machine's link on the operation page is no longer replaced when the machine's name is read, so keyboard focus on it stays. Refs ginsys/bronzeward#1121.
- The machine's link on a release review is no longer replaced when the page reads the machine, so keyboard focus on it stays. Refs ginsys/bronzeward#1121.
- A release's source and revision links are no longer replaced when the page reads what they name, so keyboard focus on them stays. Refs ginsys/bronzeward#1121.
- The apply page and `bronzewardctl apply` leave out a machine whose waiting plan is another release's, with the reason, and send nothing for it; the apply page reads each machine's line from its position only, reads the rows again only while a machine waits or applies (after either button), and the machine page says who prepared the plan it shows. Fixes ginsys/bronzeward#1159.
- The web console's progress watch no longer fails during a short server outage: it reads the operation again, with the same backoff as the command-line client, until the server answers or the watch ends, and a refused or unavailable read of the last events of a finished operation reads the operation again. A failed watch on the operation page now also says that the server's event times were not read. Fixes ginsys/bronzeward#1173.
- `bronzewardctl` follows an operation through a server restart or outage as the client contract says: a write whose answer shows a new epoch is followed by a read of the server, a watch of a finished operation ends when its events list is empty at the operation's epoch, the pause between two watch attempts ends within 250 ms of the watch ending through `--timeout`, and a watch keeps asking again through a refused server certificate instead of ending at once. Refs ginsys/bronzeward#1175.
- The web console's progress watch now ends within a quarter of a second when the page stops watching, also while it waits between two attempts or between two retries of an events page read; before, those waits ran on for up to 30 seconds. A watch that ends after a dropped connection on the last events page of a finished operation now says so. Refs ginsys/bronzeward#1175.
- Refusals and errors now read as the client contract says in both clients. The command line quotes a redirect address and a machine name the same way as every other remote value, refuses a request body over the server's 1 MiB limit before sending anything, treats a refusal of a plan cancellation by someone other than its creator as a known refusal after an unclear earlier attempt, and gives the next step for each failed operation. The web console no longer sends a content type with a delete, shows the draft's current revision and state when a publication is refused because the draft changed, and shows a repeated refusal alone, without the success wording. Fixes ginsys/bronzeward#1176.
- A CLI write that is refused before it is sent (a repeat for another principal or epoch, a write whose reads are
  of another epoch, a refusal of the server's start mode or revision) no longer prints `sending <route>.` first. The
  line now comes just before the first attempt, so it appears only for a write that is sent. Fixes ginsys/bronzeward#1177.
- A publication is now refused as stale input when another publication gave a covered machine its
  first assignment after it was compiled. Before, it could remove a fragment that assignment selects
  and drop the assignment from the machine's desired configuration. The publication side of adopting
  and dropping a shared fragment or profile is in place; no API route writes either yet.
  Refs ginsys/bronzeward#1193.
- A fragment keeps the layer it was published in: an update in another layer, and the publication
  of one, are refused. Before, the update was accepted and its publication failed on a database
  constraint. Refs ginsys/bronzeward#1193.
- A publication that meets an error which is a function of stored data (a stored source ingestion no longer accepts, a stored mode, a machine's records, the build's machinery record) now ends the operation `failed` with `500 internal-error` on its first claim, instead of being claimed again until a person enters recovery mode; the draft takes edits again. Errors of the database, the clock and the context, and a provider error that is no refusal, still leave the job to its lease. Refs ginsys/bronzeward#1231.
- Publication no longer compares a node name the configuration review hides: a hostname redacted because its text equals a secret value is not refused as clashing with another machine of the release, so the refusal no longer tells whether a guess equals that secret. Such a clash now passes publication. Fixes ginsys/bronzeward#1238.
- Publication refuses a configuration whose review cannot be produced with text that names the review, no longer the kubelet image, and the specification and the API description say that no release carries a withheld review. Refs ginsys/bronzeward#1239.
- A command that meets a failed system credential store now stops with the store's error before any sign-in starts, with or without `--no-input`, instead of starting a sign-in that lasts for one process. `login`, `logout` and `context remove` are unchanged. Refs ginsys/bronzeward#1240.
- The web console's Discard draft no longer asks through a browser dialog: the draft's page now says, above the button, that the press records that the draft is discarded and can no longer be published, and one press discards it. Refs ginsys/bronzeward#1241.
- The web console's Shared names block on a draft now lists a shared fragment or profile whose head was removed when this cluster still follows it, says in words that the name was removed and that the cluster keeps its revision, and offers Stop following; a removed name this cluster does not follow stays out of the list. Refs ginsys/bronzeward#1242.
- An operator's abandonment of an ingestion whose claim lapsed while the request waited for it is
  refused `409 conflict`, instead of answering 200 and writing the abandonment. Refs
  ginsys/bronzeward#1247.
- The web console's plan page no longer enables Cancel plan for a publisher who did not create the
  plan, which the server refuses. The control then shows the missing roles, and for a publisher also
  says that a publisher cancels only the plans it created. An approver or recovery-admin keeps the
  control on every plan. Refs ginsys/bronzeward#1247.
- The web console's fragment editor no longer keeps its record of the document a Save or Remove
  sent once that write can no longer be repeated. The editor's own shown and saved text is
  unchanged. After the answer, a document edited and then restored counts as changed, so Go to field
  in the form asks to save again. Refs ginsys/bronzeward#1247.
- `bronzewardctl` now tries to revoke a refresh token that the identity provider did not rotate,
  waiting at most 10 s, and `-v` names the proxy that requests to the identity provider go through.
  Refs ginsys/bronzeward#1247.
- `bronzewardctl` refuses a server below its minimum API revision before it looks a machine name up
  for a write, and refuses a repeat that gives a machine by name instead of its ID, in `drift adopt`
  too. Refs ginsys/bronzeward#1247.
- `cluster onboard` sends no further write once any answer of the run showed another epoch, also
  where a later answer showed the first one again, and `context add --from` on a file with no
  audience now names the flags to give by hand instead of `--from`. Refs ginsys/bronzeward#1247.
- The database refuses a change of a machine's platform, and an import that removed a filled
  hostname locks the machine before the draft. A database created by an earlier build is recreated.
  Refs ginsys/bronzeward#1247.
- In the web console, a sign-in that has to be renewed while an editor holds unsaved text no longer
  starts a redirect into the browser's leave dialog. The page says so, names the editor and sends
  nothing until you press **Sign in again**. A redirect that the leave dialog stopped no longer
  leaves its stored sign-in entry behind once you use the page again. Refs ginsys/bronzeward#1247.
- A plan for which the controller recorded no use-time check no longer passes the commitment or
  attempt comparison: nothing is committed, and an attempt is refused. Refs ginsys/bronzeward#1247.
- Connect a cluster says on its second screen, before the press, when the cluster is already recorded:
  it links to it, says the typed name does not replace the recorded one, that the recorded name and
  Kubernetes endpoint stay, and that the first key is supplied again. Both forms of the screen now say that only members that
  answered and reported a platform are recorded. The imported configuration's Details text is true of
  what the page shows, and the Dependencies table shows each object once, with its version in its own
  column. Fixes ginsys/bronzeward#1302.
- `bronzewardctl` sends a write you confirmed with `y` only as the person signed in when you answered. If another process signed somebody else into the context meanwhile and the client takes that sign-in up, no confirmed write is sent as that person: one not yet sent is refused, and the command says who confirmed, who is signed in now and how to sign in again. This holds for a single confirmed write and for each write one `y` covers: the approvals and starts of `apply`, the act and starts of `approve --together --start`, and the draft and acceptance of `proposal accept`. Refs ginsys/bronzeward#1312.
- `context add` now refuses a context name that a printed command could not name, such as one with a
  control character, and says which character to leave out. A contexts file that already holds such
  a name loads as before. Refs ginsys/bronzeward#1312.
- Every command that `bronzewardctl` prints for you to run next names the context the run used (`bronzewardctl --context <name> ...`), so it reaches the same server when the current context has changed since. The command fields of `-o json` and `-o yaml` output carry `--context` too. A composite run (`drift adopt`, `cluster onboard`) now stays on the context it started with, also when the current context changes while it runs. Refs ginsys/bronzeward#1312.
- The web console's form for a standing approval rule shows the expiry on one line, with a narrow
  number field and the estimated end after it. Refs ginsys/bronzeward#1318.
- Admin actions, freeze and unfreeze now check the actor's stored grants again before they commit, so
  a grant revoked while the request waits stops it. Refs ginsys/bronzeward#1346.
- The web console's apply summary no longer stays out of sight when its position reads take longer than the page's five-second wait between rounds. "Show more" on the release list keeps the answers it has and reads only the machines it has none for, so the rows already shown keep their state, and a release stands as soon as its own machines, and the plans their operations name, have answered. A second proposed plan on a machine whose first apply is being performed no longer says it is the first apply. The Imports list's Next step moves when a lease lapses, without a read of the list. Refs ginsys/bronzeward#1352.
- In the web console, a staged detachment is worded as not yet done, and the cluster page says when a plan waits for
  another machine's hostname and takes a new reading of its machines' positions only once all of them have answered.
  Refs ginsys/bronzeward#1352.
- `fragment adoptions` and `draft impact` read a revision body for each revision they name only for the table, where the number is printed: `-o json` and `-o yaml` print the answer as served and read nothing more. The answer of `fragment set` says "saved in draft <draft> as <revision> (revision n); draft revision m" with one pair of parentheses. Refs ginsys/bronzeward#1353.
- In the web console, the profile and fragment pickers of an assignment and the fragment picker of a
  cluster's profile now offer each shared name the cluster follows, unless the draft stops following it,
  and each shared fragment or profile the draft adopts or edits. A followed name stands at the revision
  the cluster follows, unless the draft or the cluster's own fragment or profile of that name comes
  first. A shared name that the cluster does not follow and the draft neither adopts nor edits is not
  offered. Before, the console's pickers did not offer a followed shared name. The assignment
  editor also shows a name that holds control characters as not shown. Refs ginsys/bronzeward#1355.
- Connecting a cluster whose control-plane nodes share a virtual IP records each node at its own
  address, whatever order the cluster lists them in. Where Bronzeward cannot tell a node's own address
  from the shared one, it records nothing for that node and asks: the Connect page shows a choice with
  no address preselected, `bronzewardctl cluster discover` prints no ready `machine add` line for it,
  and `cluster onboard` stops before any write until each such node has a
  `--machine-address <node ID or hostname>=<ip>`. An onboarding that finds a node already recorded at
  another address says so and changes nothing. API revision 29, which both clients now require.
  Closes ginsys/bronzeward#1356.
- A save written from an older reading of a shared name no longer adopts or edits over a newer adoption. An adoption
  entry, an adoption removal, a detachment and a shared edit now name the revision the cluster's adoption held when
  their author read it (`adoptedRevision`, `bronzewardctl --following`; the web pages send the revision they show) and
  are refused when that is no longer the one the cluster follows. API revision 30, which both clients need: a client
  that names no revision can no longer write over an adoption another publication moved. Refs ginsys/bronzeward#1366.
- A save written from an older reading no longer replaces a change published since. A draft's first write of a
  published fragment, profile or assignment, and every write of a shared one, now names the revision its author
  read (`baseRevision`, `bronzewardctl --base`; the web editors send the revision they show) and is refused when
  that is no longer the published one. API revision 28, which both clients need: a client that names no revision
  can no longer write over a published name. Refs ginsys/bronzeward#1366.
- Connecting a cluster no longer says a machine's address changed when it was recorded in its
  IPv4-mapped IPv6 form, such as `[::ffff:10.0.0.1]:50000`, and the run reads the plain `10.0.0.1`
  (or the reverse): both `bronzewardctl cluster onboard` and the web Connect page compare the
  address as its IPv4 form. A different address still reads as changed. Fixes ginsys/bronzeward#1382.
- Accepting proposed shared fragments no longer refuses a fragment's name for a profile that no machine
  of the cluster selects, because such a profile composes nothing. Reading the proposals no longer
  turns a refusal of the request itself, such as a query it does not take, into a "could not finish in
  time" answer when the time had also run out.
  Refs ginsys/bronzeward#1385.
- A server sentence in the web console shows the kind of thing in place of an identifier also where the
  sentence is long enough to be cut, in the title of a problem code the console has no words for, in a
  failed publication's message, in a plan refusal and in an operation's cause. Start import tells apart drafts whose titles differ
  only in spaces, and the release option of a new rule reads "from a draft" and says when a publisher's
  name was not read or is not shown. Fixes ginsys/bronzeward#1399.
- In the web console, "Publish this draft" and "Adopt these machines" stay off on a draft page opened again while a
  publication of the draft is still queued or running: the page reads the server's publications, says why, and reads
  them again until the server says the publication has ended. Two presses of "Adopt these machines" before the page
  renders again start one adoption, not two. Where the publications cannot be read, both buttons are offered and the
  server's refusal says why a write is not taken. Fixes ginsys/bronzeward#1402.
- The web console's draft page reads the draft again when Publish is refused because the draft is no longer open (a publication that ended
  after the page read the draft), so the page shows its state at once. Publish is offered again when the progress of an accepted publication
  could not be read, and Adopt stays held after a publication that named no operation. Refs ginsys/bronzeward#1402.
- The web console now judges each control on the cluster of its object. A person who holds a role on
  one cluster only sees the controls of that cluster enabled; on another cluster, and for an act
  that needs the role on the whole installation (writing the shared library, entering a cluster), the
  control is disabled with the role that may press it. Until now a role held on any cluster enabled
  the control everywhere, and the server refused the act on another cluster when the person lacks the
  needed role there. A control with no cluster yet (a list's entry button) is still offered for a
  role held on any cluster, and a form that chooses its cluster follows the one chosen. Fixes
  ginsys/bronzeward#1404.
- The equivalence check says that a key is touched, not that a side does not compose, for a fragment that writes a key's field and also holds a whole-number float such as `1.0`; and it compares a fragment that writes beside a key where a key that is not a string, such as an unquoted `true` or a number, stands next to it, instead of answering that it touches the key. It also reads less: it no longer selects an import base's text or the live shared heads that its answer does not use. Fixes ginsys/bronzeward#1427.
- An open draft's comparison no longer says another publication changed an entry when the draft was published, or changed, while its counters were read; no longer tells a shared removal to "remove it again" where the editor offers no Remove; and says "No difference from what this cluster follows." for an adoption of what the cluster already follows. Fixes ginsys/bronzeward#1432.
- The fragment page no longer sends a reference declared at a version below 1: Save names the reference and sends nothing. A whole-number
  field that holds a line or paragraph separator names the separator, and the legacy document's first setting names the setting
  (for example `extraTags`) instead of "the setting". Fixes ginsys/bronzeward#1443.
- The shared-settings page and `bronzewardctl proposal` commands: the command `proposal list` points to
  can be pasted as printed and names the cluster by identifier; the proposals are still shown, as counts
  and with no machine identifier, when the machine names cannot be read, and with the draft choice off when the
  drafts cannot be read; the page reads a draft it made again before using it; and a draft creation with
  an unknown outcome says how to recover.
  Refs ginsys/bronzeward#1473.
- `bronzewardctl` sends nothing when the revision the server's answer resolves a name to is not one
  revision ID: `profile set`, `fragment adopt` and `profile adopt` could send it and print a repeat
  command that did not repeat it. Fixes ginsys/bronzeward#1475.
- On **Approve plans**, a start that is refused, or left unknown, after you left the page now shows as a notice at the top of every page, naming the plan by its machine and keeping the server's refusal, until you dismiss it. Show current state opens the plan, where you can start it again with a window that holds. Before, a refusal such as a window that had ended while the approval was unknown was dropped and nothing showed it. Fixes ginsys/bronzeward#1530.
- A takeover that keeps failing no longer holds back the takeover of the other applies a stopped server left: the one that failed is tried after them. Refs ginsys/bronzeward#1597.
- A release can finish: the release workflow passes the two App secrets to the shared workflow, and a
  pull request that changes only `VERSION`, `CHANGELOG.md` and changelog fragments runs fewer checks,
  so the release waits on less for its own pull request.
  Refs ginsys/bronzeward#1611.

### Security
- Before it sends a configuration, Bronzeward now checks the node's identity again on the
  connection that sends it, and never reconnects that connection. An address that moved to another
  machine after the earlier check, such as a shared virtual IP, gets nothing. This one connection
  ignores an `HTTPS_PROXY` set for the server. Refs ginsys/bronzeward#1356.
