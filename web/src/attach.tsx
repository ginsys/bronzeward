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
import { linesAt, type Line, standing, type Stood } from "./standing.ts";
import { Loading, Refused, Status, when } from "./states.tsx";

type S = components["schemas"];
type Fragment = S["FragmentBody"];
type Revision = S["FragmentRevisionBody"];

// The first server revision that attaches and detaches a fragment.
const ATTACH_REVISION = 65;
const PLACES = ["all", "controlplane", "worker"] as const;
const PEOPLE = { controlplane: ["control plane", "control planes"], worker: ["worker", "workers"] } as const;
const NO_ROLE = ["machine with no role", "machines with no role"] as const;

const ownerWords = (cluster: string | null | undefined) => (cluster == null ? "library" : "this cluster's");
const isItem = (c: Change) => c.act === "attach" || c.act === "detach";
const placeTitle = (c: Change, t: Target, names?: ReadonlyMap<string, string | undefined>) => (c.machine !== undefined ? ("name" in t ? t.name : names?.get(c.machine) ?? "one machine") : (TITLES as Record<string, string>)[c.place] ?? shown(c.place));
const and = (all: readonly string[]) => (all.length < 2 ? all.join("") : `${all.slice(0, -1).join(", ")} and ${all.at(-1)}`);

// The page's place, as a sentence names it.
const placeWords = (t: Target) => ("machine" in t ? shown(t.name) : t.place === "all" ? "every machine" : `every ${t.place === "worker" ? "worker" : "control plane"}`);

// Whose fragment a row of the changes names, undefined while that is not read. The list is read only where a row needs it.
export function useOwners(changes: readonly Change[]): (c: Change) => string | undefined {
  const [list] = useList<Fragment>(changes.some((c) => c.fragment !== undefined) ? "/fragments" : "", "", true);
  return (c) => {
    const head = list.kind === "ok" ? list.data.items.find((f) => f.id === c.fragment) : undefined;
    return head === undefined ? undefined : ownerWords(head.cluster);
  };
}

// `have` are the configuration answers the page read itself: the section reads only the places the page lacks.
export function Fragments({ have }: { have: readonly (Answer | MachineAnswer)[] }) {
  const editing = useChanging();
  const revision = useServerRevision();
  return editing === undefined || (revision !== undefined && revision < ATTACH_REVISION) ? null : <Section editing={editing} have={have} />;
}

// One press that was opened: what it writes, and the waiting row of this fragment at this place as it was then.
interface Opened {
  readonly at: string;
  readonly act: "attach" | "detach";
  readonly head: string;
  readonly name: string;
  readonly owner: string;
  readonly revision?: string | undefined;
  readonly number?: number | undefined;
  readonly seen: { readonly id: string; readonly revision: number } | undefined;
}

