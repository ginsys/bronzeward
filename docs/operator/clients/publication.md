# Journey: publish a draft and read what it built

**You want** to turn a finished draft into a **release**: the configuration of every machine of
one cluster that has an import base, rendered and checked, and made each such machine's **Desired** release (the release the
installation wants the machine to run; see [the inventory](inventory.md)). Then you want to
read what was built, machine by machine, before anybody plans to send it. Words such as ETag and
epoch are in [the word list](terms.md).

**You need** the `publisher` role to publish. Reading a release, a rendered configuration and its
provenance needs at least one role (viewer, author, publisher, warden or admin). There is one
exception: where a warden [hid the stored copy](protected-import.md#a-secret-found-after-the-import-hide-the-stored-copy)
that a machine's configuration was compiled from, only a warden or an admin reads that rendered
configuration and its provenance; others are told of the hide, and still read the release, the
machine, its mode and its hostname. A draft
you have just finished is in [editing](editing.md); sending a release to a machine is in [plans and
approval](plan-and-approval.md).

The `text` blocks on this page show the shape of the output, read from the source. This page does
not claim that a run printed them.

**Publishing sends nothing to any machine.** It renders, validates and records. The release
becomes the machine's Desired release, and a machine changes only after a plan is approved and
applied. Both clients say so after every publication: "Nothing has been sent to any machine."

## Command line

Run the publication against the draft's ID. The client sends the ETag of the draft it last read, so
a draft that somebody else changed since is refused (see the table).

```bash {.bw-run .bw-db}
bronzewardctl publish <draft>
```

```text
Publishing draft <draft> revision <n> (operation <operation>).
Publication succeeded: release <release> is now Desired for <n> machines. Nothing has been sent to any machine.
  <machine> has no Applied release: adopt it with an adopt plan:
    bronzewardctl --context <context> plan create --release <release> --machine <machine> --operation adopt
  <machine> has Applied release <release>: plan an apply-config:
    bronzewardctl --context <context> plan create --release <release> --machine <machine> --operation apply-config
Review a machine's rendered configuration: bronzewardctl --context <context> release review <release> <machine>
```

The command follows the publication operation until it ends and prints its events on standard
error. With `--no-wait` it prints the operation and stops: "Nothing has been sent to any machine.
Follow it with: bronzewardctl --context <context> operation show <operation>". A published draft takes no more writes.

The lines after the first name the next command for each machine of the release.
A machine with no Applied release is **adopted** first; a machine with one gets an
**apply-config** plan. A machine whose Desired release is another release gets no plan from this
one.

Read the result with `release list`, `release show`, `release review` and `release provenance`.
Each needs any one role.

Each release of a cluster is a **version** of it. `version list --cluster <cluster>` lists them,
newest first: the number, the release, when it was made, who made it and what made it. Version 1 is
the cluster's oldest release, and a number never changes. It needs a server of API revision 70.
`version` alone is something else: the version of your client and of the server.

`version show <number|release> --cluster <cluster>` shows one version: the fragments for all
machines, for the control plane and for the workers, then each machine with what it attaches itself.
It names each fragment with its version, as in `ntp v2`. `-o json` adds the ID of that version, which
`fragment show` takes. It never prints a machine's own text, which can hold a value nobody marked as
secret ([client contracts §11.3](../../spec/client-contracts.md#113-cli-review)); `-o json` and `yaml`
give each `document` as `null`. For each machine it says one of three things: you may read the text
(`import-base document` shows it on a Linux terminal), a warden hid the stored copy, or you may not
read it. It needs a server of API revision 72.

Before approving an apply, `release compare <release> <machine>` says whether the release composes the same
configuration as the one applied to the machine. It answers *same*, *not the same* with the documents and places
that differ, or *cannot tell* with the reason in words. **Same is about the texts and never about what the machine
receives or runs**: the check opens no secret and looks at nothing the node holds. It needs API revision 34 and, where the machine has an applied release, the right to
read the imported configuration (with nothing applied, a person of any role gets that answer; a service gets none, the check being for people only); the review page of the web console has the same button. The check blocks nothing
and stores nothing.

```bash {.bw-run .bw-db}
bronzewardctl release list
bronzewardctl release show <release>
bronzewardctl release review <release> <machine>
bronzewardctl release provenance <release> <machine>
```

`<machine>` is the machine's name or its ID (see [the inventory](inventory.md)).

- `release show` names the cluster, who published it and when, the draft and revision it was
  built from, the renderer (contract, machinery and Kubernetes versions), the **source
  revisions** and the machines it covers, each with the mode it was validated in. The source revisions are the fragments, profiles and
  assignments the release was built from. They are not configuration.
- `release review` prints the rendered configuration of one machine, as the server redacted it. A
  redacted value shows as a token, so an empty field was empty and not redacted. If the server
  could not redact the configuration, the command prints "Configuration not shown: it could not
  be redacted." and the server's notice, and no document. Under its first line it says where the
  release's hostname came from. It ends those lines with "Not checked: ..." where a clash with
  another machine's Kubernetes node name could not be checked: the review hides an input to the
  node name, or the release was made before node names were recorded.
- `release provenance` lists, for that machine, each secret reference, its version, the source
  revision and path it came from, and where it was rendered. It ends with "Provenance covers
  secret references only; other fields are not traced." It never shows a
  secret's value.

`-o json` and `-o yaml` print the review as the server sent it. See the
[reference](cli-reference.md#release-show) for the flags and exit codes.

## Web client

<!-- bw-web-steps: publication -->

1. Open the draft, then its **Publish** step: the link in the strip of steps, or the button of the
   next-step bar. The panel **Publish this draft** is on that page. It says that
   publishing builds a release from this draft, renders every machine of the cluster whose
   imported configuration is in this draft or in the release applied to it, and makes the release
   their Desired release. It repeats "Nothing has been sent to any machine."
2. Press **Publish**. It needs the `publisher` role. The panel shows the operation's progress, and
   at the end "Publication succeeded: release <release> was published. Nothing has been sent to
   any machine." The draft's page then reads **Published** and names the release.
3. Open the release. Its page says where its machines stand and what to do next, lists the
   machines (the applied ones under a closed line "with nothing to do") and what it was **Built
   from**. Each machine has a **Read it** link to its rendered configuration.
4. Open a machine's rendered configuration. The page shows the document, the note "A field that
   shows as empty is empty in the rendered review. A redacted field shows as a badge, so an empty
   one was not redacted.", where the release's hostname came from (taken from the machine's name, set in the configuration, left to the node, the legacy stable-hostname setting, or not recorded) and, for a name taken from the machine's name, how it differs from the release last applied to the machine and from the machine's current name, a line "Not checked: ..." where a clash with another machine's node name could not be checked (the review hides an input to the node name, or the release was made before node names were recorded), and a table "Provenance (secret references only)" with the
   same records as the command, with the source revision and its path in separate columns. Under "Next step" it offers **Plan adopt** or **Plan apply** for a
   machine that needs one; for an adopted machine **Plan apply** is outlined, since nothing has to be applied. Pressing it opens the plan page and sends nothing.
5. Open the cluster and press **Versions**. Each release of the cluster is a version, with its
   number, who made it, when, and the machines that run it, such as "Runs on 2 of 3 that should".
   Above the list stand the machines that run **as imported** and those whose version is not known.
   Press a version to read which fragments it holds for all machines, for the control plane, for
   workers and on one machine alone. The page shows no machine's own settings; where you may read
   them, it links to the imported configuration. A machine's own page has the rows **Should run**
   and **Runs**. The pages need a server of API revision 69.

## What can go wrong

| What you see | Why, and what to do |
|---|---|
| `Needs one of the roles [publisher warden admin].` and `You are signed in as ...` | You lack the role. The text is the one in [the inventory page](inventory.md); ask for `publisher`. |
| "The draft changed since you last read it (you saw revision N, it is now revision M). Nothing was saved. Review the change before writing again:" | Somebody changed the draft after you read it. Read it with the command printed under the message, then publish again. The web page says "Not published: someone changed this draft since this page read it." with **Read the draft again**. |
| "Not sent: this page has not read the draft under the current epoch. Read it again first." | The page holds no ETag of the draft that is valid in this installation's current epoch, so it sends nothing. Press **Read the draft again**. |
| "publication operation <operation> failed: <reason>; nothing was sent to any machine" | The publication failed and left the draft open. Exit code 4. Fix what the reason names and publish again. The server checks the observation behind each covered machine before it makes the release, so a publication whose evidence for one machine does not hold fails in this way and makes no release, so no Desired release moves. |
| "This draft is <state>, not open: it cannot be published." | The draft was published or discarded. |
| "release <release> was published for <n> machines, but it is no longer Desired for <k> of them" | A later publication replaced it for those machines. Plan nothing for them from this release. |
| "The epoch changed from <a> to <b> while the machines were read, so no next step is shown." | The installation was restored while the command read the machines. Read them again with `release show`. |
| "the publication was accepted without naming its operation; find it with: bronzewardctl --context <context> operation list --kind publish" | The server answered without an operation ID. Find the operation with the command named. |

## What the result does and does not show

- A succeeded publication shows that the server rendered and validated a configuration for each
  machine and recorded the release as their Desired release.
- It does not show that any machine has the configuration. Only an approved plan that was applied
  does that, and the machine's observation after it.
- The rendered review is the configuration as redacted. Provenance covers secret references only,
  so it does not trace any other field.

This page has no screenshot: the release page lists rendered configuration, and no screenshot of one
is kept in this documentation.

Next: [plan the release for a machine and have it approved](plan-and-approval.md). A draft that
needs more changes first goes back to [editing](editing.md).
