// Changing a setting on the page Configuration (ginsys/bronzeward#1731, persistence-api.md §3.7): each row shows the change
// that waits at the page's place, with Undo, and opens a panel that writes one. The server decides what may be written; the
// page shows its sentence. A typed value goes to the write and nowhere else.

import { createContext, type FormEvent, type ReactNode, useContext, useEffect, useId, useRef, useState } from "react";
import { fieldFor, type Field, typed } from "./change-value.ts";
import { type Change, CHANGES_REVISION, changesPath, what, words } from "./changes.ts";
import { Happens, staleUndo, UndoSaid, undoSpec } from "./changes.tsx";
import { takesAt } from "./config-tree.ts";
import { type Named, type Row, type Said, settingName } from "./configuration-rows.ts";
import { type Hold, shown, Source, TITLES, Value } from "./configuration.tsx";
import { startsNew, useSend, useUnsaved, useWrites, NO_ASSIST } from "./forms.tsx";
import { Ref, useList } from "./list.tsx";
import { Who } from "./principals.tsx";
import { CARD_KINDS } from "./setting-list.ts";
import { focusLost, useGate, useRolesFor, useServerRevision } from "./shell.tsx";
import { Refused, Status, when } from "./states.tsx";
import type { FormSchema } from "./talos-schema.ts";
import type { Write } from "./write.ts";

// The old list of network cards, which is one setting.
export const CARD_LIST = "/machine/network/interfaces";

// The first server revision that takes all three acts.
const ACTS_REVISION = Math.max(CHANGES_REVISION, 58);

export type Target = { readonly place: "all" | "controlplane" | "worker" } | { readonly machine: string; readonly name: string };

export interface Editing {
  readonly cluster: string;
  readonly target: Target;
  readonly schema: FormSchema | undefined;
  // Whether this person may type here; Undo needs the role alone.
  readonly may: boolean;
  readonly author: boolean;
  // Why a control of this person is off now.
  readonly off: string | undefined;
  // Whether the whole list is read, and whether it is being read again.
  readonly ready: boolean;
  readonly reading: boolean;
  readonly changes: readonly Change[];
  readonly reload: () => void;
  // How often `reload` was called, so that what a write or an Undo changes is read again.
  readonly written: number;
  // Whether nobody may type here now (`unable`), so that no panel stays open.
  readonly shut: boolean;
  // The changes that were undone on this page, which `changes` no longer names.
  readonly gone: ReadonlySet<string>;
  readonly removed: (id: string) => void;
  readonly hold: Hold;
  // The setting that was just added here, whose line takes the cursor when it is drawn.
  readonly landed: string | undefined;
  readonly land: (setting: string | undefined) => void;
  // Whether the network cards were opened, and the card that the last Change at one of its settings named.
  readonly cards: { readonly card: string | undefined; readonly times: number } | undefined;
  readonly openCards: (card?: string) => void;
}

const Context = createContext<Editing | undefined>(undefined);

const UNREAD = "The changes that wait could not be read, so no setting can be changed here now.";

// The changes of the cluster for the rows under it, and what the page says of them once. `unable` is why nobody may type
// here, where that is so.
export function Changing({ cluster, target, schema, hold, unable, children }: { cluster: string; target: Target; schema: FormSchema | undefined; hold: Hold; unable?: string | undefined; children: ReactNode }) {
  const revision = useServerRevision();
  const on = revision === undefined || revision >= ACTS_REVISION;
  const [n, setN] = useState(0);
  const [list, , reading] = useList<Change>(on ? changesPath(cluster) : "", "", true, undefined, n);
  const [gone, setGone] = useState<ReadonlySet<string>>(new Set());
  const [landed, land] = useState<string>();
  const [cards, setCards] = useState<Editing["cards"]>();
  const openCards = (card?: string) => setCards((c) => ({ card, times: (c?.times ?? 0) + 1 }));
  const author = useRolesFor({ cluster }).includes("author");
  const off = useGate(["author"], { cluster });
  if (!on) return <>{children}</>;
  const ready = list.kind === "ok" && list.data.next === undefined;
  // A change written again between two pages is read twice; the later page holds what it says now.
  const changes = list.kind === "ok" ? [...new Map(list.data.items.map((c) => [c.id, c])).values()].filter((c) => !gone.has(c.id)) : [];
  const count = changes.length === 0 ? "none waits" : changes.length === 1 ? "1 waits" : `${changes.length} wait`;
  const value: Editing = {
    cluster, target, schema, author, off, ready, reading, changes, gone, hold, landed, land, cards, openCards, may: author && unable === undefined, shut: unable !== undefined, written: n,
    reload: () => setN((x) => x + 1), removed: (id) => setGone((g) => new Set(g).add(id)),
  };
  return (
    <Context.Provider value={value}>
      <p>A change that you make here waits. No machine gets it yet: saving comes in a later step. <Ref to={changesPath(cluster)}>{ready ? `Changes (${count})` : "Changes"}</Ref></p>
      {!ready && (list.kind === "loading" ? <p>Reading the changes that wait.</p> : <Status>{UNREAD}</Status>)}
      {!author ? <p>Changing a setting needs the role author.</p> : unable !== undefined ? <p>{unable}</p> : off !== undefined && <p>{off}</p>}
      {children}
    </Context.Provider>
  );
}

