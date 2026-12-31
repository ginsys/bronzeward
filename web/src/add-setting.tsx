// Adding a setting on the page Configuration (ginsys/bronzeward#1731): find one that the schema of the cluster's Talos
// version knows, name it where it takes a name, type its value and press once. What waits for a setting that no line of the
// page names stands above the settings. A typed value or name goes to the write and nowhere else.

import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useItemWaits } from "./attach.tsx";
import { useCardWaits } from "./cards.tsx";
import { Changeable, type Editing, here, type Target, useChanging } from "./change-form.tsx";
import { type Named, type Row, settingWords, sheets } from "./configuration-rows.ts";
import { firstLine } from "./config-tree.ts";
import { SettingName, shown, TITLES } from "./configuration.tsx";
import { addable, type Findable, findable, has, search, targetOf, type Why } from "./setting-list.ts";
import { focusLost } from "./shell.tsx";
import { secretFieldsFor } from "./talos-secret-fields.ts";

const STANDS = "It stands on this page.";
const NOT_OFFERED: Record<Why, string> = {
  secret: "A password or key cannot be typed here yet.",
  "secret-list": "This list holds a password or key, so it cannot be typed here yet.",
  card: "A network card is changed on a machine's page, under Network cards.",
  role: "A machine's role is not changed here.",
  naming: "This names a document. It is not a setting to add.",
  block: "A block of settings cannot be typed here.",
  unlisted: "A setting of this kind of document cannot be added here.",
};
const HITS = 20;
const ACTS = ["set", "unset", "leave-out"];

const emptyRow = (document: string, pointer: string): Row => ({
  document, pointer, outcome: { kind: "undecided" }, from: undefined, beats: [], sides: [], otherwise: [], machines: [], some: false,
});

const idOf = (s: Findable) => `${s.def} ${s.path.join("/")}`;
const nameOf = (s: Findable) => `${s.kind || "v1alpha1"} · ${s.path.filter((p) => p !== "*").join(".")}`;

// The lines of the page that carry a setting: the one that names `setting` is opened and takes the cursor. Whether there is one.
function goTo(from: Element, setting: string): boolean {
  const li = [...from.closest(".configuration")!.querySelectorAll<HTMLElement>("[data-setting]")].find((e) => e.dataset["setting"] === setting);
  if (li === undefined) return false;
  for (let d = li.closest("details"); d !== null; d = d.parentElement!.closest("details")) d.open = true;
  const change = li.querySelector<HTMLButtonElement>("button[aria-expanded]");
  if (change === null) li.focus();
  else {
    change.focus();
    change.click();
  }
  return true;
}

// The settings of a Talos version: nothing while the list of secret fields loads, and no `all` where there is no list.
function useSettings(contract: string, schema: Editing["schema"]): { all: readonly Findable[] | undefined } | undefined {
  const [list, setList] = useState<{ contract: string; all: readonly Findable[] | undefined }>();
  useEffect(() => {
    let live = true;
    void secretFieldsFor(contract).then((s) => live && setList({ contract, all: s.list && schema !== undefined ? findable(schema, s) : undefined }));
    return () => void (live = false);
  }, [contract, schema]);
  return list?.contract === contract ? list : undefined;
}

export function AddSetting({ onPage, contract }: { onPage: ReadonlySet<string>; contract: string }) {
  const editing = useChanging();
  const list = useSettings(contract, editing?.schema);
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [picked, setPicked] = useState<{ setting: Findable; there: boolean }>();
  const opener = useRef<HTMLButtonElement>(null);
  const finder = useRef<HTMLInputElement>(null);
  // Where the cursor goes at the next drawing.
  const go = useRef<"opener" | "finder">(undefined);
  useEffect(() => {
    const to = go.current === "opener" ? opener.current : go.current === "finder" ? finder.current : null;
    if (to === null) return;
    go.current = undefined;
    // Not where the person moved on to another control meanwhile.
    if (focusLost(document.activeElement, document.body)) to.focus();
  });
  if (editing === undefined || !editing.may) return null;
  if (list === undefined) return null;
  const all = list.all;
  if (all === undefined) return <p className="note">This page has no list of settings for Talos {shown(contract)}, so none can be added here.</p>;

  if (!open) {
    return editing.ready ? (
      <p className="add">
        <button type="button" className="outline" ref={opener} aria-expanded={false} onClick={() => {
          setOpen(true);
          go.current = "finder";
        }}>Add a setting</button>
      </p>
    ) : null;
  }
  const waiting = (setting: string) => editing.changes.some((c) => ACTS.includes(c.act) && here(c, editing.target) && settingWords(c.document ?? "", c.pointer ?? "") === setting);
  const stands = (setting: string) => onPage.has(setting) || waiting(setting);
  const pick = (setting: Findable) => {
    const at = targetOf(setting, "", "");
    setPicked({ setting, there: !setting.named && !setting.path.includes("*") && stands(settingWords(at.document, at.pointer)) });
  };
  const back = () => {
    setPicked(undefined);
    go.current = "finder";
  };
  // Closes the whole of it, with the words that were typed to find.
  const close = () => {
    setPicked(undefined);
    setOpen(false);
    setTyped("");
  };
  const done = (setting: string) => {
    close();
    editing.land(setting);
    go.current = "opener";
  };
  return (
    <section className="adding" aria-label="Add a setting">
      <h4>Add a setting</h4>
      {picked !== undefined ? (
        // Words that the setting does not itself carry are taken for the name that the person wants under it.
        <Picked key={idOf(picked.setting)} editing={editing} {...picked} given={picked.setting.path.includes("*") && !has(picked.setting, typed) ? typed.trim() : ""} stands={stands} done={done} back={back} leave={close} />
      ) : (
        <>
          <label>Find a setting <small>Part of its name, for example certSAN or sysctl.</small>
            <input type="search" ref={finder} value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" spellCheck={false} />
          </label>
          <Found all={all} typed={typed} pick={pick} />
          <p><button type="button" className="outline" onClick={() => {
            close();
            go.current = "opener";
          }}>Cancel</button></p>
        </>
      )}
    </section>
  );
}

