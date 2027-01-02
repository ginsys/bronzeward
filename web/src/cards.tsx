// The network cards on the Configuration page of a machine (ginsys/bronzeward#1731, persistence-api.md §3.1.2 and §3.7): what
// each card has, which text says so, and the one form that writes a card whole. The server says what a card has and why one
// cannot be changed. Of a typed value the page checks only that a gateway under IPv6 has a colon and one under IPv4 none,
// as the write takes both in one list; the value goes to the write and nowhere else.

import { type FormEvent, type ReactNode, useEffect, useId, useRef, useState } from "react";
import { parse } from "yaml";
import type { components } from "./api/v1";
import { CARD_LIST, type Editing, here, useChanging, writeSaid } from "./change-form.tsx";
import { type Change, changesPath } from "./changes.ts";
import { Happens, staleUndo, UndoSaid, undoSpec } from "./changes.tsx";
import { type MachineAnswer, type MachineRow, machineRows, type Said, settingName } from "./configuration-rows.ts";
import { roleWords, shown, Source } from "./configuration.tsx";
import { startsNew, useSend, useUnsaved, useWrites, NO_ASSIST } from "./forms.tsx";
import { useItem, usePending, useReads } from "./list.tsx";
import { Who } from "./principals.tsx";
import { CARD_KINDS } from "./setting-list.ts";
import { focusLost, useServerRevision } from "./shell.tsx";
import { Status, when } from "./states.tsx";
import { NOT_SHOWN } from "./words.ts";
import type { Outcome } from "./write.ts";

type Card = components["schemas"]["ConfigurationCard"];

// A read that the server refuses so says that what was read before is not the person's to read, or is not there.
const WITHDRAWN = [401, 403, 404, 410];

// The first server revision whose configuration read gives the cards.
const CARDS_REVISION = 67;
// The first server revision whose write of a card takes `was`, what the form was opened on.
const SEEN_REVISION = 73;

