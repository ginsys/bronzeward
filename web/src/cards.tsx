// The network cards on the Configuration page of a machine (ginsys/bronzeward#1731, persistence-api.md §3.1.2 and §3.7): what
// each card has, which text says so, and the one form that writes a card whole. The server says what a card has and why one
// cannot be changed; the page keeps no rule of its own about addresses. A typed value goes to the write and nowhere else.

import { type FormEvent, type ReactNode, useEffect, useId, useRef, useState } from "react";
import { parse } from "yaml";
import type { components } from "./api/v1";
import { CARD_LIST, type Editing, here, useChanging, writeSaid } from "./change-form.tsx";
import { type Change, changesPath } from "./changes.ts";
import { Happens, staleUndo, UndoSaid, undoSpec } from "./changes.tsx";
import { type MachineAnswer, type MachineRow, machineRows, type Said, settingName } from "./configuration-rows.ts";
import { roleWords, shown, Source } from "./configuration.tsx";
import { startsNew, useSend, useUnsaved, useWrites, NO_ASSIST } from "./forms.tsx";
import { useItem, usePending } from "./list.tsx";
import { Who } from "./principals.tsx";
import { CARD_KINDS } from "./setting-list.ts";
import { focusLost, useServerRevision } from "./shell.tsx";
import { Status, when } from "./states.tsx";

type Card = components["schemas"]["ConfigurationCard"];

// The first server revision whose configuration read gives the cards.
const CARDS_REVISION = 67;

type OnMachine = Editing & { readonly target: { readonly machine: string; readonly name: string } };
const onMachine = (e: Editing | undefined): e is OnMachine => e !== undefined && "machine" in e.target;

// The change that waits for each card of this machine, the latest of each.
function waitingCards(editing: Editing): Map<string, Change> {
  const out = new Map<string, Change>();
  for (const c of editing.changes) {
    if (c.card === undefined || c.act !== "set" || !here(c, editing.target)) continue;
    if (c.revision > (out.get(c.card)?.revision ?? -1)) out.set(c.card, c);
  }
  return out;
}

export function Cards() {
  const editing = useChanging();
  const revision = useServerRevision();
  // Where the machine's own settings are not read, the server gives no cards.
  if (!onMachine(editing) || editing.shut) return null;
  return (
    <section className="cards" aria-label="Network cards">
      <h3>Network cards</h3>
      {revision !== undefined && revision < CARDS_REVISION
        ? <p className="note">This server serves API revision {revision}; reading the network cards needs revision {CARDS_REVISION} or later.</p>
        : editing.cards === undefined
          ? <p><button type="button" className="outline" onClick={() => editing.openCards()}>Show network cards</button></p>
          : <Read editing={editing} />}
    </section>
  );
}