function Hits({ of, pick }: { of: readonly Findable[]; pick: (s: Findable) => void }) {
  return (
    <ul className="hits">
      {of.map((s) => (
        <li key={idOf(s)}>
          <button type="button" className="outline hit" onClick={() => pick(s)}>
            <span className="hit-name">{nameOf(s)}</span>{s.kind === "" && <small> old form</small>}
            {s.help !== undefined && <span className="help">{firstLine(s.help)}</span>}
          </button>
        </li>
      ))}
    </ul>
  );
}

// Before anything is typed, the subjects, each closed over its settings; then the settings that the typed words find.
function Found({ all, typed, pick }: { all: readonly Findable[]; typed: string; pick: (s: Findable) => void }) {
  const subjects = useMemo(() => {
    const out = new Map<string, Findable[]>();
    for (const s of [...all].sort((a, b) => Number(a.kind === "") - Number(b.kind === ""))) {
      const title = s.kind || s.path.slice(0, s.path.length > 1 ? Math.min(2, s.path.length - 1) : 1).join(".");
      out.set(title, [...(out.get(title) ?? []), s]);
    }
    return [...out];
  }, [all]);
  const [seen, setSeen] = useState<ReadonlySet<string>>(new Set());
  if (typed.trim() === "") {
    return subjects.map(([title, of]) => (
      <details key={title} onToggle={(e) => e.currentTarget.open && !seen.has(title) && setSeen((s) => new Set(s).add(title))}>
        <summary>{title}</summary>
        {seen.has(title) && <Hits of={of} pick={pick} />}
      </details>
    ));
  }
  const { hits, keyed, found } = search(all, typed);
  return (
    <>
      {!found && <p>Nothing is found by these words.</p>}
      {hits.length > 0 && <Hits of={hits.slice(0, HITS)} pick={pick} />}
      {hits.length > HITS && <p>{hits.length - HITS} more. Type more of the name.</p>}
      {keyed.length > 0 && (
        <>
          <h5>Under a name that you type</h5>
          <Hits of={keyed} pick={pick} />
        </>
      )}
    </>
  );
}

// `there`: the setting had a line when it was picked; that line can have gone since. `given` starts the Name field. `leave`
// closes the whole of it and leaves the cursor alone.
function Picked({ editing, setting, there, given, stands, done, back, leave }: {
  editing: Editing; setting: Findable; there: boolean; given: string; stands: (setting: string) => boolean; done: (setting: string) => void; back: () => void; leave: () => void;
}) {
  const [name, setName] = useState("");
  const [key, setKey] = useState(given);
  const naming = useId();
  const { typing } = editing.hold;
  useEffect(() => {
    if (given !== "") typing(naming, true);
    return () => typing(naming, false);
  }, [naming, typing, given]);
  const first = useRef<HTMLInputElement>(null);
  const away = useRef<HTMLButtonElement>(null);
  const value = useRef<HTMLDivElement>(null);
  // Once, when the panel comes: a setting with no name of its own to type starts at the value.
  useEffect(() => (first.current ?? away.current ?? value.current?.querySelector<HTMLElement>("input, textarea, select"))?.focus(), []);
  const keyed = setting.path.includes("*");
  const { document: doc, pointer } = targetOf(setting, name, key);
  const words = settingWords(doc, pointer);
  const missing = setting.named && name === "" ? "Type a document name." : keyed && key === "" ? "Type a name." : undefined;
  const taken = missing === undefined && stands(words);
  // With nothing typed here there is nothing to keep; a typed name keeps its fields.
  const goToIt = (from: Element) => {
    const found = goTo(from, words);
    if (there) (found ? leave : back)();
  };
  // A write's late answer closes the panel that sent it and no other.
  const drawn = useRef(false);
  useEffect(() => {
    drawn.current = true;
    return () => void (drawn.current = false);
  }, []);
  const enter = (set: (v: string) => void, other: string) => (value: string) => {
    typing(naming, value !== "" || other !== "");
    set(value);
  };
  const field = (label: string, value: string, set: (v: string) => void, ref: typeof first | undefined) => (
    <label>{label}<input type="text" ref={ref} value={value} onChange={(e) => set(e.target.value)} autoComplete="off" autoCapitalize="off" spellCheck={false} /></label>
  );
  const head = (
    <>
      <p><b>{nameOf(setting)}</b>{setting.kind === "" && <small> old form</small>}</p>
      {setting.help !== undefined && <p className="help">{firstLine(setting.help)}</p>}
    </>
  );
  if (setting.not !== undefined || there) {
    return (
      <>
        {head}
        <p className="note">{setting.not !== undefined ? NOT_OFFERED[setting.not] : STANDS}</p>
        <p className="acts">
          {setting.not === undefined && <button type="button" onClick={(e) => goToIt(e.currentTarget)}>Go to it</button>}
          <button type="button" className="outline" ref={away} onClick={back}>Back to the list</button>
        </p>
      </>
    );
  }
  const fields = (
    <>
      {setting.named && field("Document name", name, enter(setName, key), first)}
      {keyed && field("Name", key, enter(setKey, name), setting.named ? undefined : first)}
      {setting.needs.length > 0 && <p className="note">This kind of document also needs: {setting.needs.join(", ")}.</p>}
      {taken && <p className="note">{STANDS} <button type="button" className="outline" onClick={(e) => goToIt(e.currentTarget)}>Go to it</button></p>}
    </>
  );
  return (
    <>
      {head}
      <div ref={value}>
        <Changeable editing={editing} row={{ ...emptyRow(doc, pointer), name: setting.path.join("."), help: undefined }} role="" added={{
          fields, typed: name !== "" || key !== "", check: () => missing ?? (taken ? STANDS : undefined), done: () => drawn.current && done(words), close: back,
        }} />
      </div>
    </>
  );
}

