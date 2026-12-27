# Journey: import a machine's configuration under review, and adopt it

**You want** to bring a running machine's configuration into a draft, mark any secret the schema did
not recognise, and then adopt the machine so it can be managed. The import is **protected**: its
text may hold secrets, so it is shown in one place and kept nowhere.

**You need** the `warden` role, signed in as a person, to import, review and mark. Publishing and
creating the plan need `publisher`, which `warden` includes, and approving it needs a person with
`warden`. One warden can do every step. An automation token cannot import, review or approve.

You also need a recorded machine and an open draft for its cluster: see
[the inventory](inventory.md) and [editing](editing.md). Words such as import base, plan and
approval are in [the word list](terms.md).

An import of a control plane also needs the cluster's first key
([connect a cluster](connect-a-cluster.md)) and a server with the signer identity configured
(`signerTokenFile`, or the `signer` role of [pod sign-in](../README.md#pod-sign-in)). Its
`machine.ca.key` is compared with the stored key and is not copied: the draft holds the reference
`talos/ca-key` in its place.

The `text` blocks and quoted messages on this page are read from the source. This page does not
claim that a run printed them.

## Command line

```bash {.bw-run .bw-db}
bronzewardctl import start --machine <machine> --draft <draft> --review
```

```text
Import <id> started (operation <id>). Staging: encrypted. Review: requested.
Paused for review (generation 1, expires <time>).
Review it, then continue it, or abandon it:
```

`--review` needs encrypted staging and pauses the import before anything reaches the draft.

**Review.** `import review <import>` shows the staged document and then reads marks. It works only
on Linux (on another system it refuses, and reads and sends nothing: use the browser review below)
and only when standard input and output are a terminal, and it has no `-o json`, `-o yaml`, save or export
form: the client writes the text nowhere else. It begins with the notice "protected review: this
client writes it nowhere but this terminal. Terminal scrollback, session recording and screen
capture are outside its control." The review is an interactive pager, so this step is not a marked
block. At the prompt "Mark a value as secret by its path, one per line; empty line to finish:" type
each path; an empty line ends it. A mark is refused with the rule and its position, never its path.
The import then pauses again with a new generation. Review again, or continue.

```bash {.bw-run .bw-db}
bronzewardctl import continue <import>
```

```text
Import <id> released into draft <draft> (revision N), import base <id>.
```

`continue` releases the import into the draft. The draft's revision moves, and the client keeps
the draft's ETag for later writes.

## Web

Steps:

<!-- bw-web-steps: protected-import -->

1. Open the list of imports and press **Start import**. Choose the **Machine:** and the **Draft:**
   (**Create draft** is beside it if the cluster has none open). Under **Source**, choose **Read from
   the machine**. Under **Staging**, choose **Encrypted staging**, and tick the box that pauses for
   review before the draft changes. A review needs encrypted staging. Press the form's **Start
   import** button. The form then names the import and says it started.
2. When the import is paused, open its page. Press **Review import** (needs `warden`). The
   **Protected review** section shows the document.
3. For each value that is a secret, press **Mark as secret** beside its path. Press **Send marks**.
4. Press **Continue import** to release the import into the draft. **Abandon import** discards its
   staged input instead.

## When it does not go through

| You see | What it establishes | What to do |
|---|---|---|
| Command line: "…The draft changed after this import started, so the import was not applied and its claim is abandoned. Read the draft's current revision, which keeps its ETag, then import again:" (exit 4) | Another write moved the draft while the import ran. The import applied nothing. | Run the `draft show` the message prints, then `import start` again. The server keeps no marks: add `--file` or `--marks` again if you used them. |
| "This client did not start import `<id>`, so it keeps no ETag of draft `<draft>`. Read the draft before writing to it:" | The client has no version of the draft to send, because it did not start the import. | Run the `draft show` the message prints, then write. |
| "…its staged input could not be decrypted (resume-failed …)" | The import was not applied. Its claim stays held until its lease lapses. | Read its lease with `import status`. Once it lapsed, `import takeover` it, or `import abandon` it. |
| Command line: "…its claim is … and its lease lapsed … ago, while operation … still runs: the outcome is unknown." (exit 3) | The claim's lease lapsed while its operation is recorded as running. The client cannot say that the runner stopped, and the outcome is unknown. | Read it again later with `import status`. A lapsed lease allows `bronzewardctl import takeover <import>` to resume it, or `import abandon`; an import with transient staging cannot be taken over. |
| A control plane's import fails `talos-access-unavailable` | The server did not get, or could not check, the machine's configuration with the cluster's Talos access. Causes include: no readable first key is recorded for the cluster, the server has no signer identity or its signer could not use OpenBao, or the machine did not answer, refused the read or sent a configuration the server could not decode. Nothing of the import is kept. | If no first key is recorded, supply it ([connect a cluster](connect-a-cluster.md)); otherwise ask whoever runs the server. Then import again. |
| A control plane's import fails `validation-failed` with the rule `ca-key-mismatch` | The machine's `machine.ca.key` is not, byte for byte, the key of the cluster's latest first key. Nothing of the import is kept. | Check that the machine belongs to this cluster, and which first key was supplied last, then import again. |
| Web: the buttons **Continue import**, **Take over import** and **Abandon import** | The page offers only the ones the claim's state allows now. | Press the one that fits; the page reads the claim again after it. |

Abandoning says "its staged input is cleared, and nothing of it reaches draft `<draft>`".

## Adopt the machine

A machine recorded from an existing cluster has no applied release. A plan to apply configuration is
refused until the machine is adopted. Adoption gives it an assignment in the draft, publishes the
draft, and applies nothing to the machine: an adopt plan records what the machine already runs.

```bash {.bw-run .bw-db}
bronzewardctl assignment set <machine> --draft <draft> --none
bronzewardctl publish <draft>
bronzewardctl plan create --release <release> --machine <machine> --operation adopt
bronzewardctl approve <plan>
```

`--none` selects nothing (see [editing](editing.md)). `publish` ([publication](publication.md)) needs
`publisher`: it makes the release the desired one and sends nothing to any machine. `plan create`
([plans and approval](plan-and-approval.md)) needs `publisher` too; the plan is proposed and not approved (unless a standing approval rule fits it, which approves it as it is made), and it sends nothing. `approve` needs a
person with `warden`. It starts no operation and does not wait: the controller records the adoption
afterwards, and the machine's Applied column changes only once it has. Read it with `bronzewardctl
machine show <machine>` before you rely on it.

On the web, **Plan adopt** on the release's rendered review opens the plan's creation page; press
**Create plan** there (needs `publisher`), then press **Approve** on the plan's page (needs
`warden`).

## A secret found after the import: hide the stored copy

An import stores its sanitized document. A value you did not mark stays in it, and in the releases
and plan changes compiled from it. A `warden` hides that copy: on the imported configuration's page
under **Hide this copy**, or with
`bronzewardctl import-base hide <import base revision> --reason <text>`. The reason is stored and
must never hold the value.

Afterwards only a `warden` or an `admin` reads the copy, the machine reviews compiled from it and the
plan changes that touch it; others are told that a warden hid it. A file import is still read by its
importer alone, and only while that person holds `warden`.

The value is still stored: rotate it. To keep it out of new releases, import the machine again with
its path marked. A hide covers one copy, so hide each import that holds the value; nothing finds them
for you. Nothing removes a hide, and a database restored to before it loses it
([persistence and API](../../spec/persistence-api.md#321-hiding-a-stored-copy)).

## Share settings between machines: accept a proposal

When the machines of a cluster repeat the same settings in their imported configurations, Bronzeward
proposes shared fragments that would carry them. Any `author` reads the proposals; accepting takes a
`warden` who is a person, not an automation token. Accepting changes nothing on a machine: it puts the
fragments and the matching assignments into an empty draft, and nothing reaches a machine until you
publish the draft and approve a plan.

In the console, adopt the machines first. With two or more machines the cluster's page then says what to do next:
**Split what you imported into shared parts**. (With one machine it offers **Create draft** and says there is nothing to
share. Later, the header link **Share settings between machines** opens the same page once two machines of the cluster
have a release applied.) The page has **Common to all machines**, then **Common to control planes** and **Common to workers** for each of those
groups that holds a machine Bronzeward could compare (a cluster with no worker, or whose workers it could not read, has
no workers block), then **What stays on each machine**. A block shows the proposal for its group, with its name (you may change it), how many settings
it moves, the settings as fields (**Show raw text** shows the text), the machines it covers and the
machines it leaves out, each with its reason; a group with nothing to share says why. **What stays on each
machine** only reads: for each machine, which blocks cover it and what stays in its own imported
configuration. Nothing is ticked at first. Tick what to accept and press **Accept**; the sentence above
the button says what happens. On the command line:

```
bronzewardctl proposal list --cluster lab-a
bronzewardctl proposal show shared-settings --cluster lab-a
bronzewardctl proposal accept shared-settings worker-settings=workers --cluster lab-a
```

`list` prints no settings, so its output holds no text of an imported configuration. `show` prints a
proposal's settings, or for a group `list` shows as not offered the places that differ, and works on a
terminal only. `accept` shows each proposal you name, prints the
sentence that says what it does and asks `Accept them? [y/N]`. Only `y` or `yes` sends anything. It
uses the cluster's one empty open draft, or makes a new one (`--draft` names one when several are
empty).

**Read the settings first.** A fragment can be read by everyone who can read fragments. A secret that
nobody marked, and that Talos does not mark, is shared with them. "Projected" on a machine means
Bronzeward compared the texts as the proposal would leave them with those of the release applied to
it. It does not show what the machine receives or runs. After publishing, open the release and press
**Check every machine** in **Same as what is applied?**: a table says, for each machine, whether the
release composes the same configuration as the one applied to it. Its answer is the one that stands. A
machine it could not read says **Not read**, and the sentence under the table never says all are the
same unless every machine was read. The proposals are read again when a machine changed since you read
them, and then nothing is ticked.

## Move shared settings out: thin the applied import base

After you put settings that machines share into fragments, the machine's imported configuration still
holds them. A `warden` thins it: on the page of the imported configuration that is applied to the
machine, open it with **Show imported configuration**, tick what to remove under **Thin this
configuration**, choose an open draft of the machine's cluster and press **Thin this configuration**.
On the command line:

```
bronzewardctl draft show <draft>
bronzewardctl import-base thin <machine> --draft <draft> --remove 'doc[0]/machine/network'
```

`draft show` gives the command the draft's version (its ETag); without it, pass `--if-match <etag>`. The write takes `warden`.

A place is a whole document (`doc[1]`) or a key of a mapping, written as in
[compilation §2.2](../../spec/compilation.md#22-addressing). Repeat `--remove` for each place, up to 256.
The command prints each place in words with its path once. The page shows words only and builds the path
from your tick. Neither stores or logs a path; your shell may keep the command in its history.

A key that holds a secret reference stays in the base, and so does everything above it: the page shows
no tick for it. The server also refuses a place inside a list, one a kept alias still uses, and a removal
that leaves no document, and says so in words. Nothing is sent to the machine. The thinner copy takes
effect when a release that carries it is applied. If another imported configuration becomes the applied
one before you publish, publishing the draft is refused; the draft page and `draft show` say so before
you publish. Thin the applied configuration again, then publish
([persistence and API](../../spec/persistence-api.md#322-thinning-an-import-base)).

Once you publish it, later releases of the machine keep the thinner copy, applied or not (from API
revision 52). Until you apply one of them, a person approves the machine's plans: no standing rule does.
If you thin again before a split is applied, name its places too, because the new thinning replaces it.
While an apply runs on the machine, publishing a thinning is refused. Wait until the apply has ended, then
publish the draft again. If that apply changed the applied imported configuration, publishing is refused
again: start again from the new one.

When another imported configuration takes the split's place (an import that you publish over it, or an
adoption), the machine still selects the fragments. A list that Talos appends to would then appear twice,
so publishing is refused (`list-repeated`), and the answer names each list and the fragments that hold it.
Select in a fragment's place one without the entries that would then come twice, or stop selecting that
fragment for this machine if nothing else in it is wanted. Do it in the same draft and publish again. Then apply the release, or record the adoption. Until the adoption is
recorded, or the import's release is applied, publish nothing else for this cluster: the next release would
leave out the settings that the fragments held. Then you can split again.

Publishing is also refused (`two-forms`) when one text gives a setting in the old form of the Talos
configuration and another text gives the same setting in a newer document that Talos accepts beside it. An
example is `machine.sysctls` in the import and a `SysctlConfig` document in a fragment. The answer names the
setting and both texts. Take one of the two off. For three lists the newer document replaces the whole old
list: the udev rules, the cluster's accepted CAs and the API server's authorizers. For these, first write the
entries you need into the newer document, each authorizer as a `KubeAuthorizerConfig` of its own. A proposal
of shared settings that would move only one of the two forms does not work for such a machine.

A network interface is compared setting by setting, by its name: the packet size, DHCPv4, DHCPv6, what the
link is (bond, bridge, VLAN, WireGuard, dummy), and an old `ignore: true` beside any link or DHCP document.
Addresses and routes from both forms are accepted and not compared:
check the resulting routes yourself where both give one to the same destination. If you choose interfaces by a
device selector, or use link aliases, alternative names or a virtual IP, check those yourself: they are not
compared.

Where Talos refuses the two forms itself, the answer also adds which text holds the old field and which the
newer document. It adds nothing that it cannot show, or that would spell a secret value.

There is no undo for a published split. Keep it, apply it when you are ready, and change a setting that it
moved in the machine's fragments.

## What this page does not establish

- A released import is in a draft. It is not published, not planned, and the machine has been sent
  nothing.
- A mark covers the paths you typed. It does not show that the document holds no other secret. Read
  the whole review before you continue.
- An approved adopt plan records the machine's own bytes as applied. It does not show that those
  bytes equal what a release would compile: the plan's evidence says whether they differ. What a later
  apply plan shows when they differ is part of [plans and approval](plan-and-approval.md), not this page.
- Nothing here shows the review text was not captured outside the client.

This page has no screenshot: a protected review shows configuration, and no screenshot of one is
kept in this documentation.

Next: [publication](publication.md) makes a release of the draft. Back to [the inventory](inventory.md),
where the machine shows an applied release once the controller has recorded the adoption. To send a
later change to the machine, [plans and approval](plan-and-approval.md) is the page after
publication, and [operation tracking](operation-tracking.md) shows what happened after it.
