# Journey: find out why a machine has another value

**You want** to know why one machine has another value than the others: which text gives the value,
and what that text beats. Bronzeward reads this from the published texts, which are the
[fragments](shared-fragments.md) selected for the machine and the machine's **own settings**, the
configuration that was imported from it.

**You need** any one role. The values of a machine's own settings are shown only to a person who may
read its imported configuration, for which the role `author` is needed and not always enough.

The pictures and the `text` blocks show a synthetic cluster `office` with two control planes and three
workers. Identifiers are replaced by `<...>`, and rows that the text does not speak of are left out.

## Why has `w-2` another value than the others?

The published fragments give the worker `w-2` 60 pods, the other workers 200, and the control planes
110.

### In the web client

1. Open the cluster and press **Configuration**. The page lists the places and the machines.
2. Press **w-2**.
3. Read the box **Only for w-2**, at the line `extraArgs.max-pods`.

![The box "Only for w-2" of the page "Configuration of w-2". The line "labels.tier" shows "standard"
of all machines and "compute" of the workers struck through, then "gpu" of the fragment gpu for one
machine. The line "extraArgs.max-pods" shows "110" and "200" struck through, then "60" of one
machine, fragment gpu. Synthetic names.](images/configuration-1.png)

The answer: the fragment `gpu`, selected for this one machine, says `"60"`. It beats `"200"` of the
fragment `compute` for the workers, which beats `"110"` of the fragment `platform` for all machines.
A narrower place wins over a wider one. Press the name `gpu` to read the text that says it.

### On the command line

`<machine>` is the machine's name or its ID.

```bash {.bw-run .bw-db}
bronzewardctl config show <cluster> --machine <machine>
```

```text
Configuration of machine <machine ID> (w-2), worker, in cluster office.
Its Applied release is <release>. What was last verified on the machine can differ from what is shown here.
These texts together give no host name. A release fills in the machine's name: w-2.
Not all is shown: a long value is cut (...), many names are only counted, and the table names no revision or layer. The whole answer: bronzewardctl --context <context> -o yaml config show <cluster> --machine <machine>

DOCUMENT        SETTING                              VALUE  FROM                       BEATS
v1alpha1        /machine/kubelet/extraArgs/max-pods  "60"   one machine, fragment gpu  all machines, fragment platform: "110"; workers, fragment compute: "200"
KubeNodeConfig  /labels/tier                         gpu    one machine, fragment gpu  all machines, fragment platform: standard; workers, fragment compute: compute
```

`FROM` is the text that gives the value. `BEATS` is what that text beats, with its value.

## How to read a line

| On the page | In the command's table | What it is |
| --- | --- | --- |
| the value | `VALUE` | what the texts that were read give |
| under the value | `FROM` | the text that gives it |
| struck through | `BEATS` | what that text beats |
| "the same in ..." | "the same in ..." under `FROM` | another text says the same |

In the place of a value you can also read:

- **left out here**: the texts that were read, put together, do not hold the setting.
- **not decided here**: this read does not say which text wins.
- **not shown to you**: you may not read the value.

A text is named by its place and its fragment. The fragment's layer gives the place:

- **all machines**: a fragment of layer `global`, `cluster` or `site`.
- **workers** or **control planes**: a fragment of layer `role`.
- **one machine**: a fragment of layer `workload` or `override`.
- **its own settings**: the configuration imported from this machine.

"of profile `<name>`" says that a profile brings the fragment.

The page puts a setting by the place of the text that gives it: **Only for `<machine>`** holds what
comes from its own settings or from a fragment for this one machine, **From Workers** (**From Control
planes**, or **From its role** where no role is recorded) and **From All machines** hold the rest.
Where no text is named as the giver, the line stands at the narrowest place of the texts listed under
it. The last two boxes are closed until you press them, unless a line in them is not decided by place.
An imported machine has many settings of its own, so **Only for** can be long.

The page folds a long value; press it to read it whole. The command cuts a long value, marked with
`...`, and `-o yaml` prints it whole. A secret reads "secret, kept in OpenBao" and is never shown.

## Other cases

### The order of the texts decides, not their place

A release today is put together from the texts in an order, not by their places. Where that gives
another result than the places would, the line says so. Here the fragment `dns` for all machines gives
the value, although the machine's own settings are narrower and say something else.

