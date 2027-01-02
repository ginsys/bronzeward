// Fragments on the page Configuration (ginsys/bronzeward#1731, persistence-api.md §3.7): those that stand at the page's
// place and at others, Attach and Detach with what each press does said before it, and the rows of both that wait. A press
// acts at the page's place. The server decides what may be written; the page shows its sentence.

import { type ReactNode, useEffect, useRef, useState } from "react";
import type { components } from "./api/v1";
import { type Editing, here, type Target, useChanging } from "./change-form.tsx";
import { type Change, changesPath, what } from "./changes.ts";
import { staleUndo, UndoSaid, undoSpec } from "./changes.tsx";
import { type Answer, type MachineAnswer } from "./configuration-rows.ts";
import { machineName, shown, TITLES, useAnswers } from "./configuration.tsx";
import { startsNew, useSend, useWrites } from "./forms.tsx";
import { useEach, useList, usePending } from "./list.tsx";
import { Who } from "./principals.tsx";
import { focusLost, useServerRevision } from "./shell.tsx";
import { attachedIn, linesAt, type Line, standing, type Stood } from "./standing.ts";
import { Loading, Refused, Status, when } from "./states.tsx";

type S = components["schemas"];
type Fragment = S["FragmentBody"];
type Revision = S["FragmentRevisionBody"];

// The first server revision that attaches and detaches a fragment.
const ATTACH_REVISION = 65;
const PLACES = ["all", "controlplane", "worker"] as const;
const PEOPLE = { controlplane: ["control plane", "control planes"], worker: ["worker", "workers"] } as const;
const NO_ROLE = ["machine with no role", "machines with no role"] as const;

export const ownerWords = (cluster: string | null | undefined) => (cluster == null ? "library" : "this cluster's");
// Whether a change that waits stands at a place that holds the machine.
export const reaches = (c: Change, machine: string, roles: ReadonlyMap<string, string | null>) => (c.machine !== undefined ? c.machine === machine : c.place === "all" || c.place === roles.get(machine));
export const WAITING_PROFILE = " A profile that waits to be attached can keep more.";
type Heads = readonly { readonly id: string; readonly cluster?: string | null | undefined; readonly revision?: string | null | undefined }[];
// The changes of a fragment or profile that wait at one machine, as the server takes them: an attach that its name can
// no longer take is skipped, and a detach takes nothing beside an attach of its name, skipped or not. A head that is not
// read is taken to take its attach.
export function waitingAt(changes: readonly Change[], machine: string, roles: ReadonlyMap<string, string | null>, heads: Heads): readonly Change[] {
  const there = changes.filter((c) => (c.fragment !== undefined || c.profile !== undefined) && reaches(c, machine, roles));
  return there.filter((c) => {
    if (c.act !== "attach") return !there.some((a) => a.act === "attach" && a.itemName === c.itemName && (a.fragment === undefined) === (c.fragment === undefined));
    const h = heads.find((h) => h.id === (c.fragment ?? c.profile));
    return h === undefined || (h.revision != null && (h.cluster == null || h.revision === c.itemRevision));
  });
}
// Whether a profile still holds at a machine what it holds now, given what waits there: nothing takes it away, or puts
// another version in its place, whose fragments the page does not read.
export const holds = (s: { readonly id: string; readonly name: string; readonly revision: string }, waits: readonly Change[]) =>
  !waits.some((c) => c.profile !== undefined && (c.act === "detach" ? c.profile === s.id : c.itemName === s.name && c.itemRevision !== s.revision));