// The read costs the server more, so it is asked only once a person opens the cards.
function Read({ editing }: { editing: OnMachine }) {
  const [again, setAgain] = useState(0);
  const load = useItem<MachineAnswer>(`/clusters/${encodeURIComponent(editing.cluster)}/configuration?machine=${encodeURIComponent(editing.target.machine)}&cards=true`, undefined, again);
  const pending = usePending(load, "the network cards");
  // A card that was acted on stays, with what it says, after its change is gone.
  const [kept, setKept] = useState<ReadonlySet<string>>(new Set());
  const [adding, setAdding] = useState(false);
  const adder = useRef<HTMLButtonElement>(null);
  const back = useRef(false);
  useEffect(() => {
    if (!back.current || adder.current === null || !focusLost(document.activeElement, document.body)) return;
    back.current = false;
    adder.current.focus();
  });
  if (load.kind !== "ok") {
    return <>{pending}{load.kind !== "loading" && <p><button type="button" className="outline" onClick={() => setAgain((n) => n + 1)}>Read again</button></p>}</>;
  }
  const answer = load.data;
  const other = answer.otherCards;
  if (other === undefined) return <Status>The server does not give the network cards of this machine.</Status>;
  const waiting = waitingCards(editing);
  const cards = new Map((answer.cards ?? []).map((c) => [c.name, c]));
  const names = [...new Set([...cards.keys(), ...waiting.keys(), ...kept])];
  const rows = Object.values(machineRows(answer)).flat();
  const role = roleWords([answer.machine.role ?? ""]);
  return (
    <>
      {names.length === 0 && <p>No text names a card.</p>}
      <ul>
        {names.map((name) => (
          <Item key={name} editing={editing} name={name} card={cards.get(name)} mine={waiting.get(name)} by={setBy(rows, name)} role={role}
            touched={() => setKept((k) => new Set(k).add(name))} />
        ))}
      </ul>
      {other.unchangeable !== undefined
        ? <p className="note">{other.unchangeable}</p>
        : editing.may && editing.ready && (adding
          ? (
            <Form editing={editing} name={undefined} from={{ addresses: [], gateways: [], dhcp: other.dhcp }} mine={undefined} listed={names}
              note={other.dhcp ? "Talos runs DHCP by itself on a card that no text names." : undefined}
              close={() => {
                setAdding(false);
                back.current = true;
              }} />
          )
          : <p><button type="button" className="outline" ref={adder} onClick={() => setAdding(true)}>Add a card</button></p>)}
    </>
  );
}

// The texts that say what the card has, none where the answer cannot name every one of them.
function setBy(rows: readonly MachineRow[], name: string): readonly Said[] {
  const parts: MachineRow[] = [];
  for (const r of rows) {
    if (r.document === "") {
      if (r.pointer !== CARD_LIST) continue;
      const listed = names(r, name);
      if (listed === undefined) return [];
      if (listed) parts.push(r);
      continue;
    }
    const { kind } = settingName(r.document, r.pointer);
    if (r.document !== `${kind}/${name}` || !CARD_KINDS.includes(kind) || kind === "DHCPv6Config") continue;
    if (kind === "DHCPv4Config" || ["", "/addresses", "/routes"].includes(r.pointer)) parts.push(r);
  }
  if (parts.some((p) => p.from === undefined)) return [];
  const texts = new Map(parts.map((p) => [JSON.stringify([p.from!.place, p.from!.own, p.from!.fragment, p.from!.revision]), p.from!]));
  // The wider place first, as the texts are laid over each other.
  const depth = (s: Said) => (s.place === "all" ? 0 : s.place === "machine" ? 2 : 1);
  return [...texts.values()].sort((a, b) => depth(a) - depth(b));
}

// Whether the old list names the card, undefined where its value does not say.
function names(row: MachineRow, name: string): boolean | undefined {
  if (row.outcome.kind !== "value") return undefined;
  try {
    const list: unknown = parse(row.outcome.text);
    return Array.isArray(list) ? list.some((e) => (e as { interface?: unknown } | null)?.interface === name) : undefined;
  } catch {
    return undefined;
  }
}

function has(card: Card & { addresses: string[] }): string {
  const gateway = (six: boolean) => {
    const g = card.gateways?.find((x) => x.includes(":") === six);
    const family = six ? "IPv6" : "IPv4";
    return g === undefined ? `no ${family} gateway` : `${family} gateway ${shown(g)}`;
  };
  return [card.addresses.map(shown).join(", ") || "no fixed address", gateway(false), gateway(true), `DHCP ${card.dhcp ? "on" : "off"}`].join(" · ");
}

interface Values {
  readonly addresses: readonly string[];
  readonly gateways: readonly string[];
  readonly dhcp: boolean;
}