![The line "dnsDomain" of the document KubeNetworkConfig: "cluster.local" of its own settings struck
through, then "office.example.test" of all machines, fragment dns, and the words "Decided by the
order in which the texts are put together today, not by their place." Synthetic
names.](images/configuration-2.png)

The command says it above the table: "Decided by the order in which the texts are put together today,
not by their place:" and the settings.

### What else can stand above the settings

| What you read | What it means |
| --- | --- |
| "What was last verified on the machine was made from these texts." | The machine's last verified configuration was made from the same texts. This is not a new read of the machine. |
| "What was last verified on the machine can differ from what is shown here." | Bronzeward cannot say that it was made from the same texts. |
| "No release is applied to this machine yet." | Bronzeward has not verified a release on the machine yet. |
| "... stands in two forms: the old field ... and the document ..." | One thing is set in the old form and in the new document. |
| "These texts together give no host name. A release fills in the machine's name:" | The host name comes from the release, not from a text. |
| "Not complete, and a publication would refuse it:" | A selected fragment or profile is in a state that a publication refuses. The sentence names it. |
| "This machine cannot be read setting by setting:" | The reason follows, for example "no imported configuration is in use for it yet". |
| "You may not read this machine's own settings..." | The page shows what the fragments give. The machine's own settings can give more, and other values. |

## All machines, or one role

Press **All machines**, **Control planes** or **Workers**, or run:

```bash {.bw-run .bw-db}
bronzewardctl config show <cluster>
```

```bash {.bw-run .bw-db}
bronzewardctl config show <cluster> --place worker
```

This shows what the fragments give that place. It reads no machine's own settings. Under **SET
OTHERWISE BY** stand narrower fragments that speak of the setting, with their machines: look at those
machines. The command can give a count instead of names; `-o yaml` names them all.

```text
Configuration of all machines of cluster office: 5 machines.
A machine's own settings are not read here, and can give another value. What one machine gets: --machine <machine>.
Not all is shown: a long value is cut (...), many names are only counted, and the table names no revision or layer. The whole answer: bronzewardctl --context <context> -o yaml config show <cluster> --place all

DOCUMENT        SETTING                              VALUE     FROM                             BEATS  SET OTHERWISE BY
v1alpha1        /machine/kubelet/extraArgs/max-pods  "110"     all machines, fragment platform  -      workers, fragment compute: "200" (w-1, w-3, w-2); one machine, fragment gpu: "60" (w-2)
KubeNodeConfig  /labels/tier                         standard  all machines, fragment platform  -      workers, fragment compute: compute (w-1, w-3, w-2); one machine, fragment gpu: gpu (w-2)
```

## Change a setting

A change that you make here waits. No machine gets it. Saving such changes comes later.

### In the web client

1. Open the cluster and press **Configuration**.
2. Press a place or a machine, then **Change** beside the setting.
3. Type or choose the new value and press **Change**. The line now shows what waits, with **Undo**.