function Section({ editing, have }: { editing: Editing; have: readonly (Answer | MachineAnswer)[] }) {
  const { cluster, target, changes, author, off, ready } = editing;
  const base = `/clusters/${encodeURIComponent(cluster)}/configuration`;
  const machine = "machine" in target ? target.machine : undefined;
  const got = useAnswers<Answer>(PLACES.filter((p) => !have.some((a) => "place" in a && a.place === p)).map((p) => `${base}?place=${p}`));
  const [list] = useList<Fragment>("/fragments", "", true);
  const answers = [...have, ...(got?.flatMap((l) => (l.kind === "ok" ? [l.data] : [])) ?? [])];
  const stood = standing(answers);
  const pathOf = (revision: string) => `/fragment-revisions/${encodeURIComponent(revision)}`;
  const read = useEach(stood.map((s) => pathOf(s.revision)));
  const failed = got?.find((l) => l.kind !== "ok");
  const pending = usePending(failed ?? { kind: "loading" }, "the fragments");
  const listPending = usePending(list, "the list of fragments");
  const [opened, setOpened] = useState<Opened>();
  const [finding, setFinding] = useState<string>();

  const box = useRef<HTMLElement>(null);
  const back = useRef(false);
  useEffect(() => {
    if (!back.current || !focusLost(document.activeElement, document.body)) return;
    back.current = false;
    box.current!.focus();
  });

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
  const waiting = (head: string) => changes.filter((c) => isItem(c) && here(c, target) && c.fragment === head);

  const open = (at: string, act: Opened["act"], head: Fragment, over: { revision?: string; number?: number } = {}) => {
    const row = waiting(head.id)[0];
    setOpened({ at, act, head: head.id, name: head.name, owner: ownerWords(head.cluster), ...over, seen: row && { id: row.id, revision: row.revision } });
  };
  const close = () => {
    back.current = true;
    setOpened(undefined);
  };
  // A profile that brings another version of the name to a machine of the page: the server would refuse this one.
  const inTheWay = (name: string, revision: string): string | undefined => stood.filter((o) => o.name === name && o.revision !== revision)
    .flatMap((o) => [...o.profiles]).find(([, at]) => page.some((m) => at.has(m)))?.[0];
  // While the page holds a newer answer back, what is listed here may no longer stand.
  const still = off !== undefined || !ready || editing.hold.waits;
  // What the press leaves at the machines outside the page's place, in the words of the sentence before it.
  const elsewhere = (p: Opened): string => {
    // An attach replaces by name, so the other owner's fragment of the name counts too; a detach takes this one alone.
    // Nothing is said of a version that could not be read: its owner and number are not known.
    const outside = stood.filter((s) => s.name === p.name && bodyOf(s) !== undefined && (p.act === "attach" || ownerWords(bodyOf(s)!.cluster) === p.owner) && [...s.machines].some((m) => !page.includes(m)));
    const who = (of: readonly Stood[]) => {
      const count = new Map<readonly [string, string], number>();
      for (const m of new Set(of.flatMap((s) => [...s.machines].filter((m) => !page.includes(m))))) {
        const kind = PEOPLE[roles.get(m) as keyof typeof PEOPLE] ?? NO_ROLE;
        count.set(kind, (count.get(kind) ?? 0) + 1);
      }
      return and([...count].map(([[one, many], n]) => `${n} ${n === 1 ? one : many}`).sort());
    };
    if (outside.length === 0) return "";
    if (p.act === "detach") return ` It stays on ${who(outside)}.`;
    const ownerOf = (s: Stood) => ownerWords(bodyOf(s)!.cluster);
    return [...new Set(outside.map(ownerOf))].sort((a) => (a === p.owner ? -1 : 1)).map((owner) => {
      const of = outside.filter((s) => ownerOf(s) === owner);
      const numbers = [...new Set(of.map((s) => bodyOf(s)!.number))].sort((a, b) => a - b);
      const version = owner === p.owner ? "Version" : owner === "library" ? "The library's version" : "This cluster's version";
      return ` ${version}${numbers.length > 1 ? "s" : ""} ${and(numbers.map(String))} ${numbers.length > 1 ? "stay" : "stays"} on ${who(of)}.`;
    }).join("");
  };
  const panel = (p: Opened) => <Press key={`${p.at} ${p.act}`} editing={editing} opened={p} elsewhere={elsewhere(p)} barred={p.act === "attach" ? inTheWay(p.name, p.revision!) : undefined} names={names} close={close} />;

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
    const wanted = !direct || s.unread || head?.revision == null ? undefined
      : newer ? (coming?.itemRevision === head.revision ? undefined : { revision: head.revision, number: head.revisionNumber! })
        : coming === undefined && on < page.length && body !== undefined && (head.cluster == null || head.revision === s.revision) ? { revision: s.revision, number: body.number } : undefined;
    const barred = wanted && inTheWay(s.name, wanted.revision);
    const to = barred === undefined ? wanted : undefined;
    const brings = [...s.profiles].filter(([, at]) => page.some((m) => at.has(m))).map(([p]) => p);
    const takes = direct && head !== undefined && !going;
    // A fragment of one machine is on a place's page only where its text cannot be read: it is named by its machines.
    const stands = s.kind === "all" ? TITLES.all
      : and([...new Set([...s.machines].map((m) => (s.kind === "machine" ? names.get(m) : (TITLES as Record<string, string>)[roles.get(m) ?? ""]) ?? "a machine with no name or role"))].sort());
    const label = `${shown(s.name)}${body === undefined ? "" : ` (${ownerWords(body.cluster)})`}`;
    return (
      <li className="fragment" key={s.revision}>
        <div className="row">
          <span className="what"><b>{shown(s.name)}</b>{body === undefined ? " · its version could not be read" : ` · version ${body.number} · ${ownerWords(body.cluster)}`}{on < page.length && ` · on ${on} of ${page.length} machines`}{!mine && ` · stands at ${stands}`}</span>
          {opened?.at !== s.revision && author && head !== undefined && (to !== undefined || takes) && (
            <span className="acts">
              {to !== undefined && <button type="button" className="outline" aria-label={`Attach ${label}, version ${to.number}`} disabled={still} onClick={() => open(s.revision, "attach", head, to)}>Attach</button>}
              {takes && <button type="button" className="outline" aria-label={`Detach ${label}`} disabled={still} onClick={() => open(s.revision, "detach", head)}>Detach</button>}
            </span>
          )}
        </div>
        {brings.length > 0 && <p>{brings.map((p) => `Profile ${shown(p)}`).join(", ")} brings it{direct ? " to some of them" : ""}.</p>}
        {s.unread && brings.length === 0 && <p>Whether a profile brings it cannot be read. Detach takes away only a copy attached by itself.</p>}
        {newer && direct && coming?.itemRevision !== head.revision &&<p>Newer: version {head.revisionNumber}</p>}
        {barred !== undefined && <p>Version {wanted!.number} cannot be attached here: profile {shown(barred)} brings another one.</p>}
        {coming !== undefined && <p>A change waits: version {coming.itemRevisionNumber} comes to {placeWords(target)}.</p>}
        {going && <p>A change waits: it goes from {placeWords(target)}.</p>}
        {opened?.at === s.revision && panel(opened)}
      </li>
    );
  };

  const found = heads.filter((f) => (f.cluster == null || f.cluster === cluster) && f.revision !== null && f.name.toLowerCase().includes((finding ?? "").trim().toLowerCase()))
    .sort((a, b) => a.name.localeCompare(b.name) || ownerWords(a.cluster).localeCompare(ownerWords(b.cluster)));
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
      {author && list.kind === "ok" && (finding === undefined
        ? <p className="acts"><button type="button" className="outline" disabled={still} onClick={() => setFinding("")}>Attach a fragment</button></p>
        : (
          <div className="finding">
            <label>Find a fragment<input type="search" autoFocus value={finding} onChange={(e) => setFinding(e.target.value)} /></label>
            {found.length === 0 && <p>No fragment has that name.</p>}
            <ul className="hits">
              {found.map((f) => {
                const at = `hit ${f.id}`;
                const coming = waiting(f.id).find((c) => c.act === "attach" && c.itemRevision === f.revision);
                const barred = inTheWay(f.name, f.revision!);
                const words = `${shown(f.name)} · ${ownerWords(f.cluster)} · version ${f.revisionNumber}`;
                return (
                  <li key={f.id}>
                    {opened?.at === at ? panel(opened) : coming !== undefined ? <p>{shown(f.name)} · {ownerWords(f.cluster)} · version {coming.itemRevisionNumber} waits here.</p>
                      : barred !== undefined ? <p>{words} cannot be attached here: profile {shown(barred)} brings another one.</p>
                      : <button type="button" className="outline hit" disabled={still} onClick={() => open(at, "attach", f, { revision: f.revision!, number: f.revisionNumber! })}>{words}</button>}
                  </li>
                );
              })}
            </ul>
            {!found.some((f) => opened?.at === `hit ${f.id}`) && <p className="acts"><button type="button" className="outline" onClick={() => { back.current = true; setFinding(undefined); setOpened(undefined); }}>Cancel</button></p>}
          </div>
        ))}
    </>,
  );
}