function Item({ editing, name, card, mine, by, role, touched }: {
  editing: OnMachine; name: string; card: Card | undefined; mine: Change | undefined; by: readonly Said[]; role: string; touched: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [u, undo, undoButton, undone] = useUndo(editing, touched);
  // What the form starts with: the change that waits, else what the texts give.
  const from: Values | undefined = mine?.addresses !== undefined && mine.dhcp !== undefined
    ? { addresses: mine.addresses, gateways: mine.gateways ?? [], dhcp: mine.dhcp }
    : card?.addresses !== undefined && card.dhcp !== undefined ? { addresses: card.addresses, gateways: card.gateways ?? [], dhcp: card.dhcp } : undefined;
  const changeable = editing.may && card?.unchangeable === undefined && from !== undefined;
  // A form goes, with its text, once the values that it opened on are no longer the person's to type.
  if (open && !changeable) setOpen(false);

  const li = useRef<HTMLLIElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const back = useRef(false);
  useEffect(() => {
    if (!back.current || opener.current === null || !focusLost(document.activeElement, document.body)) return;
    back.current = false;
    opener.current.focus();
  });
  const openForm = () => {
    setOpen(true);
    touched();
  };
  // A Change at a setting of this card leads here.
  const asked = editing.cards?.card === name ? editing.cards.times : undefined;
  useEffect(() => {
    if (asked === undefined) return;
    if (changeable && editing.ready) openForm();
    else li.current!.focus();
  }, [asked]);

  const texts = by.map((s, i) => <span key={i}>{i > 0 && "; "}<Source said={s} role={role} /></span>);
  return (
    <li className="card" ref={li} tabIndex={-1}>
      <div className="row">
        <b>{shown(name)}</b>
        {card?.addresses !== undefined && <span className="has">{has(card as Card & { addresses: string[] })}</span>}
        {changeable && editing.ready && !open && (
          <button type="button" className="outline" ref={opener} aria-label={`Change ${shown(name)}`} onClick={openForm}>Change</button>
        )}
      </div>
      {by.length > 0 && <p className="by">Set by: {texts}</p>}
      {card?.unchangeable !== undefined && (
        <p className="note">
          {card.unchangeable}
          {/* Some of the server's reasons end with where to change it. */}
          {!card.unchangeable.includes("Change it in that item.") && <> To change it, edit {by.length > 0 ? texts : "the configuration text"}.</>}
        </p>
      )}
      {mine !== undefined && (
        <p className="waiting"><b>Waits:</b> <Happens change={mine} />, by <Who id={mine.author} />, {when(mine.at)}. {undoButton(mine)}</p>
      )}
      {open && from !== undefined && (
        <Form editing={editing} name={name} from={from} mine={mine} listed={[]} note={undefined} undoButton={undoButton} close={() => {
          setOpen(false);
          back.current = true;
        }} />
      )}
      {u !== undefined && undone !== undefined && undo(u)}
    </li>
  );
}

// The Undo of a card's change, and what became of it.
function useUndo(editing: OnMachine, touched: () => void) {
  const writes = useWrites()!;
  const [u, send] = useSend();
  const [undone, setUndone] = useState<{ change: Change; label: string }>();
  const undoing = u !== undefined && !startsNew(writes, u);
  const label = (c: Change) => `Network card ${shown(c.card)}, ${editing.target.name}`;
  const button = (change: Change) => editing.author && (
    <button type="button" className="outline" aria-label={`Undo ${label(change)}`} disabled={editing.off !== undefined || undoing} onClick={() => {
      setUndone({ change, label: label(change) });
      touched();
      send(undoSpec(editing.cluster, change, () => editing.removed(change.id), () => editing.reload()));
    }}>Undo</button>
  );
  const now = editing.changes.find((c) => c.id === undone?.change.id);
  const said = (w: NonNullable<typeof u>) => (
    <UndoSaid w={w} label={undone!.label} read={editing.ready && !editing.reading && (!staleUndo(w.outcome) || now?.revision !== undone!.change.revision)} now={now} />
  );
  return [u, said, button, undone] as const;
}

const ADDRESS_HINT = "One address on each line, with its prefix length, as 192.0.2.10/24. Spaces around a value and empty lines are left out.";

// `name` is undefined for a card that no text names, whose name is typed here; `listed` are the names that the page shows.
function Form({ editing, name, from, mine, listed, note, undoButton, close }: {
  editing: OnMachine; name: string | undefined; from: Values; mine: Change | undefined; listed: readonly string[]; note: string | undefined;
  undoButton?: ((c: Change) => ReactNode) | undefined; close: () => void;
}) {
  const { cluster, target, changes, off, ready, reading, gone, hold } = editing;
  const writes = useWrites()!;
  const [start] = useState(() => ({
    name: "", addresses: from.addresses.join("\n"), v4: from.gateways.find((g) => !g.includes(":")) ?? "",
    v6: from.gateways.find((g) => g.includes(":")) ?? "", dhcp: from.dhcp,
  }));
  const [typed, setTyped] = useState(start);
  const [w, send] = useSend();
  const [seen, setSeen] = useState(() => mine && { id: mine.id, revision: mine.revision });
  const [refused, setRefused] = useState<string>();
  // Where each address and gateway of the last write stood, so that a refusal is said beside it.
  const [sent, setSent] = useState<{ lines: readonly number[]; gateways: readonly ("v4" | "v6")[] }>();
  const sending = w !== undefined && !startsNew(writes, w);
  const card = name ?? typed.name.trim();

  const panel = useId();
  const radios = useId();
  const dirty = JSON.stringify(typed) !== JSON.stringify(start);
  useUnsaved(name === undefined ? "the network card that you add" : `the network card ${shown(name)}`, dirty);
  const { typing } = hold;
  useEffect(() => (dirty ? () => typing(panel, false) : undefined), [dirty, panel, typing]);

  // A form that was drawn is the one that a write's late answer closes.
  const drawn = useRef(false);
  useEffect(() => {
    drawn.current = true;
    return () => void (drawn.current = false);
  }, []);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (held) return;
    if (name === undefined && card === "") return setRefused("Type the card's name.");
    if (name === undefined && listed.includes(card)) return setRefused("This card is listed above. Change it there.");
    setRefused(undefined);
    const lines: number[] = [];
    const addresses = typed.addresses.split("\n").flatMap((line, i) => (line.trim() === "" ? [] : (lines.push(i + 1), [line.trim()])));
    const gateways = (["v4", "v6"] as const).filter((f) => typed[f].trim() !== "");
    setSent({ lines, gateways });
    // A change that was undone here is no base any more.
    const base = seen !== undefined && !gone.has(seen.id) ? seen : undefined;
    send({
      method: "POST", path: changesPath(cluster), resource: changesPath(cluster),
      body: {
        machine: target.machine, act: "set", card, addresses, gateways: gateways.map((f) => typed[f].trim()), dhcp: typed.dhcp,
        ...(base !== undefined && { baseRevision: base.revision }),
      },
      settled: (o) => {
        if (o.kind === "refused" && o.problem?.["rule"] === "stale-base") {
          setSeen(typeof o.problem["change"] === "string" ? { id: o.problem["change"], revision: o.problem["revision"] as number } : undefined);
        }
        if (o.kind === "done" && drawn.current) close();
        editing.reload();
      },
    });
  };

  // The field that a refusal names by its place in what was sent.
  const at = (): { field: "addresses" | "v4" | "v6"; words: string } | undefined => {
    const o = w?.outcome;
    if (o?.kind !== "refused" || sent === undefined) return undefined;
    const found = /^\/(addresses|gateways)\/(\d+)$/.exec(String(o.problem?.["path"] ?? ""));
    const detail = o.problem?.["detail"];
    if (found === null || typeof detail !== "string") return undefined;
    const i = Number(found[2]);
    if (found[1] === "addresses") return sent.lines[i] === undefined ? undefined : { field: "addresses", words: `Line ${sent.lines[i]}: ${detail}` };
    return sent.gateways[i] === undefined ? undefined : { field: sent.gateways[i], words: detail };
  };
  const beside = refused === undefined ? at() : undefined;
  const alert = (field: "addresses" | "v4" | "v6") => beside?.field === field && <Status role="alert">{beside.words}</Status>;

  const held = !ready || reading || sending || off !== undefined;
  const set = (over: Partial<typeof typed>) => {
    const next = { ...typed, ...over };
    typing(panel, JSON.stringify(next) !== JSON.stringify(start));
    setTyped(next);
    setRefused(undefined);
  };
  const gateway = (field: "v4" | "v6", label: string) => (
    <div className="field">
      <label>{label}<input type="text" {...NO_ASSIST} value={typed[field]} onChange={(e) => set({ [field]: e.target.value })} /></label>
      {alert(field)}
    </div>
  );
  const title = name === undefined ? "The card that you add" : `Change ${shown(name)}`;
  return (
    <div className="changing">
      <form className="change" onSubmit={submit} noValidate>
        <fieldset disabled={sending}>
          <legend className="sr-only">{title}</legend>
          {name === undefined && (
            <label>Name<input type="text" {...NO_ASSIST} autoFocus value={typed.name} onChange={(e) => set({ name: e.target.value })} /></label>
          )}
          {note !== undefined && <p className="note">{note}</p>}
          <div className="field">
            <label>Addresses <small>{ADDRESS_HINT}</small>
              {/* A fixed height: the buttons stay where they are while a person types. */}
              <textarea {...NO_ASSIST} autoFocus={name !== undefined} rows={4} value={typed.addresses} onChange={(e) => set({ addresses: e.target.value })} />
            </label>
            {alert("addresses")}
          </div>
          {gateway("v4", "Gateway IPv4")}
          {gateway("v6", "Gateway IPv6")}
          <fieldset className="choice">
            <legend>DHCP</legend>
            {([["Off", false], ["On", true]] as const).map(([word, on]) => (
              <label key={word}>{word}<input type="radio" name={radios} checked={typed.dhcp === on} onChange={() => set({ dhcp: on })} /></label>
            ))}
          </fieldset>
          <p>
            Sets {card === "" ? "the card" : shown(card)} of {target.name} to what stands here; what you leave out goes.
            {mine !== undefined && " It takes the place of the change that waits."} It waits; no machine gets it.
          </p>
          {refused !== undefined && <Status role="alert">{refused}</Status>}
          <p className="acts">
            <button type="submit" disabled={held}>{name === undefined ? "Add" : "Change"}</button>
            <button type="button" className="outline" onClick={close}>Cancel</button>
          </p>
        </fieldset>
      </form>
      <div data-testid="change-answer">
        {w !== undefined && beside === undefined && writeSaid(w, { changes, ready, reading }, mine, writes, undoButton)}
      </div>
    </div>
  );
}

// The changes of cards that wait at this machine, for Waits here.
export function useCardWaits(): ReactNode {
  const editing = useChanging();
  const [kept, setKept] = useState<ReadonlyMap<string, Change>>(new Map());
  if (!onMachine(editing)) return null;
  const rows = new Map([...kept, ...waitingCards(editing)]);
  if (rows.size === 0) return null;
  return (
    <ul className="item-waits">
      {[...rows].map(([name, c]) => <Waits key={name} editing={editing} change={c} waits={!editing.gone.has(c.id)} touched={() => setKept((k) => new Map(k).set(name, c))} />)}
    </ul>
  );
}

function Waits({ editing, change: c, waits, touched }: { editing: OnMachine; change: Change; waits: boolean; touched: () => void }) {
  const [u, said, button, undone] = useUndo(editing, touched);
  return (
    <li className="waiting">
      {waits && <>Network card {shown(c.card)}: <Happens change={c} />, by <Who id={c.author} />, {when(c.at)}. {button(c)}</>}
      {u !== undefined && undone !== undefined && said(u)}
    </li>
  );
}