type Waits = Row & { readonly at: Target; readonly id: string };

// What waits for a setting that no line of the page names: at this place, and at the wider ones that reach it. A line
// offers Change only for a setting that can be typed here.
export function Waiting({ onPage, wider, contract }: { onPage: ReadonlySet<string>; wider: readonly Target[]; contract: string }) {
  const editing = useChanging();
  const all = useSettings(contract, editing?.schema)?.all;
  // A line that the person acted on stays, with what it says, after its change is gone.
  const [kept, setKept] = useState<ReadonlyMap<string, Waits>>(new Map());
  const items = useItemWaits(wider);
  const cards = useCardWaits();
  if (editing === undefined) return null;
  const lines = new Map(kept);
  for (const c of editing.changes) {
    const at = [editing.target, ...wider].find((t) => here(c, t));
    // A card's row is no setting: it stands under its card's name.
    if (!ACTS.includes(c.act) || at === undefined || c.card !== undefined) continue;
    const id = JSON.stringify(["machine" in at ? at.machine : at.place, c.document ?? "", c.pointer ?? ""]);
    lines.set(id, { ...emptyRow(c.document ?? "", c.pointer ?? ""), at, id });
  }
  const own = (r: Waits) => JSON.stringify(r.at) === JSON.stringify(editing.target);
  // This place's own line stands before a wider one of the same setting, so that Go to it opens what can be changed.
  const rows = [...lines.values()].filter((r) => !onPage.has(settingWords(r.document, r.pointer))).sort((a, b) => Number(own(b)) - Number(own(a)));
  if (rows.length === 0 && items === null && cards === null) return null;
  return (
    <section className="waits-here" aria-label="Waits here">
      <h3>Waits here</h3>
      {items}
      {cards}
      {sheets(rows, editing.schema).map((g) => (
        <div className="sheet-group" key={g.group}>
          <h4>{g.group}</h4>
          <div>
            {g.sheets.map((s) => (
              <section className="sheet" key={s.title} aria-label={shown(s.title)}>
                <h5>{shown(s.title)}</h5>
                <ul>
                  {(s.rows as readonly (Named & Waits)[]).map((r) => (
                    <Line key={r.id} editing={editing} row={r} own={own(r)} typable={all !== undefined && addable(all, r.document, r.pointer)} touched={() => setKept((k) => new Map(k).set(r.id, r))} />
                  ))}
                </ul>
              </section>
            ))}
          </div>
        </div>
      ))}
    </section>
  );
}

function Line({ editing, row, own, typable, touched }: { editing: Editing; row: Named & Waits; own: boolean; typable: boolean; touched: () => void }) {
  const li = useRef<HTMLLIElement>(null);
  const setting = settingWords(row.document, row.pointer);
  useEffect(() => {
    if (!own || editing.landed !== setting) return;
    editing.land(undefined);
    const at = document.activeElement;
    if (focusLost(at, document.body) || at?.closest(".add") !== null) li.current!.focus();
  });
  return (
    <li className="setting" ref={li} data-setting={setting} tabIndex={-1}>
      <SettingName name={row.name} />
      <div className="setting-said" />
      {row.help !== undefined && <p className="help">{firstLine(row.help)}</p>}
      <Changeable editing={{ ...editing, target: row.at, may: own && typable && editing.may }} row={row} role="" bare
        waits={own || "machine" in row.at ? undefined : TITLES[row.at.place]} touched={touched} />
    </li>
  );
}