export const useChanging = (): Editing | undefined => useContext(Context);

export function RowChange({ row, role }: { row: Named; role: string }) {
  const editing = useContext(Context);
  return editing === undefined ? null : <Changeable editing={editing} row={row} role={role} />;
}

const ACTS = ["set", "unset", "leave-out"];
export const here = (c: Change, t: Target) => ("machine" in t ? c.machine === t.machine : c.machine === undefined && c.place === t.place);
const placeTitle = (c: Change, t: Target) => (c.machine !== undefined ? ("name" in t ? t.name : "one machine") : (TITLES as Record<string, string>)[c.place] ?? shown(c.place));
const forWords = (t: Target) =>
  "machine" in t ? `For ${t.name} only.` : t.place === "all" ? "For all machines." : t.place === "worker" ? "For the workers only." : "For the control planes only.";

// Whether the machine's own text speaks at the row's setting or inside it; a block around it is not the row's to remove.
const ownSpeaks = (row: Row): boolean => {
  const inside = `${row.document || "v1alpha1"} ${row.pointer}/`;
  return [row.from, ...row.beats, ...row.sides, ...(row.same ?? [])].some((s) => s?.own === true && (s.at === undefined || s.at.startsWith(inside)));
};

const covers = (outer: string, inner: string) => inner === outer || inner.startsWith(`${outer}/`);

// What is left once the machine's own setting is removed, said only where the answer shows it and no other change can
// alter it.
function left(row: Row, role: string, changes: readonly Change[]): ReactNode {
  const elsewhere = changes.some((c) => c.machine === undefined && (c.pointer === undefined || (c.document ?? "") === row.document && (covers(c.pointer, row.pointer) || covers(row.pointer, c.pointer))));
  const others = [row.from, ...row.beats, ...row.sides, ...(row.same ?? [])].filter((s): s is Said => s !== undefined && s.own !== true);
  const [first, second] = others;
  const decide = "the other lines here then decide.";
  if (elsewhere || row.note !== undefined) return decide;
  if (first === undefined) return "no other place sets it.";
  // Only one other text, and of this very setting, says what is left: a release or a block can give more.
  if (second !== undefined || first.at !== undefined) return decide;
  if (first.outcome.kind === "value") return <>it is then <Value of={first.outcome} />, from <Source said={first} role={role} />.</>;
  if (first.outcome.kind === "left-out") return <>it is then left out, by <Source said={first} role={role} />.</>;
  return decide;
}

type Act = "set" | "unset" | "leave-out";

// A setting that has no line yet: its panel is open from the start, with the fields that name it above the value.
export interface Added {
  readonly fields: ReactNode;
  // Whether something stands in those fields.
  readonly typed: boolean;
  // Why this cannot be sent as named.
  readonly check: () => string | undefined;
  readonly done: () => void;
  readonly close: () => void;
}