// Whether a machine has the fragment's revision by itself once what waits there is in, `has` being whether it has it
// now. An attach leaves no other version of the name, and a detach takes its own owner's.
export function byItselfAfter(f: { readonly name: string; readonly revision: string; readonly cluster: string | null | undefined }, has: boolean, waits: readonly Change[], heads: Heads): boolean {
  const mine = waits.filter((c) => c.fragment !== undefined && c.itemName === f.name);
  const attaches = mine.filter((c) => c.act === "attach");
  if (attaches.length > 0) return attaches.some((c) => c.itemRevision === f.revision);
  return has && !mine.some((c) => {
    const h = heads.find((h) => h.id === c.fragment);
    return h === undefined || (h.cluster == null) === (f.cluster == null);
  });
}
const isItem = (c: Change) => c.act === "attach" || c.act === "detach";
const placeTitle = (c: Change, t: Target, names?: ReadonlyMap<string, string | undefined>) => (c.machine !== undefined ? ("name" in t ? t.name : names?.get(c.machine) ?? "one machine") : (TITLES as Record<string, string>)[c.place] ?? shown(c.place));
export const and = (all: readonly string[]) => (all.length < 2 ? all.join("") : `${all.slice(0, -1).join(", ")} and ${all.at(-1)}`);

// The page's place, as a sentence names it.
export const placeWords = (t: Target) => ("machine" in t ? shown(t.name) : t.place === "all" ? "every machine" : `every ${t.place === "worker" ? "worker" : "control plane"}`);

// Whose fragment or profile a row of the changes names, undefined while that is not read. A list is read only where a
// row needs it.
export function useOwners(changes: readonly Change[]): (c: Change) => string | undefined {
  const [fragments] = useList<Fragment>(changes.some((c) => c.fragment !== undefined) ? "/fragments" : "", "", true);
  const [profiles] = useList<S["ProfileBody"]>(changes.some((c) => c.profile !== undefined) ? "/profiles" : "", "", true);
  return (c) => {
    const list = c.fragment !== undefined ? fragments : profiles;
    const head = list.kind === "ok" ? list.data.items.find((f) => f.id === (c.fragment ?? c.profile)) : undefined;
    return head === undefined ? undefined : ownerWords(head.cluster);
  };
}

// `have` are the configuration answers the page read itself: the section reads only the places the page lacks.
export function Fragments({ have }: { have: readonly (Answer | MachineAnswer)[] }) {
  const editing = useChanging();
  const revision = useServerRevision();
  return editing === undefined || (revision !== undefined && revision < ATTACH_REVISION) ? null : <Section editing={editing} have={have} />;
}

// One press that was opened: what it writes, and the waiting row of this item at this place as it was then.
export interface Opened {
  readonly at: string;
  readonly kind: "fragment" | "profile";
  readonly act: "attach" | "detach";
  readonly head: string;
  readonly name: string;
  readonly owner: string;
  readonly revision?: string | undefined;
  readonly number?: number | undefined;
  readonly seen: { readonly id: string; readonly revision: number } | undefined;
}

// The head of a fragment or profile, as the lists give both.
export interface Head {
  readonly id: string;
  readonly name: string;
  readonly cluster: string | null;
  readonly revision: string | null;
  readonly revisionNumber: number | null;
}

// What the sections of fragments and of profiles share: the press that is open, the finder, the rows that wait for one
// item at the page's place, and the cursor's way back to the section.
export function useItems(editing: Editing, kind: Opened["kind"]) {
  const { target, changes, off, ready } = editing;
  const [opened, setOpened] = useState<Opened>();
  const [finding, setFinding] = useState<string>();
  const box = useRef<HTMLElement>(null);
  const back = useRef(false);
  useEffect(() => {
    if (!back.current || !focusLost(document.activeElement, document.body)) return;
    back.current = false;
    box.current!.focus();
  });
  const waiting = (head: string) => changes.filter((c) => isItem(c) && here(c, target) && c[kind] === head);
  return {
    opened, finding, setFinding, box, waiting,
    // While the page holds a newer answer back, what is listed here may no longer stand.
    still: off !== undefined || !ready || editing.hold.waits,
    open: (at: string, act: Opened["act"], head: Head, over: { revision?: string; number?: number } = {}) => {
      const row = waiting(head.id)[0];
      setOpened({ at, kind, act, head: head.id, name: head.name, owner: ownerWords(head.cluster), ...over, seen: row && { id: row.id, revision: row.revision } });
    },
    // Closes this press alone: the write of one can succeed after another press was opened.
    close: (p: Opened) => setOpened((now) => {
      if (now !== p) return now;
      back.current = true;
      return undefined;
    }),
    cancel: () => {
      back.current = true;
      setFinding(undefined);
      setOpened(undefined);
    },
  };
}

