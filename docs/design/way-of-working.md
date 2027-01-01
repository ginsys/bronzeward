# How Bronzeward will work

This page describes the way of working that Bronzeward is being built towards.

**This way of working is not built yet.** For what you can use today, read [Connect a cluster](../operator/clients/connect-a-cluster.md) and the pages under Connect and Daily work. The [build order](#the-build-order) at the end says in which steps this page becomes true.

The page is for a person who knows Talos. The reasons behind the choices, and the options that were not chosen, stand in the [main design](Talos_Configuration_and_Machine_Management_Design.md#62-fragments-profiles-and-assignments). The clusters, machines and values in the examples and pictures are made up.

## In one minute

- You write settings once, as **fragments**, in a **library** that belongs to no cluster.
- In a **cluster** you say which machines get which settings: all machines, the control planes, the workers, a group of your own, or one machine.
- What you change waits. You see for each machine what it runs now and what it would get.
- You save the changes as a **version** of the cluster. Saving sends nothing.
- You choose machines, approve and send. They get the version one by one.

```mermaid
flowchart LR
  L["Library:<br>fragments, profiles"] -->|attach| C["Cluster:<br>changes wait"]
  C -->|save| V["Version"]
  V -->|approve and send| M["Machines:<br>one by one"]
```

Nothing goes from left to right by itself. Each arrow is something that a person does, or an automation that a person allowed to do it.

## The library

A **fragment** is a piece of Talos configuration about one subject, such as time servers or a data disk. It holds one Talos document, part of one, or several. A fragment is made for one version of Talos, such as v1.14. A cluster on another version can attach it, and the page says that the two differ. Bronzeward refuses a setting that the cluster's own Talos version does not know. [A cluster that moves to a newer Talos version](talos-version-move.md) says how that version changes.

A **profile** is a set of fragments under one name. It names the exact version of each fragment. Two fragments in one profile never set the same thing, so they have no order. A profile holds no values of its own.

A **variable** is a blank in a fragment, such as the address of a time server. You fill it in where you attach the fragment, or at a narrower place. The narrowest place that gives a value counts, but two different lists are refused (see [What wins](#what-wins)). A variable stands for one whole value or one whole list, and can have a default.

A **password** or another secret is never in the library. The fragment holds only its name, and each cluster gives its own value. The value is kept in OpenBao and is never shown again.

Rules of the library:

- You can work in it before you have a cluster.
- Every fragment and every profile shows where it is used.
- Each saved change makes a new version of the fragment or the profile. You can always change the name.
- **A change in the library reaches no machine.** A cluster keeps the version it has until somebody takes the newer one there.

## A cluster and its places

A cluster has **places** where settings can stand, from wide to narrow:

| Place | Which machines |
|---|---|
| All machines | Every machine of the cluster. Always there |
| Control planes, Workers | Each machine is in exactly one of the two. Always there |
| Your own groups | A list of machines that you name, such as `storage`. A machine can be in several groups, or in none |
| One machine | Only that machine |

At each place, settings come from two sources:

- **From the library:** the fragments and profiles that you attach there, with the values they ask for.
- **Typed there:** everything else. Bronzeward keeps it in the **own fragment** of that place. Each place has exactly one own fragment, and it is not in the library. If you want to use it elsewhere too, you make a library fragment of it.

**A person decides who is in a group.** Bronzeward shows machines that look alike and proposes them. A machine goes into a group only when you press. A machine that no longer fits stays in the group, and the page says so. Which machines are in a group, and what the group gets, are two separate pages. The word "role" is used only for what a person may do.

![The configuration of the group storage: each subject is a sheet, and the kubelet sheet shows that the 200 of storage beats the 110 of Workers](way-of-working/configuration.png)

*Configuration of one group. Each subject is a sheet of its own. The value that lost is crossed out, with the place it came from.*

## What wins

Two rules decide. Nobody sets an order.

1. **The narrower place wins.** All machines is the widest place, one machine the narrowest.
2. **At one place, what is typed there wins** over what comes from the library.

When two sources are equally strong and give different values, and when two places give different lists, Bronzeward does not choose. It refuses, and names both sides. The same value given twice is not refused. Your work is kept, but no version can be saved until you solve it.

| Situation | What happens |
|---|---|
| Workers says 110 pods per machine, the group `storage` says 200 | The machines in `storage` get 200, the other workers 110 |
| `storage` attaches a fragment with packet size 9000, and 1500 is typed at `storage` | They get 1500. The page shows what it beats |
| `storage` attaches a fragment that asks for a disk size, and you type another size for the machine `walnut` | `walnut` gets its own size. A value counts at the place where it is typed |
| The same fragment is attached at Workers and at `storage`, with the same values | It counts once, at the narrower place |
| `walnut` is in two groups, and they say different things | **Refused.** Give `walnut` its own value (not for a list), take it out of one group, or remove one of the two |
| Two fragments attached at one place say different things | **Refused.** Take one off, or type the value there |
| A list, such as time servers, differs at two places | **Refused**, also when one place is narrower. Talos would add the two lists together. Take the list out of the wider place, and give it at each narrower place. At one place, a typed list wins over one from the library |
| A setting stands in an old Talos field and in the newer document for it | **Refused.** Take one of the two out |

## Changes and versions

**Changes wait.** What you type, attach, remove or regroup is a change of that cluster. It waits together with the other changes, and no machine gets it yet.

**You compare first.** The page Changes shows for each machine what it runs now and what it would get. The server makes this comparison. Each change has an Undo, which gives back exactly what was there before. Two values typed after each other at the same setting are one change.

**Save makes a version and sends nothing.** A version is a photo of the whole cluster: the groups, what is attached, what is typed, and the result for every machine. It never changes afterwards. The server checks every value once more before it saves.

![The page Changes: one value for storage, the four machines that get it, and the buttons Approve and send, and Only save](way-of-working/changes.png)

**A machine has two numbers:** the version it should run and the version it runs now. If a new version changes nothing for a machine, Bronzeward reads the machine and shows it at the new number. It sends nothing.

**A machine always runs one version, whole.** If a saved change was not sent to a machine, it goes along with the next version that you send there. The page shows it in a row of its own.

**Going back makes a new version** with the old content. First send or undo the changes that wait. The new version is not sent until you send it. Two things do not go back: a machine that was added since stays in the cluster, and a password that was replaced since stays the new one.

**A newer version from the library** is something you take at each place, or leave. The page first shows what would change. A value that you typed there stays, also when the newer version says something else.

## Sending

1. You choose the machines: one, a group, some, or all that still need the version.
2. You press **Approve and send**. If the changes are not saved yet, the same press first saves them as a version. The approval and the sending are recorded as two acts. This needs a warden. A publisher can save the version and choose the machines, and a warden then presses. The page says before the press if you approve your own change, and which machines must restart.
3. Bronzeward sends to one machine at a time: workers first, control planes last. You can also choose a window of time in which it starts.
4. The next machine follows only when the one before it runs the new configuration and is healthy. On a control plane that includes etcd.
5. **At the first trouble it stops.** The machines after it get nothing. The page names the machine and the reason. You look again, go on without that machine, or go back.

"The machine says no" and "there is no answer yet" are two different results. In the second case the machine may have taken the change, so Bronzeward reads it before anything is sent again. You can close the page: the server goes on with the list.

**Nothing reaches a machine without an approval.** This holds for a first installation too.

**When somebody changed a machine outside Bronzeward,** Bronzeward sees it when it reads the machine, and changes nothing by itself. You choose:

- **Freeze** the machine: nothing is sent to it until a warden lifts the freeze.
- **Keep the change:** it goes into the own fragment of that machine, in a new version.
- **Send again** what the machine should run. After the approval, the change made outside is gone.

## A new cluster, from nothing

This is the main path. You need machines that started with the normal Talos image and have no configuration yet.

1. **Name.** You type the name of the cluster and its address.
2. **Machines.** You type an address or a range and press **Look**. Bronzeward shows the machines that wait there, sorted by hardware, with serial number, network cards and disks. You tick machines and say what they become: control planes, workers, or not used. No machine reports itself.
3. **Configuration.** You attach fragments and profiles, answer what they ask, and type the rest. This works as in a running cluster. A setting that you leave empty gets the default of Talos.
4. **Check.** You compare the serial numbers with your machines. You see the full configuration of each machine, with the defaults marked. If a machine has more than one disk, you or a fragment must choose the one that is erased. Bronzeward never chooses it.
5. **Approve and start.** Only a warden can press this. Others can prepare everything before it; which role that needs is settled in step 8.
6. **It comes up.** The page shows each machine: it installs, it answers, it runs.

![The check of a new cluster: what the press does, and for each machine its serial number, address and the disk that is erased](way-of-working/new-cluster-check.png)

Good to know:

- **Compare the machines before you start.** A machine without a configuration cannot prove which machine it is. What it tells about itself can be copied.
- Bronzeward makes the keys of the cluster when you press **Approve and start**, and keeps them in OpenBao. Nobody types them. A cluster that is only prepared has no keys.
- The cluster gets the Talos version that its machines already run.
- Bronzeward starts etcd once, on one control plane. If it cannot tell whether that worked, the page says "unknown". It does not try again by itself.
- A worker that does not come up does not stop the others.
- If you bring your own network plugin, the cluster starts, and its page says that the machines are not ready until you install the plugin.

**Adding machines** to a running cluster goes the same way: find, choose, check, approve. A new machine is at once in All machines, and in Control planes or Workers. It goes into a group only when you say so. Adding it is itself a change that waits. So the version that adds it also holds the other changes that wait, and the new machine gets that version whole. The machines that were there already get nothing until you send to them too.

**The number of control planes** should be 1, 3 or 5. With an even number the page warns and says how many can fail. It never blocks.

**Replace a control plane** is one action. If all control planes are healthy, Bronzeward adds the new one first and then removes the old one. If one is broken, it removes that one first.

**Taking a machine out** also removes its own fragment from the cluster. Older versions still hold it. Bronzeward does not erase the machine.

## A cluster that runs already

You can also bring in a cluster that was made without Bronzeward.

**Import** is one press. You choose the access file of the cluster (`talosconfig`). Bronzeward reads the machines, keeps the keys of the cluster in OpenBao, and saves version 1. Nothing changes on the machines, and from then on Bronzeward manages the cluster.

Everything that was read goes into the own fragments of the machines. Nothing is shared yet. You can leave it like that, or tidy it step by step:

- **In common** shows which settings are the same on several machines, for example on all workers. You tick what belongs together and make a library fragment of it, or move it to a wider place. Bronzeward never makes a fragment by itself.
- This changes no value on any machine, so nothing is sent.

**Old and new Talos form.** Talos has moved many settings from one main document to newer documents of their own. Bronzeward leaves a setting where it found it. It moves a setting to the new form only when you press for it, and shows the comparison first. It can go into a library fragment only in the new form. The own fragment of a machine keeps the old form.

![What the workers of an imported cluster have in common, with a tick for each subject](way-of-working/in-common.png)

*In common. The settings in the old form have no tick, but a link to move them first.*

## The pages

| Page | What it is for |
|---|---|
| Clusters | Every cluster, and which one needs you. New cluster and Import start here |
| Waiting machines | Machines that Bronzeward found and that have no configuration yet, with their hardware |
| Library | Your fragments and profiles, what they set and where they are used |
| Automations | What each automation may do, where, until when, and what it did last |
| **In one cluster:** | |
| Overview | Do the machines run what they should, and what needs you |
| Machines | Who is in which group. Machines that look alike |
| Configuration | What each place gets, and what one machine gets. You change it here |
| Changes | What waits, the comparison for each machine, and sending |
| Versions | What was saved, by whom, and going back |

The command line `bronzewardctl` can do the same as the pages, and uses the same words.

## Who may do what

The five roles exist today. Each one can also do everything that the roles above it in this table can do.

| Role | Adds |
|---|---|
| `viewer` | Reads. Sees which settings stand in an own fragment and where they come from, but not their values |
| `author` | Writes fragments, attaches, types values, freezes a machine. Reads the own fragments |
| `publisher` | Saves a version and prepares a send |
| `warden` | Approves and sends, starts and imports clusters, admits machines that wait, lifts a freeze, sets what an automation may do |
| `admin` | Gives rights, and recovers the installation |

- A role counts for the whole installation or for the clusters that it names; `admin` always counts for the whole installation. Writing in the library needs `author` for the whole installation. Everyone with a role can read the library.
- **Values in own fragments** are read by an `author` for that cluster, or a role above it. There are two exceptions, both for what was imported. A warden can hide the imported configuration of a machine; then only wardens read it. And a person can import a configuration from a file instead of from the machine; then only that person reads it, until they have checked it for secrets.
- One person may hold every role and approve their own change. That is recorded.

**An automation** is a program that signs in with its own token. A new automation may do nothing. A person who is a warden sets what it may do, and can give only what they hold themselves:

- a role: `viewer`, `author` or `publisher`; with `author` or `publisher`, also whether it may read own fragments;
- with `publisher`, also what it may approve and send by itself: with or without a restart, on workers only or also on control planes;
- the clusters, and an end date.

A warden can also give an automation the role of `warden`, without what stays with a person (below). Whoever steals the token of such an automation controls those clusters. Each act of an automation is recorded under its own name, and a warden can stop it at any moment.

Three things always stay with a person: giving rights (also to an automation), taking in what a machine runs (an import, or a change made outside Bronzeward), and admitting a machine that waits. Also, as today, an automation never gets the access files of a cluster (`talosconfig` and `kubeconfig`).

## Not in this design

| Subject | What holds instead |
|---|---|
| Updates of Talos | Bronzeward changes settings. It does not move a machine to another version of Talos |
| Erasing a machine to use it again | You do this outside Bronzeward. Then the machine waits again |
| Machines behind a network that Bronzeward cannot reach | Bronzeward must be able to reach the Talos address of each machine |
| Several organisations in one installation | One installation serves one organisation, until after the first general release |

## The build order

The steps are built in this order. You can try each step by itself. Most steps need only a cluster that release v0.1.0-alpha.1 already manages. Step 5 needs a running cluster that Bronzeward does not manage yet. Steps 8, 9 and 12 need machines without a configuration. Each step brings its own manual pages, and gives the command line the same as the pages. A step that names nothing under "Replaces" only adds.

Two rules hold in every step. Nothing reaches a machine without an approved plan. And no step leaves two ways that contradict each other.

**Releases.** A release can follow each step, with two exceptions. No release goes out between the start of step 4 and the end of step 6. Steps 8 and 9 go out together.

**What you have today is kept.** Fragments and profiles keep their versions. One that belongs to a single cluster today stays readable only with a role for that cluster, until a person puts it in the library. What is published for each machine is read in the new way: as attached fragments and own fragments. Each machine keeps exactly the configuration it has. Old releases of a cluster stay readable. The one thing to do yourself is described at step 4: open drafts. The words under "Replaces" are those of [today's manual](../operator/clients/terms.md).

### Step 1. See what each machine gets, and from where

- **After it** you open a place or a machine and see each setting, where it comes from and what it beats. You change nothing here yet.
- **Server:** one function that decides for each setting which place wins and names each clash. A second one reads what is stored today as places and own fragments.
- **Pages:** Configuration and one machine, to read only. **Manual:** a new page on configuration.
- **Settled in the build:** the winning settings of a machine are written as one text, and Talos composes that text with nothing over or under it ([the rules, made exact](../spec/compilation.md#64-which-text-gives-a-setting); measured in [ginsys/bronzeward#1726](https://github.com/ginsys/bronzeward/issues/1726)). Every machine keeps the configuration it has today. A setting that only today's order decides is shown so. A machine whose stored settings cannot be read as places is named, with the reason, and its releases stay as they are.

### Step 2. Try a change and compare it

- **After it** you type a value, or attach or remove a library fragment or profile, and see what each machine would get. You can undo it. Saving comes in step 4, and the page says so.
- **Server:** the changes that wait in a cluster, the comparison for each machine, and the check of every value.
- **Pages:** Configuration to change, Changes to compare. **Manual:** the page on configuration grows.
- **Replaces:** nothing yet. Until step 11 you take a newer version of a fragment by attaching that version in place of the older one.
- **Passwords and keys** are refused in this step. Step 4 takes them.
- **Settled, for addresses** ([the contract](../spec/persistence-api.md#37-changes-that-wait-partly-built)): the address of the network itself, the broadcast address, a loopback address and a gateway of the other address family are refused. One card's addresses, gateway and DHCP choice are one change. Two default gateways of one priority, and a machine that no card gives an address, are warnings in the comparison.
- **Settled, for the rest:** a certificate name typed twice is refused. A device setting is typed as a path below `/sys`. The page says how the two address orders of Talos differ, and warns when eviction limits switch others off. "Leave it out here" removes what a wider place gives. The cursor stays on the row that you changed. The configuration that a machine would get can be read as YAML.
- **At a machine whose own settings you may not read,** you cannot type.

### Step 3. The library by itself

- **After it** you make and change a fragment or a profile without a cluster, and see where it is used. The empty library says what to do first. Renaming comes with step 4.
- **Server:** library versions are saved directly. A profile with two fragments that set the same thing is refused.
- **Pages:** Library, one fragment, one profile. **Manual:** Share fragments.
- **Replaces:** library entries in the draft of a cluster, and the question for a layer in the library. A new fragment of one cluster, made in its draft, is still asked for a layer until step 4.
- **Open drafts:** a library entry that already stands in an open draft can still be changed there, and is published or discarded with that draft, as today, until step 4. A draft takes no new one in the web console or on the command line. If the same fragment or profile was saved in the library since, publishing the draft is refused, as today when another cluster changed it.
- **Settled** ([the contract](../spec/persistence-api.md#313-saving-in-the-library)): a fragment or profile of a single cluster stays where it is and is listed apart in the library, with its cluster; a library name may be the same, and both stand. A new fragment of the library gets the widest layer, and nobody is asked. Two fragments of a profile are refused also when they give one setting the same value. One that was made by mistake can be taken out of the library on the command line; clusters that have it keep it.

### Step 4. Save a version

- **After it** you save the changes of a cluster as a version, see all versions, and go back to one. You send a version with today's plan and approval pages. You can rename a fragment or a profile. That waits for this step, because today's assignments and stored versions find an item by its name.
- **Server:** versions of a cluster. The configuration of each machine is made from the version.
- **Pages:** Changes with Save, and Versions. **Manual:** Edit and Publish are written again.
- **Replaces:** drafts, assignments, layers, publishing, and making an imported configuration thinner. An import still takes its steps of today, adoption included. Only the step that published a draft now saves a version, and what was read goes into the own fragments. Today's proposals of shared fragments write into drafts, so they stop here; step 6 brings the new way.
- **Open drafts:** publish or discard them before you install the first release with this step, which comes after step 6. The check before the update names each one, and does not stop the update. A draft that is still open after it can only be read and discarded.
- **Standing approval rules** stay until step 13, but match less often from here on. A rule approves only the exact versions of fragments and profiles that it names. A person approves every change in an own fragment. The manual says so.
- **Settled, not built:** a rule [compares the own texts of each place and the attached versions](../spec/persistence-api.md#plans-and-rules-for-a-version) with what the machine runs. Changes from step 2 that still wait [stay and are checked again](../spec/persistence-api.md#waiting-changes-and-open-drafts-at-the-update).

### Step 5. Import in one step

- **After it** one press reads a running cluster and starts managing it. You can also keep a change that was made outside Bronzeward.
- **Server:** the steps of an import run behind one press.
- **Pages:** Import, and a machine that was changed outside Bronzeward. **Manual:** Connect a cluster, and Import and adopt a machine.
- **Replaces:** the separate pages to import, publish and adopt.
- **To settle in the build:** what happens to the other changes that wait when you keep a change made outside Bronzeward.

### Step 6. In common

- **After it** you see what machines share. You move it to a wider place, or make a library fragment of it. You put a fragment or a profile of a single cluster into the library. You move a setting from the old Talos form to the new one.
- **Server:** finds equal settings, for each document and for the machines you pick. Moves old forms to new ones and compares every machine before and after.
- **Pages:** In common, and the old and the new form side by side. **Manual:** a new page.
- **Replaces:** today's proposals of shared fragments, which stopped at step 4.

### Step 7. Send from one page

- **After it** you choose machines and press once. They get the version one by one, and it stops at the first trouble. A change that needs a restart can be sent too.
- **Server:** a sending with its list, its order and its stop. Applying with a restart.
- **Pages:** sending on Changes, and the page of a sending. **Manual:** Plan and approve, Follow an operation, Drift.
- **Replaces:** the pages for plans, approvals and applying.
- **To settle in the build:** how the page says before the press that you approve your own change.

### Step 8. Find machines and prepare a cluster

- **After it** you find waiting machines and prepare a whole cluster: name, machines, configuration, check. Nothing is sent.
- **Server:** reads the hardware of a machine without a certificate, keeps a list of waiting machines, and puts together the first configuration of a cluster, without its keys.
- **Pages:** Waiting machines and New cluster. **Manual:** a new page on making a cluster.
- **To settle in the build:** a machine stands in one prepared cluster only; two prepared clusters propose different machine names; names of the other machines work only with the discovery service; which role may look for machines and prepare a cluster.

### Step 9. Start the new cluster

- **After it** a warden presses once, and you see each machine come up.
- **Server:** makes the keys of the cluster at the press. The first installation, bound to the machine that was checked, and the one start of etcd. An unclear answer is never repeated blindly.
- **Pages:** the start of a cluster. **Manual:** the page on making a cluster is completed.
- **To settle in the build:** what a person does when the start of etcd is "unknown"; today a plan is made from a finished configuration, so how the plan is approved in the same press that makes the keys.

### Step 10. Your own groups

- **After it** you make a group, put machines in it and configure it. Machines that look alike are proposed. New cluster and In common get groups too.
- **Server:** groups, and the hardware of the machines of a cluster: the same facts as in step 8, read over the authenticated connection.
- **Pages:** Machines and groups, and machines that look alike. **Manual:** a new page on groups.
- **To settle in the build:** find a machine by its group.

### Step 11. Variables and newer versions

- **After it** a fragment can ask each cluster for a value, also in New cluster. A place shows that a newer version exists, and you take it or leave it.
- **Server:** variables with their type and default, and passwords compared without showing them.
- **Pages:** the questions of a fragment, and a newer version. **Manual:** Share fragments grows.
- **Replaces:** attaching a newer version by hand, as in step 2.
- **To settle in the build:** one fragment attached at two places, with different versions or with an answer at only one of them.

### Step 12. Add, replace and take out machines

- **After it** you add waiting machines to a cluster, replace a control plane, and take a machine out.
- **Server:** a machine that joins or leaves is a change of the cluster. Members of etcd are added and removed in the safe order.
- **Pages:** Add machines, and Replace a control plane. **Manual:** a new page.
- **To settle in the build:** what Bronzeward does in Kubernetes when a machine leaves, such as moving its pods away first; and going back to a version that still held the machine.

### Step 13. What an automation may do

- **After it** a warden sets for each automation what it may do, in which clusters and until when.
- **Server:** the limits of an automation, checked at every act.
- **Pages:** Automations. **Manual:** a new page.
- **Replaces:** the standing approval rules, and the rule that an automation never approves. Until this step, the standing rules work as step 4 says, and an automation approves nothing by itself.
- **To settle in the build:** what becomes of a standing rule that still exists.