const HIDDEN_WAITS = "A change of this card waits whose values are not shown to you, so it cannot be changed here.";
const UNSHOWN_NAME = "The name of this card cannot be shown here, so it cannot be changed here.";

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
  const n = again + editing.written;
  const page = useReads();
  // Which read was answered last, so that nothing is written from an answer older than the latest write, Undo, reconnect
  // or view change. The list of changes holds a press by itself while it is read.
  const wanted = JSON.stringify([n, page.again, page.view]);
  const [got, setGot] = useState<{ read: string; answered: boolean }>();
  const load = useItem<MachineAnswer>(`/clusters/${encodeURIComponent(editing.cluster)}/configuration?machine=${encodeURIComponent(editing.target.machine)}&cards=true`, undefined, n,
    (answered) => setGot({ read: wanted, answered }));
  const current = got?.read === wanted && got.answered;
  const failed = got?.read === wanted && !got.answered;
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
  // The last answer stays where a later read gives none, so that a form keeps its text, unless the server refuses the read.
  const [had, setHad] = useState<MachineAnswer>();
  const withdrawn = load.kind === "refused" && WITHDRAWN.includes(load.status);
  if (load.kind === "ok" && load.data !== had) setHad(load.data);
  if (withdrawn && had !== undefined) setHad(undefined);
  const answer = load.kind === "ok" ? load.data : withdrawn ? undefined : had;
  // The changes that wait of the last whole list: one that cannot be read says nothing about a card.
  const listed = useRef(new Map<string, Change>());
  if (editing.ready) listed.current = waitingCards(editing);
  const reread = <p><button type="button" className="outline" onClick={() => setAgain((n) => n + 1)}>Read again</button></p>;
  if (answer === undefined) return <>{pending}{load.kind !== "loading" && reread}</>;
  const other = answer.otherCards;
  if (other === undefined) return <Status>The server does not give the network cards of this machine.</Status>;
  const waiting = new Map([...listed.current].filter(([, c]) => !editing.gone.has(c.id)));
  const cards = new Map((answer.cards ?? []).map((c) => [c.name, c]));
  const named = [...new Set([...cards.keys(), ...waiting.keys()])];
  const names = [...new Set([...named, ...kept])];
  const rows = Object.values(machineRows(answer)).flat();
  const role = roleWords([answer.machine.role ?? ""]);
  return (
    <>
      {failed && (
        <>
          <Status role="alert">The network cards could not be read again. What stands here was read before.</Status>
          {reread}
        </>
      )}
      {names.length === 0 && <p>No text names a card.</p>}
      <ul>
        {names.map((name) => (
          <Item key={name} editing={editing} name={name} card={cards.get(name)} others={other} current={current} mine={waiting.get(name)} by={setBy(rows, name)} role={role}
            touched={() => setKept((k) => new Set(k).add(name))} />
        ))}
      </ul>
      {other.unchangeable !== undefined
        ? <p className="note">{other.unchangeable}</p>
        : editing.may && (adding
          ? (
            <Form editing={editing} name={undefined} from={{ addresses: [], gateways: [], dhcp: other.dhcp }} stored={undefined} current={current} mine={undefined} listed={named} waits={waiting}
              note={other.dhcp ? "Talos runs DHCPv4 by itself on a card that no text names." : undefined}
              close={() => {
                setAdding(false);
                back.current = true;
              }} />
          )
          : editing.ready && <p><button type="button" className="outline" ref={adder} onClick={() => setAdding(true)}>Add a card</button></p>)}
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

// A card that cannot be changed can have more than the answer gives, so no part of it is said to be absent.
function has(v: { addresses: readonly string[]; gateways?: readonly string[] | undefined; dhcp?: boolean | undefined }, whole: boolean): string {
  const gateway = (six: boolean) => {
    const of = (v.gateways ?? []).filter((x) => x.includes(":") === six);
    const family = six ? "IPv6" : "IPv4";
    return of.length > 0 ? `${family} gateway ${of.map(shown).join(", ")}` : whole && `no ${family} gateway`;
  };
  return [v.addresses.map(shown).join(", ") || (whole && "no fixed address"), gateway(false), gateway(true), `DHCPv4 ${v.dhcp ? "on" : "off"}`].filter(Boolean).join(" · ");
}

interface Values {
  readonly addresses: readonly string[];
  readonly gateways: readonly string[];
  readonly dhcp: boolean;
}

// `others` is what holds for a card that no stored text names, and `current` whether the cards are read since the latest write.
function Item({ editing, name, card, others, current, mine, by, role, touched }: {
  editing: OnMachine; name: string; card: Card | undefined; others: { dhcp: boolean; unchangeable?: string | undefined }; current: boolean;
  mine: Change | undefined; by: readonly Said[]; role: string; touched: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [u, undo, undoButton, undone] = useUndo(editing, touched);
  // What the form starts with: the change that waits, else what the texts give, else what Talos does for a card that no
  // text names. A waiting change whose values are not shown gives nothing, never what the texts give.
  const source = mine ?? card;
  const from: Values | undefined = source === undefined ? { addresses: [], gateways: [], dhcp: others.dhcp } : source.addresses !== undefined && source.dhcp !== undefined
    ? { addresses: source.addresses, gateways: source.gateways ?? [], dhcp: source.dhcp }
    : undefined;
  const why = (card === undefined ? others.unchangeable : card.unchangeable)
    ?? (mine !== undefined && from === undefined ? HIDDEN_WAITS : shown(name) === NOT_SHOWN ? UNSHOWN_NAME : undefined);
  const changeable = editing.may && why === undefined && from !== undefined;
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
  const led = useRef<number>(undefined);
  useEffect(() => {
    if (asked === undefined || led.current === asked) return;
    // Until the changes that wait are read, what the form would start with is not known.
    if (!editing.ready) return void li.current!.focus();
    led.current = asked;
    if (changeable) openForm();
    else li.current!.focus();
  }, [asked, editing.ready]);

  const texts = by.map((s, i) => <span key={i}>{i > 0 && "; "}<Source said={s} role={role} /></span>);
  return (
    <li className="card" ref={li} tabIndex={-1}>
      <div className="row">
        <b>{shown(name)}</b>
        {card?.addresses !== undefined && <span className="has">{has({ ...card, addresses: card.addresses }, card.unchangeable === undefined)}</span>}
        {changeable && editing.ready && !open && (
          <button type="button" className="outline" ref={opener} aria-label={`Change ${shown(name)}`} onClick={openForm}>Change</button>
        )}
      </div>
      {by.length > 0 && <p className="by">Set by: {texts}</p>}
      {why !== undefined && <p className="note">{why}</p>}
      {card?.addressNote !== undefined && <p className="note">{card.addressNote}</p>}
      {mine !== undefined && (
        <p className="waiting"><b>Waits:</b> <Happens change={mine} />, by <Who id={mine.author} />, {when(mine.at)}. {undoButton(mine)}</p>
      )}
      {open && from !== undefined && (
        <Form editing={editing} name={name} from={from} stored={card} current={current} mine={mine} listed={[]} note={card?.addressNote} undoButton={undoButton} close={() => {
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

// What the form opened on: what it starts with, the change that it takes the place of, and the whole of the answer,
// so that a later one that differs is seen.
function opening(from: Values, mine: Change | undefined, stored: Card | undefined) {
  return {
    start: {
      name: "", addresses: from.addresses.join("\n"), v4: from.gateways.find((g) => !g.includes(":")) ?? "",
      v6: from.gateways.find((g) => g.includes(":")) ?? "", dhcp: from.dhcp,
    },
    base: mine && { id: mine.id, revision: mine.revision },
    // The card whose values `was` are, once a refusal gave them: a card that is added here can be renamed since.
    wasOf: undefined as string | undefined,
    was: { addresses: from.addresses, gateways: from.gateways, dhcp: from.dhcp },
    stamp: JSON.stringify([from.addresses, from.gateways, from.dhcp, mine?.id, mine?.revision, stored?.addresses, stored?.gateways, stored?.dhcp]),
  };
}

// A write refused because the stored texts give the card something else than the write said it saw (persistence-api.md
// §3.7): the card and, where its values are shown, what it has now. Its members tell it from the refusal for a change
// that waits.
function cardRefused(o: Outcome | undefined): { readonly card: string; readonly now: Values | undefined } | undefined {
  if (!staleUndo(o) || o?.kind !== "refused") return undefined;
  const p = o.problem as { card?: unknown; now?: Partial<Values> } | null;
  if (typeof p?.card !== "string") return undefined;
  const now = p.now;
  return {
    card: p.card,
    now: now?.addresses === undefined || now.dhcp === undefined ? undefined : { addresses: now.addresses, gateways: now.gateways ?? [], dhcp: now.dhcp },
  };
}

const OTHER_FAMILY = {
  v4: "Type an IPv4 gateway here. An IPv6 gateway goes under Gateway IPv6.",
  v6: "Type an IPv6 gateway here. An IPv4 gateway goes under Gateway IPv4.",
};

// `name` is undefined for a card that no text names, whose name is typed here; `listed` are the names that the page shows,
// `waits` are the changes of cards that wait, for a card that is added here, and `stored` is what the texts give the card.
function Form({ editing, name, from, stored, current, mine, listed, waits, note, undoButton, close }: {
  editing: OnMachine; name: string | undefined; from: Values; stored: Card | undefined; current: boolean; mine: Change | undefined;
  listed: readonly string[]; waits?: ReadonlyMap<string, Change>; note: string | undefined;
  undoButton?: ((c: Change) => ReactNode) | undefined; close: () => void;
}) {
  const { cluster, target, changes, off, ready, reading, hold } = editing;
  const writes = useWrites()!;
  const [opened, setOpened] = useState(() => opening(from, mine, stored));
  const { start } = opened;
  const [typed, setTyped] = useState(start);
  const [w, send] = useSend();
  // The write whose answer was about the values before the person started again.
  const [dropped, setDropped] = useState<typeof w>();
  const answered = w === dropped ? undefined : w;
  const [refused, setRefused] = useState<{ field?: "v4" | "v6"; words: string }>();
  const area = useRef<HTMLTextAreaElement>(null);
  // Where each address and gateway of the last write stood, so that a refusal is said beside it.
  const [sent, setSent] = useState<{ lines: readonly number[]; gateways: readonly ("v4" | "v6")[] }>();
  const sending = w !== undefined && !startsNew(writes, w);
  const card = name ?? typed.name.trim();
  const revision = useServerRevision();
  // The server refused this card for what it has by now, and the form says that. It keeps what is typed, and the next
  // write says that it saw those values.
  const about = cardRefused(answered?.outcome);
  const seen = about?.card === card ? about.now : undefined;
  const [adopted, setAdopted] = useState<typeof w>();
  const fresh = opening(from, mine, stored);
  // The read that follows such a refusal is what the form is opened on from then. For a card that is added here the read
  // changes nothing of the form. A change of the card that waits by now is not taken over: the form says that one waits.
  if (seen !== undefined && adopted !== w && mine === undefined && current && (name === undefined || fresh.stamp !== opened.stamp)) {
    setAdopted(w);
    setOpened({ ...fresh, was: seen, wasOf: card });
  }
  // A newer answer differs: the form says so and writes nothing until the person starts again from it.
  const moved = !sending && (seen === undefined || adopted === w || mine !== undefined) && fresh.stamp !== opened.stamp;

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
    if (name === undefined && card === "") return setRefused({ words: "Type the card's name." });
    // A listed card is added only once a refusal gave its values, and never over a change of it that waits.
    if (name === undefined && listed.includes(card) && ((seen === undefined && opened.wasOf !== card) || waits?.has(card))) return setRefused({ words: "This card is listed above. Change it there." });
    const other = (["v4", "v6"] as const).find((f) => typed[f].trim() !== "" && typed[f].includes(":") !== (f === "v6"));
    if (other !== undefined) return setRefused({ field: other, words: OTHER_FAMILY[other] });
    setRefused(undefined);
    const lines: number[] = [];
    const addresses = typed.addresses.split("\n").flatMap((line, i) => (line.trim() === "" ? [] : (lines.push(i + 1), [line.trim()])));
    const gateways = (["v4", "v6"] as const).filter((f) => typed[f].trim() !== "");
    setSent({ lines, gateways });
    send({
      method: "POST", path: changesPath(cluster), resource: changesPath(cluster),
      body: {
        machine: target.machine, act: "set", card, addresses, gateways: gateways.map((f) => typed[f].trim()), dhcp: typed.dhcp,
        ...(opened.base !== undefined ? { baseRevision: opened.base.revision }
          // What the sentence of a refusal named is what the next press says it saw, whatever the read shows.
          : revision !== undefined && revision >= SEEN_REVISION && { was: seen ?? (name === undefined && opened.wasOf !== card ? from : opened.was) }),
      },
      settled: (o) => {
        if (o.kind === "done" && drawn.current) close();
        editing.reload();
      },
    });
  };

  const restart = () => {
    const next = opening(from, mine, stored);
    setOpened(next);
    setTyped({ ...next.start, name: typed.name });
    setRefused(undefined);
    setDropped(w);
    area.current?.focus();
  };

  // The field that a refusal names by its place in what was sent.
  const at = (): { field: "addresses" | "v4" | "v6"; words: string } | undefined => {
    const o = answered?.outcome;
    if (o?.kind !== "refused" || sent === undefined) return undefined;
    const found = /^\/(addresses|gateways)\/(\d+)$/.exec(String(o.problem?.["path"] ?? ""));
    const detail = o.problem?.["detail"];
    if (found === null || typeof detail !== "string") return undefined;
    const i = Number(found[2]);
    if (found[1] === "addresses") return sent.lines[i] === undefined ? undefined : { field: "addresses", words: `Line ${sent.lines[i]}: ${detail}` };
    return sent.gateways[i] === undefined ? undefined : { field: sent.gateways[i], words: detail };
  };
  const beside = refused === undefined ? at() : undefined;
  const alert = (field: "addresses" | "v4" | "v6") => {
    const words = refused !== undefined ? (refused.field === field ? refused.words : undefined) : beside?.field === field ? beside.words : undefined;
    return words !== undefined && <Status role="alert">{words}</Status>;
  };
  // A write refused for what waits: the notice of the newer answer says it, once it is read.
  const stale = staleUndo(answered?.outcome);

  const held = !current || !ready || reading || sending || moved || off !== undefined;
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
              <textarea {...NO_ASSIST} ref={area} autoFocus={name !== undefined} rows={4} value={typed.addresses} onChange={(e) => set({ addresses: e.target.value })} />
            </label>
            {alert("addresses")}
          </div>
          {gateway("v4", "Gateway IPv4")}
          {gateway("v6", "Gateway IPv6")}
          <fieldset className="choice">
            <legend>DHCPv4</legend>
            {([["Off", false], ["On", true]] as const).map(([word, on]) => (
              <label key={word}><input type="radio" name={radios} checked={typed.dhcp === on} onChange={() => set({ dhcp: on })} />{word}</label>
            ))}
          </fieldset>
          <p>
            Sets {card === "" ? "the card" : shown(card)} of {target.name} to what stands here. An address or gateway that you leave out is taken away.
            {mine !== undefined && " It takes the place of the change that waits."} It waits; no machine gets it.
          </p>
          {moved && (
            <>
              <Status role="alert">{stale && "Not changed. "}This card has changed since you opened the form. It now has: {mine !== undefined ? <Happens change={mine} /> : has(from, true)}.
                {mine !== undefined && stored?.addresses !== undefined && ` Without the change that waits it has: ${has({ ...stored, addresses: stored.addresses }, stored.unchangeable === undefined)}.`}</Status>
              <p><button type="button" className="outline" onClick={restart}>Start again from the new values</button></p>
            </>
          )}
          {!moved && seen !== undefined && (
            <Status role="alert">
              Not changed. {shown(card)} has changed since you opened the form. It now has: {has(seen, true)}. Press {name === undefined ? "Add" : "Change"} again to write what stands here.
            </Status>
          )}
          {refused !== undefined && refused.field === undefined && <Status role="alert">{refused.words}</Status>}
          <p className="acts">
            <button type="submit" disabled={held}>{name === undefined ? "Add" : "Change"}</button>
            <button type="button" className="outline" onClick={close}>Cancel</button>
          </p>
        </fieldset>
      </form>
      <div data-testid="change-answer">
        {/* A refusal about a card says nothing once another name is typed. */}
        {answered !== undefined && beside === undefined && seen === undefined && !(moved && stale) && (about === undefined
          ? writeSaid(answered, { changes, ready, reading }, mine, writes, undoButton)
          : about.card === card && <Status role="alert">Not changed. This card has changed since you opened the form. Read the page again.</Status>)}
      </div>
    </div>
  );
}

// The changes of cards that wait at this machine, for Waits here. A row that was acted on stays, with what became of
// the Undo; what waits there is what the latest list says.
export function useCardWaits(): ReactNode {
  const editing = useChanging();
  const [kept, setKept] = useState<ReadonlySet<string>>(new Set());
  if (!onMachine(editing)) return null;
  const waiting = waitingCards(editing);
  const names = [...new Set([...kept, ...waiting.keys()])];
  if (names.length === 0) return null;
  return (
    <ul className="item-waits">
      {names.map((name) => <Waits key={name} editing={editing} change={waiting.get(name)} touched={() => setKept((k) => new Set(k).add(name))} />)}
    </ul>
  );
}

function Waits({ editing, change: c, touched }: { editing: OnMachine; change: Change | undefined; touched: () => void }) {
  const [u, said, button, undone] = useUndo(editing, touched);
  return (
    <li className="waiting">
      {c !== undefined && <>Network card {shown(c.card)}: <Happens change={c} />, by <Who id={c.author} />, {when(c.at)}. {button(c)}</>}
      {u !== undefined && undone !== undefined && said(u)}
    </li>
  );
}