// What became of a write of a change. `mine` is the change that waits at what was written, `undoButton` what takes away
// another one that is in the way.
export function writeSaid(w: Write, { changes, ready, reading }: Pick<Editing, "changes" | "ready" | "reading">, mine: Change | undefined,
  writes: NonNullable<ReturnType<typeof useWrites>>, undoButton: ((c: Change) => ReactNode) | undefined): ReactNode {
  const o = w.outcome;
  if (o === undefined) return <Status>Changing</Status>;
  switch (o.kind) {
    case "done": return null;
    case "refused": {
      const rule = o.status === 409 ? o.problem?.["rule"] : undefined;
      if ((rule === "stale-base" || rule === "overlaps") && (reading || !ready)) return <Status role="alert">Not changed: the changes that wait were not as shown.</Status>;
      if (rule === "stale-base") {
        return mine === undefined || mine.revision !== o.problem?.["revision"] ? <Status role="alert">Not changed: what waits here was not as shown. Press again.</Status>
          : <Status role="alert"><Who id={mine.author} /> changed this at {when(mine.at)}. Read it above; press again to replace it.</Status>;
      }
      if (rule === "overlaps") {
        const other = changes.find((c) => c.id === o.problem?.["change"]);
        return other === undefined ? <Status role="alert">Not changed: a change that waits was in the way. Press again.</Status> : (
          <>
            <Status role="alert">A change that waits holds this setting or is inside it. Waiting at {shown(words(other) ?? "")}: <Happens change={other} />. Undo it first.</Status>
            {undoButton?.(other)}
          </>
        );
      }
      return <Refused problem={o.problem} status={o.status} verb="changed" cut={o.cut === true} />;
    }
    case "not-done": return <Status role="alert">Not changed: {o.why}.</Status>;
    case "set-aside":
      if (!o.ambiguous) return <Status role="alert">Not changed: {o.why}.</Status>;
    // falls through
    default: return <Status role="alert">It is not known whether this was changed.{writes.notices.includes(w) && " See the notice at the top of the page."}</Status>;
  }
}