- You need the role `author`.
- **Change** stands beside a setting that the page shows. For another one, see
  [Add a setting](#add-a-setting). A line that holds a password or key offers no change, and a
  machine's role is not changed here.
- Do not type a password or key into any field. Where nothing marks a setting as secret, the server
  stores what you type as text.
- Type a text without quotes, also `true` or `110`. In a box that asks for YAML, put quotes around
  such a text: `"110"`. In a list, put one item on each line; spaces around an item and empty lines
  are left out.
- **Leave it out here** removes the setting at this place, also where a wider place gives it.
- On the page of one machine, **Remove this machine's setting** takes out what the machine's own
  settings say. The page says what the machine gets then, where it knows. There you can change
  something only if you may read the machine's own settings.
- Where the server refuses, its sentence stands below the field, and your text stays in the field.
- While you type, the page can hold back a newer answer of the server. It then says so below the
  field, and **Read again** shows it: the open fields close, and the text that you typed is gone. The
  page does not hold back every answer. One that hides a value from you, for example, can come up
  while you type, and a read that the server refuses replaces the page. Then a field can close or move,
  and the text in it can be gone, or stand under another line of the same setting.
- If somebody changed what waits for the line since you pressed **Change**, nothing is written. Read
  the line and press again.

### Change a setting on the command line

You need the role `author`. This writes a change that waits: at the workers, the node label `rack` with the
value `rack-a`.

```bash {.bw-run .bw-db}
bronzewardctl config set <cluster> /machine/nodeLabels/rack rack-a --place worker
```

```text
Waits at the workers: v1alpha1 /machine/nodeLabels/rack, set to rack-a.
Nothing is sent to a machine. Saving comes later.
See what waits: bronzewardctl --context <context> changes show <cluster ID>
Undo it: bronzewardctl --context <context> changes undo <cluster ID> <change> --base <revision>
```

`changes show` lists what waits, and the last line of the write takes this change away again:

```bash {.bw-run .bw-db}
bronzewardctl changes show <cluster>
```

```text
CHANGE    REVISION    PLACE    DOCUMENT  SETTING                   WHAT           WHO       WHEN
<change>  <revision>  Workers  v1alpha1  /machine/nodeLabels/rack  Set to rack-a  <person>  <time>
Nothing is sent to a machine. Saving comes later.
What you change in a draft is not listed here.
To undo one: bronzewardctl --context <context> changes undo <cluster ID> <CHANGE> --base <REVISION>

What each machine would get
“Today” is what the published texts give. A machine can still run an older release. Changes made on the machine outside Bronzeward are not in this.
cp-1: No waiting change reaches it.
cp-2: No waiting change reaches it.
w-1: 1 setting changes
w-2: 1 setting changes
w-3: 1 setting changes
```

```bash {.bw-run .bw-db}
bronzewardctl changes undo <cluster> <change> --base <revision>
```

```text
Undone: v1alpha1 /machine/nodeLabels/rack, Workers.
```

- `<setting>` and `--document` are what the columns SETTING and DOCUMENT of `config show` print.
  Leave `--document` out for the main document, `v1alpha1`.
- The place is `--place all`, `--place controlplane`, `--place worker` or `--machine <machine>`.
- The value is read as YAML. Where Talos wants a text and it looks like a number or `true`, give it
  in quotes inside quotes: `'"120"'`.
- `--file <path|->` in place of the value takes several lines, or a value that must not stay in the
  shell history. A value that begins with `-` stands after `--`.
- Do not give a password or key as a value. Where nothing marks a setting as secret, the server
  stores what you type as text.
- `config leave-out` removes the setting at a place, also where a wider place gives it. `config unset`
  takes out what the place itself says.
- Where a change waits at the setting already, the command is refused unless `--base` names that
  change's revision. The refusal says how to go on: who wrote what, with the same command and
  `--base`, which replaces that change; or that the change is gone or could not be read.
- `--base` does not skip any other check. `config unset` is still refused where the published
  configuration of that place says nothing at the setting, also where the change that waits there
  sets it. To take that change away, use `changes undo`.

## Change a network card on the command line

You need the role `author`, and you must be able to read the machine's own settings. A change that
you make here waits. No machine gets it yet. List the network cards of one machine first:

```bash
bronzewardctl config cards <cluster> --machine <machine>
```

```text
Network cards of machine <machine ID> (w-2), in cluster office.

CARD  ADDRESSES                                   GATEWAYS   DHCPV4  WAITS
eth0  <old address/prefix>, <other address/prefix>  <gateway>  off     -

On a physical card that no text names, Talos does not run DHCPv4 by itself.
To change one: bronzewardctl --context <context> config card <cluster ID> <card> --machine <machine ID> (--address <address/prefix> | --no-address) [--gateway <address>] --dhcp on|off
```

Then give the card as it is to be: each address with its prefix length, each gateway, and DHCPv4.
Here the card `eth0`, which the machine's own settings give, has two addresses and a gateway, and
one of the addresses is to change. Give the new one:

```bash
bronzewardctl config card <cluster> eth0 --machine <machine> --address <new address/prefix> --dhcp off
```

The command sends nothing, because the write would take the other values away, and it says how to
go on. The first line that it offers puts the new address in place of the old one of the same
network and keeps the rest:

```text
bronzewardctl: eth0 has <old address/prefix>, <other address/prefix>, gateway <gateway> that this command does not name, so the write would take it away.
Goes: <old address/prefix>, <other address/prefix>, gateway <gateway>
Comes: <new address/prefix>
To put <new address/prefix> in place of <old address/prefix> and keep the rest: <command>
To keep what it has: <command>
To take them away: <command>
Nothing was sent.
```

Run the command that says what you want. After the first one the answer is:

```text
Waits at machine <machine ID>: Network card eth0, set to <new address/prefix>, <other address/prefix>, gateway <gateway>, DHCP off.
Nothing is sent to a machine. Saving comes later.
See what waits: bronzewardctl --context <context> changes show <cluster ID> --machine <machine ID>
Undo it: bronzewardctl --context <context> changes undo <cluster ID> <change> --base <revision>
```

- The command writes the card as a whole. The page takes away an address or a gateway that you leave
  out; the command stops until you name it with `--remove`. The other settings of the card stay, but
  a default route loses its source address where that address goes.
- The line that puts one address in place of another stands only where one new address and one old
  one lie in the same network. A line that keeps values stands only where one card can hold them with
  what you typed.
- Give `--address` once for each address, or `--no-address` for a card with no fixed address. A card
  has at most one gateway for IPv4 and one for IPv6.
- `--dhcp on` or `--dhcp off` is always needed. The answer says where the write turns DHCPv4 on or off.
- A name that no text and no waiting change knows is written as a new card, and the answer says so.
  Read it: `eht0` is not `eth0`.
- Where a change of the card waits already, give its revision with `--base`. Without it, or with
  another number, the command sends nothing and says how to go on. It exits 2 there, where
  `config set` is refused by the server with exit 1.
- Where `config cards` knows that a card cannot be changed here, it says why. The server can also
  refuse the write itself, with "Writing this card would change something else of this machine's
  network". That can be so for another address at a card that a fragment gives: `config cards` says so
  below the table, and names the fragment. Change an address in that fragment. Both need a server
  at API revision 73 or later. For such a card `config card` prints no command line when it stops,
  or when the server refuses the write as stale. Decide whether to keep what the shared fragment
  gives or to take it away, read the values with `config cards`, and type the command yourself.
- Where no change of the card waits and a publication gave the card something else after the command
  read it, the server refuses the write. The command says what the card has now, where you may see it,
  and prints the command that runs it again, except for a card that gets no command line. This needs
  a server at API revision 73 or later.
- Where it is not known whether a write arrived, run the printed command again. Without `--base` it
  reads the card first: it sends nothing where a value would go that you did not name, and it says so
  where the first send arrived and the repeat would differ from it. A repeat writes what you typed,
  judged against what the card has then, so it can put back an address or a DHCPv4 setting that a
  publication changed in between.
- `changes show <cluster> --machine <machine>` prints what the machine would get, with its warnings,
  and `changes undo` takes the change away.

## Attach or detach a fragment on the command line

You need the role `author`. A fragment is a piece of configuration with a name: one of the shared
library, or one of the cluster's own. This writes a change that waits: at the workers, the library
fragment `base`.

```bash
bronzewardctl config attach <cluster> base --place worker --from library
```

```text
Attaches library fragment base, version 3, at the workers.
Every other version of base goes from each of these machines, wherever it stood.
It waits; no machine gets it yet.
Undo it: bronzewardctl --context <context> changes undo <cluster ID> <change> --base <revision>
See what one machine would get: bronzewardctl --context <context> changes show <cluster ID> --machine <machine>
```

To take back an attach that still waits, use `changes undo`. `config detach` takes a fragment that
the machines have already away from the machines of the place, wherever it stands for them, also
where it stands for all machines. Here the library fragment `ntp` goes from the workers.

```bash
bronzewardctl config detach <cluster> ntp --place worker --from library
```

```text
Detaches library fragment ntp at the workers.
It goes from each of these machines, wherever it stood.
It waits; no machine gets it yet.
Undo it: bronzewardctl --context <context> changes undo <cluster ID> <change> --base <revision>
A version that a profile brings stays.
What one machine would get: bronzewardctl --context <context> changes show <cluster ID> --machine <machine>
```

- The place is `--place all`, `--place controlplane`, `--place worker` or `--machine <machine>`.
- Where the cluster and the library both have the name, say which one you mean: `--from cluster` or
  `--from library`.
- `config attach` takes the version that the fragment holds now. `--version <n>` takes an older
  version of a library fragment, by the number that `fragment history` lists.
- Where a change waits for the fragment at the place already, the command is refused unless
  `--base` names that change's revision. The refusal says how to go on.

## Add a setting

Use this for a setting that the page does not show yet.

1. On the page of a place or a machine, press **Add a setting** above the settings.
2. In **Find a setting**, type part of its name, for example `certSAN` or `sysctl`. Or open a
   subject.
3. Press the setting.
4. Where the page asks for a **Document name** or a **Name**, type it, for example
   `vm.max_map_count` for a kernel setting. **Name** starts with what you searched for where the
   setting does not have those words itself.
5. Type the value and press **Add**.

The change now waits under **Waits here**, above the settings, with **Undo**.

- You need what you need to change a setting. The page must also have a list of settings for the
  Talos version of the cluster. Where it has none, it says so.
- The search reads the kind of document, the name of the setting and the first line of its help. A
  setting under a name that you type, such as a kernel setting or a node label, stands under
  **Under a name that you type**.
- Where the setting has a line on the page already, the page says so. **Go to it** goes to that line.
- The page does not add a password or key, a list that holds one or a machine's role. It says why.
  A network card has its own form, see [Change a network card](#change-a-network-card). A block of
  settings is not typed as a whole: search for its name to find its settings, or the reason why it is
  not added.
- **Waits here** also shows what somebody else added. On the page of a role or a machine, a change
  that waits at a wider place says where it waits, and offers **Undo** only.

## Change a network card

Use this to give one machine's network card another address. A change that you make here waits. No
machine gets it yet.

1. Open the cluster, press **Configuration**, then the machine.
2. Under **Network cards**, press **Show network cards**. Each card has one line with its addresses,
   its gateway for IPv4 and for IPv6, and DHCPv4. **Set by** names the texts that say so, where the
   page can name every one of them.
3. Press **Change** beside a card. For a card that no text names, press **Add a card** and type its
   name.
4. The form starts with what the card has, or with what the change that waits gives it. Type one address on each line, with its prefix length,
   such as 192.0.2.10/24. Type the gateways, and set DHCPv4 on or off.
5. Read the sentence above the button, then press **Change**, or **Add** for a new card. The card now
   shows what waits, with **Undo**. It also stands under **Waits here** and on **Changes**.

- You need the role `author`, and you must be able to read the machine's own settings.
- The form writes the card as a whole: an address or a gateway that you leave out is taken away. The
  other settings of the card stay.
- A card has at most one gateway for IPv4 and one for IPv6, each typed in its own field.
- The form holds what the card had when you opened it. Where the page reads that the card changed
  meanwhile, the form says what it has now and writes nothing until you press **Start again from the
  new values**.
- Where no change of the card waits, and somebody published one that the page did not read yet, a
  server at API revision 73 or later refuses your press. The form keeps your text and says what the card has now. Press **Change**, or **Add**,
  again to write what stands in the form: it takes away each address and gateway that you leave
  out.
- While the cards are being read again the form writes nothing. Where that read fails, the page says
  so, keeps what it read before and offers **Read again**. Where the server refuses the read, the
  page shows none of it.
- Where a change of the card waits whose values you may not read, the page offers no form for it.
- Where the server refuses an address or a gateway, its sentence stands below that field, and your
  text stays.
- Where a card cannot be changed here, the page says why before you type. Change it in the
  configuration text that gives it. **Set by** names that text where the page has the line.
- Where a fragment gives a card its address and the card cannot be given another, the page says so
  beside the card and in the form, and names the fragment. Change an address in that fragment. You
  can still set DHCPv4, change a gateway where the server takes it, or take all addresses away and
  set DHCPv4 on. This needs a server at API revision 73 or later.
- On **Changes**, open the machine under **What each machine would get** to read its warnings, such
  as a second default gateway.
- The server takes a change of a card for one machine only. A setting of a network card on the page
  of all machines or of a role offers no change.

## Attach or detach a fragment

Use this to give a place a [fragment](shared-fragments.md), from the library or the cluster's own, or
to take one away. A change that you make here waits. No machine gets it yet.

1. Open the cluster, press **Configuration**, then a place or a machine.
2. Read **Fragments here**: each fragment with its version and whose it is, `library` or
   `this cluster's`. The fragments of the page's own place stand first, the others under
   **From other places**, with the place where they stand. A fragment that only profiles bring names
   no place.
3. To attach one, press **Attach a fragment**, type part of its name and press it. To detach one,
   press **Detach** beside it.
4. Read what the press does, then press **Attach** or **Detach**. The change now stands under
   **Waits here**, with **Undo**.

- You need the role `author`. Without it the page shows the list and no buttons.
- A press acts at the page's place. The sentence before the press says what stays at other places.
- **Attach** gives the fragment to every machine of the place, in place of every other version of that
  name. **Detach** takes it from every machine of the place, wherever it stands now.
- "on 2 of 3 machines" means that not every machine of the place has it. **Attach** gives it to all
  of them.
- "Newer: version 4" stands where there is a newer version. **Attach version 4** beside it takes that one.
- A version that a profile brings stays. Before you detach, the page names each profile that brings
  the fragment too.
- Where a profile brings a fragment to a machine of the place,
  another version of that name cannot be attached there. The page does not offer it beside the line.
  Where you find it by name and the server refuses, **Show profile** goes to the profile, or
  **Undo that change** takes away the profile that waits to be attached. Where it waits in more than
  one place, undo it on the page **Changes**. See
  [Attach or detach a profile](#attach-or-detach-a-profile).
- Where the page holds a newer answer back, the buttons of the list are off until you press
  **Read again**.
- Where a change that waits is in the way, press **Undo that change**.
- A fragment that gives no setting is not listed. A fragment for one machine alone is listed on that
  machine's page only, except where it cannot be read.
- Where the place cannot be read, the page lists the fragments that the server names as unreadable,
  each with **Detach**. It cannot say there whether a profile brings one of them.

## Attach or detach a profile

A profile is a set of [fragments](shared-fragments.md) under one name. Use this to give a place a
profile, to take a newer version of it, or to take it away. A change that you make here waits. No
machine gets it yet.

1. Open the cluster, press **Configuration**, then a place or a machine.
2. Read **Profiles here**: each profile with its version, whose it is, the fragments that it brings
   and, where not all machines of the page have it, on how many it stands.
3. To attach one, press **Attach a profile**, type part of its name and press it. For a newer version,
   press **Attach version** and its number beside it. Where there is no newer version and some
   machines of the place lack it, press **Attach** beside it. To detach one, press **Detach**.
4. Read what the press does, then press **Attach** or **Detach**. The change now stands under
   **Waits here**, with **Undo**.

- You need the role `author`. Without it the page shows the list and no buttons.
- **Attach** gives the profile to every machine of the place, in place of every other version of it.
  **Detach** takes it from every machine of the place, with the fragments that it brings.
- A fragment stays where something else brings it: it is attached by itself, or another profile
  holds it. Before the press the page names each fragment that stays, and on how many machines where
  that is not all of them. Where a profile waits to be attached to one of these machines, a detach
  names no fragment: **Changes** shows [what each machine would get](#see-what-each-machine-would-get).
- A profile of the cluster's own can be attached only in the version that it holds now, and only
  while each of the cluster's own fragments in it is what that fragment holds now. Where one of them
  has a newer version or is removed, the page names it and offers no **Attach**.
- A machine that is not imported yet is listed with its profiles. It gets their settings with its
  import.
- You cannot make or change a profile on this page.

## Attach or detach a profile on the command line

You need the role `author`. `config attach` and `config detach` take a profile with `--profile` and
its name, in place of a fragment. Each writes a change that waits. Here the library profile `web` goes
to the workers.

```bash
bronzewardctl config attach <cluster> --profile web --place worker
```

```text
Attaches library profile web, version 3, at the workers.
It brings ntp version 2 and dns version 1.
Every other version of web goes from each of these machines, wherever it stood.
It waits; no machine gets it yet.
Undo it: bronzewardctl --context <context> changes undo <cluster ID> <change> --base <revision>
A fragment that is also attached by itself, or that another profile brings, stays.
What one machine would get: bronzewardctl --context <context> changes show <cluster ID> --machine <machine>
```

`config detach` takes a profile away with the fragments that only it brings.

```bash
bronzewardctl config detach <cluster> --profile web --place worker
```

```text
Detaches library profile web at the workers.
It goes from each of these machines, wherever it stood, with the fragments that only it brings.
It waits; no machine gets it yet.
Undo it: bronzewardctl --context <context> changes undo <cluster ID> <change> --base <revision>
A fragment that is also attached by itself, or that another profile brings, stays.
What one machine would get: bronzewardctl --context <context> changes show <cluster ID> --machine <machine>
```

- `--place`, `--from`, `--version` and `--base` mean what they mean for a fragment.
- Of a profile of more than ten fragments the answer names ten and gives the `profile show` command
  for the rest.
- The command does not say which fragments stay. Run its last line for one machine to see that.
- `profile detach` is another command: it changes a draft and takes no profile away from a machine.

## See the changes that wait, and undo one

A change that waits has not been sent to a machine. On the command line, `changes show <cluster>`
lists them and `changes undo` takes one away, as
[shown above](#change-a-setting-on-the-command-line).

1. Open the cluster and press **Changes**.
2. Read the lines. Each stands under its place: all machines, the control planes, the workers or one
   machine. It shows the setting, what happens to it, who wrote it and when. For a fragment it shows
   the fragment's name, then "Attaches version 2" or "Detaches it", and whose it is.
3. Press **Undo** to take one change away. The page does not ask first.

- You need the role `author` to press **Undo**.
- "Set to a value not shown to you" means that you may not read the value.
- If somebody changed the line in the meantime, nothing is undone. The page says so.
- What you change in a draft is not listed here.

## See what each machine would get

The page **Changes** and `changes show` say what the changes that wait would do to each machine.
Reading it changes nothing.

On the command line, `changes show <cluster>` prints one line for each machine of the cluster below
the list; where every change that waits is for one machine, only for those machines. This prints
each setting of one machine that a change touches or changes, today and with the changes:

```bash
bronzewardctl changes show <cluster> --machine <machine>
```

It exits 1 where a machine could not be read, or where the changes moved while it read; run it again
then. The lines read as on the page.

On the page:

1. Open the cluster and press **Changes**.
2. Below the changes, read **What each machine would get**. Each machine has one line: how many
   settings change, that nothing changes, or why it is not compared or cannot be saved.
3. Press a machine to open it. The page reads it again and says when. A setting that would change
   shows **Today** and **With the changes**, each with the text that gives the value.

- **Today** is what the published texts give. A machine can still run an older release.
- **Stays** means that a change touches the setting, and the machine keeps its value from the same
  text. Where the value is the same and another text gives it, the page shows both sides. A value that
  loses is struck through, also one that waits.
- "Not compared" never means that nothing changes.
- A machine that is not compared can still say what it gets with the changes, where its published
  texts cannot be compared and what a waiting detach or new version leaves of them can. It says that
  Bronzeward cannot show what changes on the machine, then lists the settings that a change touches,
  each with the value that the machine gets, "Nothing is written here." or, where what the machine
  gets there is refused, "Not decided here". A block with settings inside it is named alone. The page
  folds the rest under **The other settings**; the command counts them, and `-o yaml` shows them.
- "Cannot be saved" says why. Where one change is the cause, the page names the change to undo.
- "Warning:" says what the machine would get that you may not expect, and what to do. A warning
  stops nothing. The machine's line counts the warnings, and `changes show --machine <machine>`
  prints them. You get a warning where:
  - two default gateways have the same priority, so that only one is used;
  - a list of hard eviction limits switches other limits off;
  - the changes take an address from the machine: no network card that leads out gets one of its
    own from the settings, or Talos asks for one only on cards that the settings do not name, in
    an entry of the interface list or a link document. The first link document, also one that sets
    only an MTU, stops Talos's own DHCP on every card.
- A warning about gateways or eviction limits can also be so today already; compare it with the
  machine's settings.
- The address warning reads the settings only: not router advertisements, kernel arguments or the
  platform. It can also miss a case, and it stays silent where the settings name no card and Talos
  asks for an address itself, so no warning is no proof that the machine stays reachable.
- "Not compared for you" means that you may not read the machine's own settings. The page names the
  settings that the changes touch, without values.
- "No waiting change reaches it." means that the changes are for other places. A change at the
  control planes or the workers does not reach a machine with no recorded role, and its line says
  that the role is not recorded.
- "Could not be read." means that the request for this machine failed. Load the page again.
- "The changes that wait moved since this list was read." means that somebody added, changed or
  undid a change. Press **Read again**.
- Where every change that waits is for one machine each, the page lists only the machines that those
  changes name, and says so.

## What this does not do

- Reading a configuration changes nothing.
- It reads the published texts, not the machine. A change made by hand on the machine is not marked
  here; see [drift](drift.md).
- A draft that is not published is not read.

## What can go wrong

| What you see | Why, and what to do |
| --- | --- |
| "no machine is named `<name>`" | Give a name or an ID that the cluster holds: `machine list --cluster <cluster>`. |
| "--place or --machine, not both" | Run the command once for each. |
| "the server serves API revision `<n>`; reading a configuration by --machine needs revision 54 or later; nothing was sent" | The server is older than the client. `--place` needs revision 56. In the web client, the **Configuration** button of a machine's own page reads that machine from revision 54. |

Next: [edit a text in a draft](editing.md), then [publish](publication.md).