// What one press does, said before it, then the press and what became of it.
function Press({ editing, opened: p, elsewhere, barred, names, close }: { editing: Editing; opened: Opened; elsewhere: string; barred: string | undefined; names: ReadonlyMap<string, string | undefined>; close: () => void }) {
  const { cluster, target, changes, off, ready, reading, gone } = editing;
  const writes = useWrites()!;
  const owners = useOwners(changes);
  const [w, send] = useSend();
  const [u, sendUndo] = useSend();
  const [seen, setSeen] = useState(p.seen);
  const [undone, setUndone] = useState<{ change: Change; label: string }>();
  const sending = w !== undefined && !startsNew(writes, w);
  const undoing = u !== undefined && !startsNew(writes, u);
  const one = "machine" in target;
  const to = placeWords(target);
  const name = shown(p.name);
  const replaces = seen !== undefined && !gone.has(seen.id);
  const sentences = `${p.act === "attach"
    ? `${name} version ${p.number} (${p.owner}) comes to ${to}. Every other version of ${name} goes from ${one ? "it" : "these machines"}, wherever it stands now.`
    : `${name} (${p.owner}) goes from ${to}, wherever it stands now${"place" in target && target.place === "all" ? ", also from a machine that has it for itself" : ""}.`}${one ? ` Only ${to} changes.` : elsewhere}${p.act === "detach" ? " A version that a profile brings stays." : ""}${replaces ? " It takes the place of the change that waits." : ""} It waits; no machine gets it yet.`;
  const verb = p.act === "attach" ? "Attach" : "Detach";

  const write = () => send({
    method: "POST", path: changesPath(cluster), resource: changesPath(cluster),
    body: {
      ...("machine" in target ? { machine: target.machine } : { place: target.place }), act: p.act, fragment: p.head,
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

  const said = (): ReactNode => {
    const o = w?.outcome;
    if (w === undefined) return null;
    if (o === undefined) return <Status>Changing</Status>;
    switch (o.kind) {
      case "done": return null;
      case "refused": {
        const rule = o.status === 409 ? o.problem?.["rule"] : undefined;
        if (rule === "comes-with-profile") {
          const profile = shown((o.problem?.["profile"] as { name?: string } | undefined)?.name);
          return <Status role="alert">Not changed: {profile} brings it. Attach a newer {profile} or detach it. Attaching and detaching a profile is not built yet.</Status>;
        }
        if (rule === "overlaps") {
          if (typeof o.problem?.["change"] === "string" && gone.has(o.problem["change"])) return null;
          const other = changes.find((c) => c.id === o.problem?.["change"]);
          if (reading || !ready) return <Status role="alert">Not changed: the changes that wait were not as shown.</Status>;
          return other === undefined ? <Status role="alert">Not changed: a change that waits was in the way. Press again.</Status> : (
            <>
              <Status role="alert">Not changed: a change that waits is in the way: {what(other, owners(other))}, at {placeTitle(other, target, names)}. Undo it first.</Status>
              <p><button type="button" className="outline" aria-label={`Undo ${what(other, owners(other))}, ${placeTitle(other, target, names)}`} disabled={off !== undefined || undoing || editing.hold.waits} onClick={() => undo(other)}>Undo that change</button></p>
            </>
          );
        }
        if (rule === "stale-base") {
          const row = changes.find((c) => c.id === o.problem?.["change"]);
          return row === undefined ? <Status role="alert">Not changed: what waits here was not as shown. Press again.</Status>
            : <Status role="alert"><Who id={row.author} /> changed this at {when(row.at)}. Read it again, then press again.</Status>;
        }
        return <Refused problem={o.problem} status={o.status} verb="changed" cut={o.cut === true} />;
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
      <p>{sentences}</p>
      <p className="acts">
        <button type="button" disabled={off !== undefined || !ready || reading || sending || undoing || editing.hold.waits || barred !== undefined} onClick={write}>{verb}</button>
        <button type="button" className="outline" autoFocus disabled={sending} onClick={close}>Cancel</button>
      </p>
      {barred !== undefined && <p>Version {p.number} cannot be attached here: profile {shown(barred)} brings another one.</p>}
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