// Attach by name: every item of the kind that the cluster can name and that holds a version.
export function Finder({ items, kind, heads, cluster, panel }: { items: ReturnType<typeof useItems>; kind: Opened["kind"]; heads: readonly Head[]; cluster: string; panel: (p: Opened) => ReactNode }) {
  const { opened, finding, setFinding, waiting, still, open, cancel } = items;
  if (finding === undefined) return <p className="acts"><button type="button" className="outline" disabled={still} onClick={() => setFinding("")}>Attach a {kind}</button></p>;
  const found = heads.filter((f) => (f.cluster == null || f.cluster === cluster) && f.revision !== null && f.name.toLowerCase().includes(finding.trim().toLowerCase()))
    .sort((a, b) => a.name.localeCompare(b.name) || ownerWords(a.cluster).localeCompare(ownerWords(b.cluster)));
  return (
    <div className="finding">
      <label>Find a {kind}<input type="search" autoFocus value={finding} onChange={(e) => setFinding(e.target.value)} /></label>
      {found.length === 0 && <p>No {kind} has that name.</p>}
      <ul className="hits">
        {found.map((f) => {
          const at = `hit ${f.id}`;
          const coming = waiting(f.id).find((c) => c.act === "attach" && c.itemRevision === f.revision);
          const words = `${shown(f.name)} · ${ownerWords(f.cluster)} · version ${f.revisionNumber}`;
          return (
            <li key={f.id}>
              {opened?.at === at ? panel(opened) : coming !== undefined ? <p>{shown(f.name)} · {ownerWords(f.cluster)} · version {coming.itemRevisionNumber} waits here.</p>
                : <button type="button" className="outline hit" disabled={still} onClick={() => open(at, "attach", f, { revision: f.revision!, number: f.revisionNumber! })}>{words}</button>}
            </li>
          );
        })}
      </ul>
      {!found.some((f) => opened?.at === `hit ${f.id}`) && <p className="acts"><button type="button" className="outline" onClick={cancel}>Cancel</button></p>}
    </div>
  );
}

// What a press leaves at the machines outside the page's place, in the words of the sentence before it. `of` holds the
// versions of the name that the press could take away.
export function elsewhereWords(p: Opened, of: readonly { readonly owner: string; readonly number: number; readonly machines: Iterable<string> }[], page: readonly string[], roles: ReadonlyMap<string, string | null>): string {
  const outside = of.filter((s) => [...s.machines].some((m) => !page.includes(m)));
  const who = (some: typeof outside) => {
    const count = new Map<readonly [string, string], number>();
    for (const m of new Set(some.flatMap((s) => [...s.machines].filter((m) => !page.includes(m))))) {
      const kind = PEOPLE[roles.get(m) as keyof typeof PEOPLE] ?? NO_ROLE;
      count.set(kind, (count.get(kind) ?? 0) + 1);
    }
    return and([...count].map(([[one, many], n]) => `${n} ${n === 1 ? one : many}`).sort());
  };
  if (outside.length === 0) return "";
  if (p.act === "detach") return ` It stays on ${who(outside)}.`;
  return [...new Set(outside.map((s) => s.owner))].sort((a) => (a === p.owner ? -1 : 1)).map((owner) => {
    const some = outside.filter((s) => s.owner === owner);
    const numbers = [...new Set(some.map((s) => s.number))].sort((a, b) => a - b);
    const version = owner === p.owner ? "Version" : owner === "library" ? "The library's version" : "This cluster's version";
    return ` ${version}${numbers.length > 1 ? "s" : ""} ${and(numbers.map(String))} ${numbers.length > 1 ? "stay" : "stays"} on ${who(some)}.`;
  }).join("");
}