// `bare` is a line that no place gives, so nothing can be left out or removed there; `waits` says where its change waits,
// when that is not this page's place; `touched` tells that the person acted on it.
export function Changeable({ editing, row, role, added, bare = added !== undefined, waits, touched }: { editing: Editing; row: Named; role: string; added?: Added | undefined; bare?: boolean; waits?: string | undefined; touched?: (() => void) | undefined }) {
  const { cluster, target, changes, may, shut, author, off, ready, reading, gone, hold } = editing;
  const writes = useWrites()!;
  const then = useId();
  const [w, send] = useSend();
  const [u, sendUndo] = useSend();
  const start = () => {
    const { kind, path } = settingName(row.document, row.pointer);
    return fieldFor(editing.schema && takesAt(editing.schema, kind, path), undefined);
  };
  const [opened, setOpened] = useState<{ field: Field; dropped: number; hides: boolean } | undefined>(() => (added === undefined ? undefined : { field: start(), dropped: hold.dropped, hides: false }));
  const secret = row.outcome.kind === "secret";
  const hides = secret || row.outcome.kind === "withheld" || row.outcome.kind === "not-told";
  // A panel goes, with its text, once the value that it opened on is hidden from this person.
  if (opened !== undefined && (shut || (hides && !opened.hides))) setOpened(undefined);
  const field = opened?.dropped === hold.dropped ? opened.field : undefined;
  const [text, setText] = useState(() => opened?.field.text ?? "");
  // The write that stood when the panel was opened, whose answer is not this panel's.
  const [before, setBefore] = useState<Write>();
  const [refused, setRefused] = useState<string>();
  const [undone, setUndone] = useState<{ change: Change; label: string }>();
  // The waiting change as the person saw it when the panel opened, whose revision the server checks.
  const [seen, setSeen] = useState<{ id: string; revision: number }>();
  // Which opening of the panel this is: the answer to a write of an earlier one says nothing of its base.
  const opening = useRef(0);
  // Under another typed name the panel writes another setting, of which what was answered for the one before says nothing.
  const writing = `${row.document} ${row.pointer}`;
  const [answeredFor, setAnsweredFor] = useState(writing);
  if (answeredFor !== writing) {
    setAnsweredFor(writing);
    setBefore(w);
    setRefused(undefined);
    setSeen(undefined);
  }

  const { kind, path, title } = settingName(row.document, row.pointer);
  const label = `${shown(title)} ${shown(row.name)}`;
  const mine = changes.filter((c) => ACTS.includes(c.act) && here(c, target) && (c.document ?? "") === row.document && (c.pointer ?? "") === row.pointer)
    .reduce<Change | undefined>((a, b) => (a === undefined || b.revision > a.revision ? b : a), undefined);
  const roleRow = row.document === "" && row.pointer === "/machine/type";
  // A whole document takes no value, and can still be left out.
  const canSet = row.pointer !== "" && row.outcome.kind !== "not-told";
  const canLeave = !bare && row.outcome.kind !== "left-out" && row.outcome.kind !== "not-told";
  const canRemove = "machine" in target && ownSpeaks(row);
  const offered = may && !secret && !roleRow && (canSet || canLeave || canRemove);
  const sending = w !== undefined && !startsNew(writes, w);
  // The change that a refusal for a stale base named.
  const stale = w?.outcome?.kind === "refused" && w.outcome.problem?.["rule"] === "stale-base" && typeof w.outcome.problem["change"] === "string"
    ? { id: w.outcome.problem["change"], revision: w.outcome.problem["revision"] as number } : undefined;
  // Once that change is undone here, the refusal says nothing any more.
  const answered = w === before || (stale !== undefined && gone.has(stale.id)) ? undefined : w;

  const dirty = field !== undefined && (text !== field.text || added?.typed === true);
  // A name that the person typed stands in no other words than the field's.
  useUnsaved(added === undefined ? `the setting ${label}` : "the setting that you add", dirty);
  // A panel for an added setting that would close closes the whole of it.
  const closeAdded = field === undefined ? added?.close : undefined;
  useEffect(() => closeAdded?.(), [closeAdded]);
  const panel = useId();
  const { typing } = hold;
  useEffect(() => (dirty ? () => typing(panel, false) : undefined), [dirty, panel, typing]);

  const box = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const answer = useRef<HTMLDivElement>(null);
  // Whether the cursor comes back at the next drawing, to the field where a panel is open then and else to the row; not
  // where the person moved on to another row or control meanwhile.
  const go = useRef(false);
  useEffect(() => {
    if (!go.current) return;
    const at = document.activeElement;
    if (!focusLost(at, document.body) && !box.current!.contains(at)) return void (go.current = false);
    const next = input.current ?? opener.current ?? answer.current;
    if (next === null || next.matches(":disabled, fieldset:disabled *")) return;
    go.current = false;
    next.focus();
  });

  const openPanel = () => {
    const from = mine?.act === "set" ? mine.value : mine === undefined && row.outcome.kind === "value" ? row.outcome.text : undefined;
    const opens = fieldFor(editing.schema && takesAt(editing.schema, kind, path), from);
    setOpened({ field: opens, dropped: hold.dropped, hides });
    setText(opens.text);
    setBefore(w);
    setRefused(undefined);
    setSeen(mine && { id: mine.id, revision: mine.revision });
    opening.current++;
    go.current = true;
    touched?.();
  };
  const close = () => {
    if (added !== undefined) return added.close();
    setOpened(undefined);
    go.current = true;
  };

  const readAgain = () => {
    go.current = true;
    hold.readAgain();
  };

  const write = (act: Act) => {
    let value: string | undefined;
    const no = (why: string) => {
      setRefused(why);
      setBefore(w);
      go.current = true;
    };
    const unnamed = added?.check();
    if (unnamed !== undefined) return no(unnamed);
    if (act === "set") {
      const t = typed(field!, text);
      if ("refused" in t) return no(t.refused);
      value = t.yaml;
    }
    setRefused(undefined);
    // A change that was undone here, from this row or another, is no base any more.
    const base = seen !== undefined && !gone.has(seen.id) ? seen : undefined;
    const sentFrom = opening.current;
    send({
      method: "POST", path: changesPath(cluster), resource: changesPath(cluster),
      body: {
        ...("machine" in target ? { machine: target.machine } : { place: target.place }), act,
        ...(row.document !== "" && { document: row.document }), pointer: row.pointer,
        ...(value !== undefined && { value }), ...(base !== undefined && { baseRevision: base.revision }),
      },
      settled: (o) => {
        // A refusal for a stale base names the change that waits now, so the next press is about that one.
        if (sentFrom === opening.current && o.kind === "refused" && o.problem?.["rule"] === "stale-base") {
          setSeen(typeof o.problem["change"] === "string" ? { id: o.problem["change"], revision: o.problem["revision"] as number } : undefined);
        }
        if (o.kind !== "done") go.current = true;
        else if (added !== undefined) added.done();
        else close();
        editing.reload();
      },
    });
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (canSet && !held) write("set");
  };

  const undo = (change: Change) => {
    const named = `${shown(words(change) ?? `the change "${what(change)}"`)}, ${placeTitle(change, target)}`;
    setUndone({ change, label: named });
    touched?.();
    sendUndo(undoSpec(cluster, change, () => editing.removed(change.id), () => {
      go.current = true;
      editing.reload();
    }));
  };
  const undoing = u !== undefined && !startsNew(writes, u);
  const undoButton = (change: Change) => author && (
    <button type="button" className="outline" aria-label={`Undo ${words(change) === undefined ? label : shown(words(change)!)}, ${placeTitle(change, target)}`}
      disabled={off !== undefined || sending || undoing} onClick={() => undo(change)}>Undo</button>
  );
  const now = changes.find((c) => c.id === undone?.change.id);

  const said = (): ReactNode => {
    if (refused !== undefined) return <Status role="alert">{refused}</Status>;
    return answered === undefined ? null : writeSaid(answered, { changes, ready, reading }, mine, writes, undoButton);
  };

  // A card is typed whole, in the card's own form: the server takes no write of one of its settings.
  const ofCard = added === undefined && (row.document === "" ? row.pointer === CARD_LIST || row.pointer.startsWith(`${CARD_LIST}/`) : CARD_KINDS.includes(kind));

  const held = !ready || reading || undoing || !offered || off !== undefined;
  const hint = field === undefined ? undefined
    : field.kind === "list" ? "One value on each line. Spaces around a value and empty lines are left out."
    : field.kind === "yaml" ? "Write it as YAML: a text that looks like a number takes quotes, such as \"110\"."
    : undefined;
  const set = (value: string) => {
    typing(panel, value !== field!.text);
    setText(value);
    setRefused(undefined);
  };
  const common = { value: text, ref: input as never, ...NO_ASSIST };

  return (
    <div className="changing" ref={box}>
      {mine !== undefined && added === undefined && (
        <p className="waiting"><b>{waits === undefined ? "Waits:" : `Waits at ${waits}:`}</b> <Happens change={mine} />, by <Who id={mine.author} />, {when(mine.at)}. {undoButton(mine)}</p>
      )}
      {may && secret && <p className="note">A password or key cannot be typed here yet.</p>}
      {may && roleRow && <p className="note">A machine's role is not changed here.</p>}
      {may && ofCard && (!("machine" in target) ? <p className="note">A network card is changed on a machine's page.</p>
        : row.document === "" ? <button type="button" className="outline" onClick={() => editing.openCards()}>Change a network card</button>
          : kind === "LinkConfig" || kind === "DHCPv4Config"
            ? <button type="button" className="outline" aria-label={`Change ${label}`} onClick={() => editing.openCards(row.document.slice(kind.length + 1))}>Change</button>
            : <p className="note">This setting of a network card is changed in the configuration text.</p>)}
      {offered && !ofCard && ready && field === undefined && (
        <button type="button" className="outline" ref={opener} aria-label={`Change ${label}`} aria-expanded={false} onClick={openPanel}>Change</button>
      )}
      {field !== undefined && (
        <form className="change" onSubmit={submit} noValidate>
          <fieldset disabled={sending}>
            <legend className="sr-only">{added === undefined ? `Change ${label}` : "The setting that you add"}</legend>
            <p>{forWords(target)}{mine !== undefined && added === undefined && <> A change by <Who id={mine.author} /> waits here.</>}</p>
            {added?.fields}
            {canSet && (
              <label>New value{hint !== undefined && <small> {hint}</small>}
                {field.kind === "choice" ? (
                  <select {...common} onChange={(e) => set(e.target.value)}>
                    {field.from === undefined && <option value="">Choose one</option>}
                    {field.options!.map((o) => <option key={o} value={o}>{o}</option>)}
                  </select>
                ) : field.kind === "text" || field.kind === "whole"
                  ? <input {...common} type="text" inputMode={field.kind === "whole" ? "numeric" : undefined} onChange={(e) => set(e.target.value)} />
                  : <textarea {...common} rows={Math.min(12, Math.max(3, text.split("\n").length + 1))} onChange={(e) => set(e.target.value)} />}
              </label>
            )}
            {hold.waits && dirty && (
              <>
                <Status>The page read a newer answer and holds it back while you type. Read again shows it now: the open fields close, and what you typed in them is gone.</Status>
                <p><button type="button" className="outline" onClick={readAgain}>Read again</button></p>
              </>
            )}
            <p className="acts">
              {canSet && <button type="submit" disabled={held}>{added === undefined ? "Change" : "Add"}</button>}
              {canLeave && <button type="button" className="outline" disabled={held} onClick={() => write("leave-out")}>Leave it out here</button>}
              {canRemove && <button type="button" className="outline" aria-describedby={then} disabled={held} onClick={() => write("unset")}>Remove this machine's setting</button>}
              <button type="button" className="outline" ref={canSet ? undefined : (input as never)} onClick={close}>Cancel</button>
            </p>
            {canRemove && <p className="then" id={then}>If you remove this machine's setting: {left(row, role, changes)}</p>}
          </fieldset>
        </form>
      )}
      <div data-testid="change-answer" ref={answer} tabIndex={-1}>
        {field !== undefined && said()}
        {u !== undefined && undone !== undefined && <UndoSaid w={u} label={undone.label} read={ready && !reading && (!staleUndo(u.outcome) || now?.revision !== undone.change.revision)} now={now} />}
      </div>
    </div>
  );
}