function Section({ editing, have }: { editing: Editing; have: readonly (Answer | MachineAnswer)[] }) {
  const { cluster, target, changes, author } = editing;
  const base = `/clusters/${encodeURIComponent(cluster)}/configuration`;
  const machine = "machine" in target ? target.machine : undefined;
  const got = useAnswers<Answer>(PLACES.filter((p) => !have.some((a) => "place" in a && a.place === p)).map((p) => `${base}?place=${p}`));
  const [list] = useList<Fragment>("/fragments", "", true);
  // Read only where a profile waits to be attached: whether its name can still take that version.
  const [profileList] = useList<S["ProfileBody"]>(changes.some((c) => c.act === "attach" && c.profile !== undefined) ? "/profiles" : "", "", true);
  const answers = [...have, ...(got?.flatMap((l) => (l.kind === "ok" ? [l.data] : [])) ?? [])];
  const stood = standing(answers);
  const pathOf = (revision: string) => `/fragment-revisions/${encodeURIComponent(revision)}`;
  const read = useEach(stood.map((s) => pathOf(s.revision)));
  const failed = got?.find((l) => l.kind !== "ok");
  const pending = usePending(failed ?? { kind: "loading" }, "the fragments");
  const listPending = usePending(list, "the list of fragments");
  const items = useItems(editing, "fragment");
  const { opened, box, waiting, still, open, close } = items;

  const frame = (children: ReactNode) => (
    <section className="fragments" aria-label="Fragments here" ref={box} tabIndex={-1}>
      <h3>Fragments here</h3>
      {children}
    </section>
  );
  if (failed !== undefined) return frame(pending);
  if (got === undefined || list.kind === "loading" || stood.some((s) => read.get(pathOf(s.revision)) === undefined)) return frame(<Loading what="the fragments" />);

  const places = answers.filter((a): a is Answer => "place" in a);
  const everyone = places.find((a) => a.place === "all")!;
  const members = [...everyone.machines, ...everyone.withoutRole];
  const roles = new Map(members.map((m) => [m.id, m.role]));
  const names = new Map(members.map((m) => [m.id, machineName(m.name)]));
  const own = machine === undefined ? places.find((a) => a.place === (target as { place: string }).place)! : undefined;
  const page = own === undefined ? [machine!] : own.machines.map((m) => m.id);
  const lines = linesAt(stood, own === undefined ? "machine" : own.place === "all" ? "all" : "role", page);
  const bodyOf = (s: Stood) => (read.get(pathOf(s.revision)) ?? undefined) as Revision | undefined;
  const heads = list.kind === "ok" ? list.data.items : [];
  // The profiles of the page's machines; none from a server that does not say them.
  const profiles = (everyone.profiles ?? []).filter((p) => p.machines.some((m) => page.includes(m)));
  const standingProfiles = new Set(profiles.map((p) => p.id));
  const told = answers.every((a) => attachedIn(a) !== undefined);
  const waitsAt = (m: string) => waitingAt(changes, m, roles, [...heads, ...(profileList.kind === "ok" ? profileList.data.items : [])]);
  // The profiles that still bring the revision to a machine of the page once the changes that wait are in.
  const bringing = (revision: string) => profiles.filter((x) => x.fragments.some((f) => f.revision === revision) && page.some((m) => x.machines.includes(m) && holds(x, waitsAt(m))));
  // Whether the machine keeps the revision, by itself or from a profile, once the changes that wait are in.
  const keeps = (s: Stood, cluster: string | null | undefined, m: string) => byItselfAfter({ name: s.name, revision: s.revision, cluster }, s.direct.has(m), waitsAt(m), heads)
    || (everyone.profiles ?? []).some((x) => x.machines.includes(m) && x.fragments.some((f) => f.revision === s.revision) && holds(x, waitsAt(m)));
  // What a detach of the fragment leaves to profiles, said by name. A server that does not say what is attached by
  // itself keeps the sentence that holds for any of them.
  const left = (name: string, revision: string) => {
    if (!told) return " A version that a profile brings stays.";
    const by = bringing(revision).map((x) => shown(x.name));
    const more = changes.some((c) => c.act === "attach" && c.profile !== undefined && page.some((m) => reaches(c, m, roles))) ? WAITING_PROFILE : "";
    if (by.length === 0) return more;
    const [noun, verb, they, them] = by.length === 1 ? ["Profile", "brings", by[0], "brings"] : ["Profiles", "bring", "they", "bring"];
    return ` ${noun} ${and(by)} ${verb} ${shown(name)} too, so it stays where ${they} ${them} it.${more}`;
  };
  const panel = (p: Opened) => {
    // An attach replaces by name, so the other owner's fragment of the name counts too; a detach takes this one alone.
    // Nothing is said of a version that could not be read: its owner and number are not known.
    const of = stood.flatMap((s) => {
      const body = s.name === p.name ? bodyOf(s) : undefined;
      return body !== undefined && (p.act === "attach" || ownerWords(body.cluster) === p.owner) ? [{ owner: ownerWords(body.cluster), number: body.number, machines: told ? [...s.machines].filter((m) => keeps(s, body.cluster, m)) : s.machines }] : [];
    });
    const name = shown(p.name);
    const lead = p.act === "attach"
      ? `${name} version ${p.number} (${p.owner}) comes to ${placeWords(target)}. Every other version of ${name} goes from ${machine !== undefined ? "it" : "these machines"}, wherever it stands now.`
      : `${name} (${p.owner}) goes from ${placeWords(target)}, wherever it stands now${"place" in target && target.place === "all" ? ", also from a machine that has it for itself" : ""}.`;
    return <Press key={`${p.at} ${p.act}`} editing={editing} opened={p} lead={lead} elsewhere={elsewhereWords(p, of, page, roles)} after={p.act === "detach" ? left(p.name, p.at) : ""} names={names} profiles={standingProfiles} reached={(c) => page.some((m) => reaches(c, m, roles))} close={() => close(p)} />;
  };

  const line = ({ stood: s, here: mine, on }: Line) => {
    const body = bodyOf(s);
    const head = body === undefined ? undefined : heads.find((f) => f.name === body.name && (f.cluster ?? null) === (body.cluster ?? null));
    const rows = head === undefined ? [] : waiting(head.id);
    const coming = rows.find((c) => c.act === "attach");
    const going = rows.some((c) => c.act === "detach");
    const direct = page.some((m) => s.direct.has(m));
    const newer = head?.revision != null && body !== undefined && head.revisionNumber! > body.number;
    // A library's older version can be attached while its name stands; the cluster's own only where it is the newest.
    // Beside a waiting attach only another version than it brings is offered.
    const offered = !direct || s.unread || head?.revision == null ? undefined
      : newer ? (coming?.itemRevision === head.revision ? undefined : { revision: head.revision, number: head.revisionNumber! })
        : coming === undefined && on < page.length && body !== undefined && (head.cluster == null || head.revision === s.revision) ? { revision: s.revision, number: body.number } : undefined;
    // The server refuses a version where a profile brings another one of the name to a machine of the page, unless a
    // change that waits there takes that profile away: its own, or an attach of either owner's profile of the name.
    const refused = offered !== undefined && profiles.some((p) => p.fragments.some((f) => f.fragment === s.name && f.revision !== offered.revision)
      && page.some((m) => p.machines.includes(m) && !changes.some((c) => (c.profile === p.id || (c.act === "attach" && c.profile !== undefined && c.itemName === p.name)) && reaches(c, m, roles))));
    const to = refused ? undefined : offered;
    const brings = [...s.profiles].filter(([, at]) => page.some((m) => at.has(m))).map(([p]) => p);
    const takes = direct && head !== undefined && !going;
    // "Too" where every machine of the page that has it gets it from a profile, and has it by itself somewhere.
    const everywhere = told && page.every((m) => !s.machines.has(m) || [...s.profiles.values()].some((at) => at.has(m)));
    const how = !direct ? "" : everywhere ? " too" : " to some of them";
    // A fragment of one machine is on a place's page only where its text cannot be read: it is named by its machines.
    const stands = s.kind === "all" ? TITLES.all
      : and([...new Set([...(told && s.direct.size > 0 ? s.direct : s.machines)].map((m) => (s.kind === "machine" ? names.get(m) : (TITLES as Record<string, string>)[roles.get(m) ?? ""]) ?? "a machine with no name or role"))].sort());
    const label = `${shown(s.name)}${body === undefined ? "" : ` (${ownerWords(body.cluster)})`}`;
    return (
      <li className="fragment" key={s.revision}>
        <div className="row">
          <span className="what"><b>{shown(s.name)}</b>{body === undefined ? " · its version could not be read" : ` · version ${body.number} · ${ownerWords(body.cluster)}`}{on < page.length && ` · on ${on} of ${page.length} machines`}{!mine && s.direct.size > 0 && ` · stands at ${stands}`}</span>
          {opened?.at !== s.revision && author && head !== undefined && (to !== undefined || takes) && (
            <span className="acts">
              {to !== undefined && <button type="button" className="outline" aria-label={`Attach ${label}, version ${to.number}`} disabled={still} onClick={() => open(s.revision, "attach", head, to)}>{body !== undefined && to.number !== body.number ? `Attach version ${to.number}` : "Attach"}</button>}
              {takes && <button type="button" className="outline" aria-label={`Detach ${label}`} disabled={still} onClick={() => open(s.revision, "detach", head)}>Detach</button>}
            </span>
          )}
        </div>
        {brings.length > 0 && <p>{brings.map((p) => `Profile ${shown(p)}`).join(", ")} brings it{how}.</p>}
        {s.unread && brings.length === 0 && <p>{told && !direct ? "Only a profile brings it." : "Whether a profile brings it cannot be read. Detach takes away only a copy attached by itself."}</p>}
        {newer && direct && coming?.itemRevision !== head.revision &&<p>Newer: version {head.revisionNumber}</p>}
        {coming !== undefined && <p>A change waits: version {coming.itemRevisionNumber} comes to {placeWords(target)}.</p>}
        {going && <p>A change waits: it goes from {placeWords(target)}.{(told ? bringing(s.revision).length : brings.length) > 0 && " A copy that a profile brings stays."}</p>}
        {opened?.at === s.revision && panel(opened)}
      </li>
    );
  };

  const unread = answers.some((a) => a.readable === false);

  return frame(
    <>
      {unread && <p>Other fragments cannot be listed now.</p>}
      {lines.length === 0 && !unread && <p className="none">No fragment gives a setting here.</p>}
      {lines.some((l) => l.here) && <ul>{lines.filter((l) => l.here).map(line)}</ul>}
      {lines.some((l) => !l.here) && (
        <>
          <h4>From other places</h4>
          <ul>{lines.filter((l) => !l.here).map(line)}</ul>
        </>
      )}
      {machine === undefined && <p className="muted">A fragment that stands at one machine only is listed on that machine's page.</p>}
      {listPending}
      {author && list.kind === "ok" && <Finder items={items} kind="fragment" heads={heads} cluster={cluster} panel={panel} />}
    </>,
  );
}

// What one press does, said before it, then the press and what became of it. `lead` and `after` are the item's own
// sentences, before and after what is said of the other machines; without a lead there is nothing to press, and `why`
// says why where that will not change. `profiles` are those that stand on the page's machines, and `reached` says
// whether a change that waits stands at a place of them.
export function Press({ editing, opened: p, lead, why, elsewhere, after, names, profiles, reached, close }: {
  editing: Editing; opened: Opened; lead: string | undefined; why?: string | undefined; elsewhere: string; after: string;
  names: ReadonlyMap<string, string | undefined>; profiles?: ReadonlySet<string>; reached?: (c: Change) => boolean; close: () => void;
}) {
  const { cluster, target, changes, off, ready, reading, gone } = editing;
  const writes = useWrites()!;
  const owners = useOwners(changes);
  const [w, send] = useSend();
  const [u, sendUndo] = useSend();
  const [seen, setSeen] = useState(p.seen);
  const [undone, setUndone] = useState<{ change: Change; label: string }>();
  const sending = w !== undefined && !startsNew(writes, w);
  const undoing = u !== undefined && !startsNew(writes, u);
  const replaces = seen !== undefined && !gone.has(seen.id);
  const sentences = lead === undefined ? undefined
    : `${lead}${"machine" in target ? ` Only ${placeWords(target)} changes.` : elsewhere}${after}${replaces ? " It takes the place of the change that waits." : ""} It waits; no machine gets it yet.`;
  const verb = p.act === "attach" ? "Attach" : "Detach";

  const write = () => send({
    method: "POST", path: changesPath(cluster), resource: changesPath(cluster),
    body: {
      ...("machine" in target ? { machine: target.machine } : { place: target.place }), act: p.act, [p.kind]: p.head,
      ...(p.revision !== undefined && { revision: p.revision }), ...(replaces && { baseRevision: seen.revision }),
    },
    settled: (o) => {
      if (o.kind === "refused" && o.problem?.["rule"] === "stale-base") {
        setSeen(typeof o.problem["change"] === "string" ? { id: o.problem["change"], revision: o.problem["revision"] as number } : undefined);
      }
      if (o.kind === "done") close();
      editing.reload();
    },
  });
  const undo = (change: Change) => {
    setUndone({ change, label: `${what(change, owners(change))}, ${placeTitle(change, target, names)}` });
    sendUndo(undoSpec(cluster, change, () => editing.removed(change.id), () => editing.reload()));
  };
  const now = changes.find((c) => c.id === undone?.change.id);
  const undoThat = (c: Change) => <p><button type="button" className="outline" aria-label={`Undo ${what(c, owners(c))}, ${placeTitle(c, target, names)}`} disabled={off !== undefined || undoing || editing.hold.waits} onClick={() => undo(c)}>Undo that change</button></p>;

  const said = (): ReactNode => {
    const o = w?.outcome;
    if (w === undefined) return null;
    if (o === undefined) return <Status>Changing</Status>;
    switch (o.kind) {
      case "done": return null;
      case "refused": {
        const rule = o.status === 409 ? o.problem?.["rule"] : undefined;
        if (rule === "comes-with-profile") {
          const named = o.problem?.["profile"] as { id?: string; name?: string } | undefined;
          const profile = shown(named?.name);
          // The way out: the line of the profile, or, where it only waits to be attached, the change that waits.
          const stands = named?.id !== undefined && (profiles?.has(named.id) ?? false);
          const rows = stands ? [] : changes.filter((c) => c.act === "attach" && c.profile === named?.id && (reached?.(c) ?? true));
          // The server does not say which of two brings it, so no Undo is offered where two wait.
          const row = rows.length === 1 ? rows[0] : undefined;
          return (
            <>
              <Status role="alert">Not changed: profile {profile} brings it. {row !== undefined ? `It waits to be attached at ${placeTitle(row, target, names)}. Undo that change first.` : rows.length > 1 ? "It waits to be attached in more than one place. Undo it on the page Changes first." : `Attach a newer ${profile} or detach it.`}</Status>
              {stands && <p><button type="button" className="outline" onClick={() => [...document.querySelectorAll<HTMLElement>("[data-profile]")].find((e) => e.dataset["profile"] === named.id)?.focus()}>Show profile {profile}</button></p>}
              {row !== undefined && undoThat(row)}
            </>
          );
        }
        if (rule === "overlaps") {
          if (typeof o.problem?.["change"] === "string" && gone.has(o.problem["change"])) return null;
          const other = changes.find((c) => c.id === o.problem?.["change"]);
          if (reading || !ready) return <Status role="alert">Not changed: the changes that wait were not as shown.</Status>;
          return other === undefined ? <Status role="alert">Not changed: a change that waits was in the way. Press again.</Status> : (
            <>
              <Status role="alert">Not changed: a change that waits is in the way: {what(other, owners(other))}, at {placeTitle(other, target, names)}. Undo it first.</Status>
              {undoThat(other)}
            </>
          );
        }
        if (rule === "stale-base") {
          const row = changes.find((c) => c.id === o.problem?.["change"]);
          return row === undefined ? <Status role="alert">Not changed: what waits here was not as shown. Press again.</Status>
            : <Status role="alert"><Who id={row.author} /> changed this at {when(row.at)}. Read it again, then press again.</Status>;
        }
        // The server's sentences about a profile speak of pins and revisions, which the page does not.
        const problemRule = p.kind === "profile" ? o.problem?.["rule"] : undefined;
        const words = problemRule === "revision-not-current" ? `Not attached: ${shown(p.name)} or one of its fragments has changed. Read the page again, then press again.`
          : problemRule === "library-removed" ? `Not attached: the library no longer offers ${shown(p.name)}.` : undefined;
        return <Refused problem={o.problem} status={o.status} verb="changed" cut={o.cut === true} words={words} />;
      }
      case "not-done": return <Status role="alert">Not changed: {o.why}.</Status>;
      case "set-aside":
        if (!o.ambiguous) return <Status role="alert">Not changed: {o.why}.</Status>;
      // falls through
      default: return <Status role="alert">It is not known whether this was changed.{writes.notices.includes(w) && " See the notice at the top of the page."}</Status>;
    }
  };

  return (
    <div className="press">
      {sentences !== undefined ? <p>{sentences}</p> : why !== undefined ? <Status role="alert">{why}</Status> : <Loading what="what the version brings" />}
      <p className="acts">
        <button type="button" disabled={sentences === undefined || off !== undefined || !ready || reading || sending || undoing || editing.hold.waits} onClick={write}>{verb}</button>
        <button type="button" className="outline" autoFocus disabled={sending} onClick={close}>Cancel</button>
      </p>
      <div data-testid="attach-answer">
        {said()}
        {u !== undefined && undone !== undefined && <UndoSaid w={u} label={undone.label} read={ready && !reading && (!staleUndo(u.outcome) || now?.revision !== undone.change.revision)} now={now} />}
      </div>
    </div>
  );
}

// The attaches and detaches that wait at the page's place and at the wider ones, for Waits here.
export function useItemWaits(wider: readonly Target[]): ReactNode {
  const editing = useChanging();
  const writes = useWrites()!;
  const [u, sendUndo] = useSend();
  const [undone, setUndone] = useState<{ change: Change; label: string }>();
  const owners = useOwners(editing?.changes ?? []);
  if (editing === undefined) return null;
  const { cluster, target, changes, author, off, ready, reading } = editing;
  const rows = changes.flatMap((c) => {
    const at = [target, ...wider].find((t) => here(c, t));
    return isItem(c) && at !== undefined ? [{ c, at }] : [];
  });
  if (rows.length === 0 && undone === undefined) return null;
  const undoing = u !== undefined && !startsNew(writes, u);
  const now = changes.find((c) => c.id === undone?.change.id);
  return (
    <>
      <ul className="item-waits">
        {rows.map(({ c, at }) => (
          <li className="waiting" key={c.id}>
            <b>{at === target || "machine" in at ? "Waits:" : `Waits at ${TITLES[at.place]}:`}</b> {what(c, owners(c))}, by <Who id={c.author} />, {when(c.at)}.{" "}
            {author && (
              <button type="button" className="outline" aria-label={`Undo ${what(c, owners(c))}, ${placeTitle(c, target)}`} disabled={off !== undefined || undoing}
                onClick={() => {
                  setUndone({ change: c, label: `${what(c, owners(c))}, ${placeTitle(c, target)}` });
                  sendUndo(undoSpec(cluster, c, () => editing.removed(c.id), () => editing.reload()));
                }}>Undo</button>
            )}
          </li>
        ))}
      </ul>
      {u !== undefined && undone !== undefined && <UndoSaid w={u} label={undone.label} read={ready && !reading && (!staleUndo(u.outcome) || now?.revision !== undone.change.revision)} now={now} />}
    </>
  );
}
