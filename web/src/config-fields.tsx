// The parsed fields of a configuration as a read-only tree (docs/spec/configuration-editing.md §4 item 2, §5, §7;
// ginsys/bronzeward#1270): a heading per object, a labelled item per field with the schema's description as its help
// text, a list as rows, a map as rows of key and value. Every item is text, never an input, so nothing here edits:
// the editing build (ginsys/bronzeward#1271) draws its controls from the same tree. A value never goes into an
// attribute, an id or a title: ids come from the position in the tree, and the values are text children only.
//
// Group headings are real headings in order: the panel's title is an h3, so a document is an h4, its groups h5 and
// h6 (a deeper object is shown as a row of its parent's group, not as a heading beyond h6).

// With `change` the same tree is the form of the fragment editor (ginsys/bronzeward#1271): a text node that carries an `edit` is a
// control (a text or whole-number input, a checkbox, a select) in place of its text. A control writes nothing itself: it hands the
// edit and the new value to `change`, and the page replaces the text of that node (config-edit.ts). Every control has NO_ASSIST and
// no placeholder, and its id comes from the position in the tree, never from the value.
//
// A `secret` node (build item 5b) shows no value and no value box: its reference name where it holds one, a reference control
// where the page can write one, and *Mark as secret*. No mark path goes into an attribute or an id, since a path can spell a key.

import { createContext, useContext, useEffect, useId, useRef, useState, type ReactNode, type Ref } from "react";
import { AddControl } from "./config-add.tsx";
import { validReference, type Edit, type Entry, type ReferenceAt, type RowChange, type Value } from "./config-edit.ts";
import type { AddTarget, DocView, Field, Node, Place, RowsEdit, SecretNode } from "./config-tree.ts";
import { type Declaration, EncodingSelect, KindSelect, VersionInput } from "./declaration.tsx";
import { NO_ASSIST } from "./forms.tsx";

const OBJECT_LEVELS = ["h5", "h6"] as const;

/** What a control reports: the node it edits and the value now held. */
export type Change = (edit: Edit, value: Value) => void;
/** What a row button reports: the move or the remove of one row of a list or a map (ginsys/bronzeward#1271, build item 4). True where it was written. */
export type RowsChange = (change: RowChange) => boolean;
/**
 * What the form does with secrets: add a path to the marks, and write a reference with its declaration. `shared`: the entry is a
 * shared fragment, which holds no secret, so neither is offered. `declared` is the declaration a name has now.
 */
export type Secrets = {
  readonly mark: (path: string) => void;
  readonly refer: (node: { readonly mark: string; readonly at: ReferenceAt }, name: string, declaration: Declaration) => void;
  readonly declared: (name: string) => Declaration | undefined;
  readonly shared: boolean;
};
/** What the add control hands over: one new pair or row for a collection, with the declaration where it is a reference. True where it was written. */
export type Adds = (target: AddTarget, entry: Entry, declaration?: Declaration) => boolean;
/** What the add control needs: where it hands the new entry, and what the form does with secrets. */
export type Adding = { readonly add: Adds; readonly secrets: Secrets; readonly disabled: boolean };
/** The element that shows each thing of the view, by the view's own object, so that no path or name has to be in the markup. */
export type Places = WeakMap<Place, HTMLElement>;
const Editing = createContext<{ readonly change: Change; readonly rows: RowsChange | undefined; readonly secrets: Secrets | undefined; readonly add: Adds | undefined; readonly places: Places | undefined; readonly disabled: boolean } | undefined>(undefined);

// How a value, a map key or a raw line is drawn: as the text it is, unless the page passes `show` (the rendered configuration of a
// release draws each redaction token as a badge, so a secret is never drawn as text); and whether each field carries the schema's help
// text, which a page that only reads the configuration leaves out.
const Display = createContext<{ readonly text: (text: string) => ReactNode; readonly help: boolean }>({ text: (text) => text, help: true });

const placed = (places: Places | undefined, what: Place) => (el: HTMLElement | null) => void (el !== null && places?.set(what, el));

// What takes the focus inside the row of a node, the first that is there; with none, the row itself.
const INNER: Partial<Record<Node["kind"], readonly string[]>> = {
  text: ["input:not(:disabled), select:not(:disabled)"],
  secret: ['fieldset.reference input[type="text"]:not(:disabled)', '[data-testid="secret-field"]'],
  list: ["ol"],
  map: ["dl"],
};

/**
 * Moves the focus to what shows `place`: a field's control, a secret field's reference name box or its block, a list's or a map's
 * rows, else the row, group, Other settings row or document itself, which the browser then scrolls into view. It reads no value
 * and writes none. False where nothing shown stands for the place.
 */
export function focusPlace(places: Places, place: Place): boolean {
  const row = places.get(place);
  if (row === undefined || !row.isConnected) return false;
  const inner = "kind" in place ? (INNER[place.kind] ?? []) : [];
  const el = inner.reduce<HTMLElement | null>((found, s) => found ?? row.querySelector<HTMLElement>(s), null) ?? row;
  // A row or a block takes the focus only while it has it: it never joins the Tab order.
  const added = el.matches("input, select") || el.hasAttribute("tabindex") ? ["data-place"] : ["data-place", "tabindex"];
  el.setAttribute("data-place", "");
  if (added.includes("tabindex")) el.setAttribute("tabindex", "-1");
  el.addEventListener("blur", () => added.forEach((a) => el.removeAttribute(a)), { once: true });
  el.focus();
  return true;
}

// The add control under an object, a map or a list, where the view offers one and the form has what an add needs.
function Add({ target, name }: { target: AddTarget | undefined; name: string }) {
  const ed = useContext(Editing);
  if (target === undefined || ed?.add === undefined || ed.secrets === undefined) return null;
  return <AddControl target={target} name={name} adding={{ add: ed.add, secrets: ed.secrets, disabled: ed.disabled }} />;
}

export const SHARED_NO_SECRET = "A shared fragment holds no secret: take this value out in the text editor, or keep the fragment at cluster scope.";
export const NEW_VALUE_NOTE = "Name a secret this cluster already holds. A new secret value is not entered here: write it in the text editor and mark it.";
export const BAD_REFERENCE_NAME = "Not changed: a reference name is lowercase letters, digits and hyphens, in parts joined by /, and each part begins and ends with a letter or a digit.";
export const PARTIAL_LIST = "The list does not cover every field of this kind of document.";
export const NO_KIND_LIST = "There is no secret list for this kind of document, so it shows no field. Edit it as text.";
export const OTHER_HIDDEN = "Not shown: it holds a secret or a marked value. Edit it as text.";

function MarkButton({ path, describedBy }: { path: string; describedBy?: string | undefined }) {
  const ed = useContext(Editing)!;
  // A path with a line break would be two marks, and "|" starts an embedded document's path: no line names such a node.
  if (ed.secrets === undefined || ed.secrets.shared || /[\r\n|]/.test(path)) return null;
  return <button type="button" className="outline mark-secret" aria-describedby={describedBy} disabled={ed.disabled} onClick={() => ed.secrets!.mark(path)}>Mark as secret</button>;
}

// The reference control: a name and its declaration, written together by one button, so no half-typed name reaches the text. A
// field that is there uses it to put a reference in its place, and the add control to add one (build item 4b). `current`: the name
// the field stores now. `reset` changes where another text stands under the control.
// With `live`, a new document's field (ginsys/bronzeward#1359) has no button: the control reports what it holds at each change, `undefined`
// while the name is empty and a problem while it is not a name, and the page reads it at its one press.
export type LiveReference = undefined | { readonly problem: string } | { readonly reference: string; readonly declaration: Declaration };
export const BAD_VERSION_PROBLEM = "needs a declared version of at least 1.";
export const BAD_REFERENCE_PROBLEM ="a reference name is lowercase letters, digits and hyphens, in parts joined by /, and each part begins and ends with a letter or a digit.";
export function ReferenceControl({ name, type, current, reset = "", button = "", declared, disabled, onUse, live }: {
  name: string; type: SecretNode["type"]; current?: string | undefined; reset?: string; button?: string;
  declared: Secrets["declared"]; disabled: boolean; onUse: (reference: string, declaration: Declaration) => void; live?: (r: LiveReference) => void;
}) {
  const id = useId();
  const [typed, setTyped] = useState(current ?? "");
  // The selects show what the typed name is declared as now. What the person chose here holds only while that is unchanged, so
  // the button never puts back a declaration the table, or another field, has changed since.
  const held = declared(typed);
  const over = JSON.stringify(held ?? null);
  const [chosen, choose] = useState<{ readonly over: string; readonly value: Declaration }>();
  const declaration: Declaration = chosen !== undefined && chosen.over === over ? chosen.value : (held ?? { kind: type, version: 1 });
  const declare = (value: Declaration) => choose({ over, value });
  const [bad, setBad] = useState(false);
  // Another text under the same control (a row moved, the base put back) starts it again from what that text holds.
  useEffect(() => {
    setTyped(current ?? "");
    choose(undefined);
    setBad(false);
  }, [reset]);
  // Another name brings its own declaration, if it has one: a choice made for the name before does not follow it.
  const rename = (value: string) => {
    setTyped(value);
    if (declared(value) !== undefined) choose(undefined);
  };
  const use = () => {
    if (!validReference(typed)) return setBad(true);
    setBad(false);
    onUse(typed, declaration);
  };
  const parts = { value: declaration, set: declare, disabled };
  const latest = useRef(live);
  latest.current = live;
  // A declaration the server refuses is not written: a version below 1 (a Talos CA key takes none) is named with the name that is no name.
  const problem = typed === "" ? undefined : !validReference(typed) ? BAD_REFERENCE_PROBLEM : declaration.kind !== "talos-ca-key" && !((declaration.version ?? 0) >= 1) ? BAD_VERSION_PROBLEM : undefined;
  const reported = typed === "" ? undefined : JSON.stringify(problem !== undefined ? { problem } : { reference: typed, declaration });
  useEffect(() => {
    if (latest.current === undefined) return;
    latest.current(reported === undefined ? undefined : (JSON.parse(reported) as LiveReference));
  }, [reported]);
  return (
    <fieldset className="reference">
      <legend>Reference for {name}</legend>
      <p className="help" id={`${id}-note`}>{NEW_VALUE_NOTE}</p>
      <p><label htmlFor={`${id}-name`}>Reference name</label> <input id={`${id}-name`} type="text" {...NO_ASSIST} value={typed} disabled={disabled} aria-invalid={bad || undefined} aria-describedby={`${id}-note`} onChange={(e) => rename(e.target.value)} /></p>
      <p>
        <label htmlFor={`${id}-kind`}>Kind</label> <KindSelect id={`${id}-kind`} {...parts} />{" "}
        <label htmlFor={`${id}-version`}>Version</label> <VersionInput id={`${id}-version`} {...parts} />{" "}
        <label htmlFor={`${id}-encoding`}>Encoding</label> <EncodingSelect id={`${id}-encoding`} {...parts} />
      </p>
      {live === undefined && <button type="button" disabled={disabled} onClick={use}>{button}</button>}
      {bad && <p role="status">{BAD_REFERENCE_NAME}</p>}
    </fieldset>
  );
}

function Secret({ node, name }: { node: SecretNode; name: string }) {
  const ed = useContext(Editing);
  const secrets = ed?.secrets;
  const words =
    node.reference !== undefined ? <>Reference <code>{node.reference}</code></>
    : node.marked ? "Marked as secret. Its value is not shown here."
    : node.holds === "plain" ? "This field holds a secret. Its value is stored as text and is not shown here."
    : "This field holds a secret. What it stores is not shown here.";
  return (
    <div data-testid="secret-field">
      <span className="value">{words}</span>
      {secrets !== undefined && node.listed && !node.marked && node.holds !== "reference" && <> <MarkButton path={node.mark} /></>}
      {secrets !== undefined && node.listed && (secrets.shared
        ? <p className="help">{SHARED_NO_SECRET}</p>
        : node.at !== undefined && !(node.marked && node.reference === undefined)
          ? <ReferenceControl name={name} type={node.type} current={node.reference} reset={`${node.mark}\n${node.reference ?? ""}\n${node.at.range[0]}`} button="Use this reference"
              declared={secrets.declared} disabled={ed!.disabled} onUse={(reference, declaration) => secrets.refer({ mark: node.mark, at: node.at! }, reference, declaration)} />
          : node.at === undefined && <p className="help">To put a reference in its place, edit it as text.</p>)}
    </div>
  );
}

const WHOLE = /^-?\d+$/;

// A whole number is typed as text: what is typed stays until it is a whole number, and only then does it replace the node's text.
function WholeNumber({ id, text, edit, describedBy }: { id: string; text: string; edit: Edit; describedBy: string | undefined }) {
  const ed = useContext(Editing)!;
  const [typed, setTyped] = useState<string>();
  useEffect(() => setTyped(undefined), [text]);
  const bad = typed !== undefined;
  return (
    <>
      <input id={id} type="text" inputMode="numeric" {...NO_ASSIST} value={typed ?? text} disabled={ed.disabled} aria-invalid={bad || undefined}
        aria-describedby={[describedBy, bad ? `${id}-bad` : undefined].filter(Boolean).join(" ") || undefined}
        onChange={(e) => {
          const v = e.target.value;
          if (WHOLE.test(v) && Number.isSafeInteger(Number(v))) {
            setTyped(undefined);
            ed.change(edit, Number(v));
          } else setTyped(v);
        }} />
      {bad && <span id={`${id}-bad`} role="status" className="value"> Not a whole number: this setting is unchanged.</span>}
    </>
  );
}

function Control({ id, node, describedBy }: { id: string; node: Extract<Node, { kind: "text" }>; describedBy: string | undefined }) {
  const ed = useContext(Editing)!;
  const edit = node.edit!;
  if (edit.choices !== undefined) {
    return (
      <select id={id} value={node.text} disabled={ed.disabled} aria-describedby={describedBy}
        onChange={(e) => {
          const c = edit.choices!.find((x) => String(x) === e.target.value);
          if (c !== undefined) ed.change(edit, c);
        }}>
        {edit.choices.map((c) => <option key={String(c)} value={String(c)}>{String(c)}</option>)}
      </select>
    );
  }
  if (edit.kind === "boolean") return <input id={id} type="checkbox" checked={node.text === "true"} disabled={ed.disabled} aria-describedby={describedBy} onChange={(e) => ed.change(edit, e.target.checked)} />;
  if (edit.kind === "integer") return <WholeNumber id={id} text={node.text} edit={edit} describedBy={describedBy} />;
  return <input id={id} type="text" {...NO_ASSIST} value={node.text} disabled={ed.disabled} aria-describedby={describedBy} onChange={(e) => ed.change(edit, e.target.value)} />;
}

// A row that is one of the form's controls has its own label; any other row is shown as it is, and a list or a map that carries its
// rows' places is the editor below.
function Value({ node, name }: { node: Node; name: string }): ReactNode {
  const editing = useContext(Editing);
  const show = useContext(Display).text;
  switch (node.kind) {
    case "text":
      return <span className="value">{show(node.text)}</span>;
    case "secret":
      return <Secret node={node} name={name} />;
    case "ref":
      return <>Reference <code>{node.name}</code></>;
    case "object":
      return <><Items fields={node.fields} /><Add target={node.add} name={name} /></>;
    case "list":
      if (editing?.rows !== undefined && node.edit !== undefined) return <ListRows name={name} node={node} edit={node.edit} />;
      return <ol className="rows">{node.rows.map((r, i) => <li key={i}><Value node={r} name={`${name} ${i + 1}`} /></li>)}</ol>;
    case "map":
      if (editing?.rows !== undefined && node.edit !== undefined) return <MapRows name={name} node={node} edit={node.edit} />;
      return (
        <dl className="rows">
          {node.rows.map((r, i) => <div key={i}><dt>{show(r.key)}</dt><dd><Value node={r.node} name={`${name} ${r.key}`} /></dd></div>)}
        </dl>
      );
  }
}

// The row's own control where the node is a single field the form edits, else the node as it is. `label` is the visible label.
function RowValue({ id, label, node }: { id: string; label: string; node: Node }) {
  if (node.kind === "text" && node.edit !== undefined) {
    return (
      <>
        <label id={`${id}-l`} htmlFor={id}>{label}</label> <Control id={id} node={node} describedBy={undefined} /> <MarkButton path={node.mark!} describedBy={`${id}-l`} />
      </>
    );
  }
  return (
    <>
      <span className="row-label">{label}</span> <Value node={node} name={label} />
    </>
  );
}

// A list of an editable view: a row of controls (or the row as it is) with Move up, Move down and Remove, each a button that names
// its row. After a move the focus stays on the moved row's own button; after a remove it goes to the list.
function ListRows({ name, node, edit }: { name: string; node: Extract<Node, { kind: "list" }>; edit: RowsEdit }) {
  const ed = useContext(Editing)!;
  const id = useId();
  const n = node.rows.length;
  const aim = useRef<string | undefined>(undefined);
  const box = useRef<HTMLOListElement>(null);
  // The focus moves once, after a change that was written (a refused one leaves it where it was, and so does any later edit).
  useEffect(() => {
    const target = aim.current;
    if (target === undefined) return;
    aim.current = undefined;
    const el = document.getElementById(target);
    (el !== null && !(el as HTMLButtonElement).disabled ? el : box.current)?.focus();
  });
  const press = (target: string, change: RowChange) => {
    if (ed.rows!(change)) aim.current = target;
  };
  return (
    <>
      {n === 0 && <span className="value">No rows.</span>}
      <ol className="rows" ref={box} tabIndex={-1} aria-label={name}>
        {node.rows.map((r, i) => {
          const label = `${name} row ${i + 1} of ${n}`;
          const at = edit.starts[i]!;
          const go = (to: number, side: "up" | "down") => press(`${id}-${to}-${to === 0 && side === "up" ? "down" : to === n - 1 && side === "down" ? "up" : side}`, { kind: "move", ...edit.address, from: i, to, at });
          return (
            <li key={i} role="group" aria-label={label} ref={placed(ed.places, r)}>
              <RowValue id={`${id}-${i}-c`} label={`${name} ${i + 1}`} node={r} />{" "}
              <button type="button" id={`${id}-${i}-up`} aria-label={`Move up ${label}`} disabled={ed.disabled || i === 0} onClick={() => go(i - 1, "up")}>Move up</button>{" "}
              <button type="button" id={`${id}-${i}-down`} aria-label={`Move down ${label}`} disabled={ed.disabled || i === n - 1} onClick={() => go(i + 1, "down")}>Move down</button>{" "}
              <button type="button" aria-label={`Remove ${label}`} disabled={ed.disabled} onClick={() => press("", { kind: "remove", ...edit.address, index: i, at })}>Remove</button>
            </li>
          );
        })}
      </ol>
      <Add target={node.add} name={name} />
    </>
  );
}

// A map of an editable view: a row of key and value, with Remove. A key is not edited: a rename is a remove and a new key in the text.
function MapRows({ name, node, edit }: { name: string; node: Extract<Node, { kind: "map" }>; edit: RowsEdit }) {
  const ed = useContext(Editing)!;
  const id = useId();
  const aim = useRef(false);
  const box = useRef<HTMLDListElement>(null);
  useEffect(() => {
    if (!aim.current) return;
    aim.current = false;
    box.current?.focus();
  });
  return (
    <>
      {node.rows.length === 0 && <span className="value">No rows.</span>}
      <dl className="rows" ref={box} tabIndex={-1} aria-label={name}>
        {node.rows.map((r, i) => (
          <div key={i} role="group" aria-label={`${name} ${r.key}`} ref={placed(ed.places, r.node)}>
            <dt>{r.node.kind === "text" && r.node.edit !== undefined ? <label id={`${id}-${i}-l`} htmlFor={`${id}-${i}-c`}>{r.key}</label> : r.key}</dt>
            <dd>
              {r.node.kind === "text" && r.node.edit !== undefined ? <><Control id={`${id}-${i}-c`} node={r.node} describedBy={undefined} /> <MarkButton path={r.node.mark!} describedBy={`${id}-${i}-l`} /></> : <Value node={r.node} name={`${name} ${r.key}`} />}{" "}
              <button type="button" aria-label={`Remove ${name} ${r.key}`} disabled={ed.disabled}
                onClick={() => {
                  if (ed.rows!({ kind: "removeKey", ...edit.address, key: r.key, at: edit.starts[i]! })) aim.current = true;
                }}>Remove</button>
            </dd>
          </div>
        ))}
      </dl>
      <Add target={node.add} name={name} />
    </>
  );
}

// The fields of an object inside a row, or a run of plain fields of a group: a label, its value, its help text tied to the value.
function Items({ fields, prefix }: { fields: readonly Field[]; prefix?: string }) {
  const id = useId();
  const ed = useContext(Editing);
  const editing = ed !== undefined;
  const withHelp = useContext(Display).help;
  return (
    <dl>
      {fields.map((f, i) => {
        const help = `${prefix ?? id}-h${i}`;
        const helpText = withHelp ? f.help : undefined;
        const describedBy = helpText === undefined ? undefined : help;
        // A control is labelled by its key (a real label, tied by id), and carries its help text as its description.
        if (editing && f.node.kind === "text" && f.node.edit !== undefined) {
          const control = `${help}-c`;
          return (
            <div key={i} ref={placed(ed.places, f.node)}>
              <dt><label id={`${help}-l`} htmlFor={control}>{f.name}</label></dt>
              <dd><Control id={control} node={f.node} describedBy={describedBy} /> <MarkButton path={f.node.mark!} describedBy={`${help}-l`} /></dd>
              {helpText !== undefined && <dd id={help} className="help">{helpText}</dd>}
            </div>
          );
        }
        return (
          <div key={i} ref={placed(ed?.places, f.node)}>
            <dt>{f.name}</dt>
            <dd aria-describedby={describedBy}><Value node={f.node} name={f.name} /></dd>
            {helpText !== undefined && <dd id={help} className="help">{helpText}</dd>}
          </div>
        );
      })}
    </dl>
  );
}

// A group: its plain fields in one list, an object field as a group of its own with a heading, in document order, then its add
// control. `name` is what the group is called.
function Group({ fields, depth, add, name }: { fields: readonly Field[]; depth: number; add: AddTarget | undefined; name: string }) {
  const id = useId();
  const places = useContext(Editing)?.places;
  const withHelp = useContext(Display).help;
  const runs: (readonly Field[] | Field)[] = [];
  for (const f of fields) {
    const last = runs[runs.length - 1];
    if (f.node.kind === "object" && depth < OBJECT_LEVELS.length) runs.push(f);
    else if (Array.isArray(last)) (last as Field[]).push(f);
    else runs.push([f]);
  }
  return (
    <>
      {runs.map((run, i) => {
        if (Array.isArray(run)) return <Items key={i} fields={run as readonly Field[]} prefix={`${id}-${i}`} />;
        const f = run as Field;
        const Heading = OBJECT_LEVELS[depth]!;
        const head = `${id}-${i}`;
        return (
          <section key={i} aria-labelledby={head} ref={placed(places, f.node)}>
            <Heading id={head}>{f.name}</Heading>
            {withHelp && f.help !== undefined && <p className="help" id={`${head}-help`}>{f.help}</p>}
            <Group fields={(f.node as Extract<Node, { kind: "object" }>).fields} depth={depth + 1} add={(f.node as Extract<Node, { kind: "object" }>).add} name={f.name} />
          </section>
        );
      })}
      <Add target={add} name={name} />
    </>
  );
}

/**
 * The documents of a parsed view, one section each, then each one's Other settings with their raw lines. With `change` the fields
 * that carry an edit are controls (`disabled` while the page takes no edit), and an Other settings row says it is edited as text.
 */
export function ConfigFields({ docs, label, ref, change, rows, secrets, add, places, disabled = false, show, help = true }: { docs: readonly DocView[]; label: string; ref?: Ref<HTMLDivElement>; change?: Change; rows?: RowsChange; secrets?: Secrets; add?: Adds; places?: Places; disabled?: boolean; show?: (text: string) => ReactNode; help?: boolean }) {
  const id = useId();
  const shown = (text: string) => (show === undefined ? text : show(text));
  const tree = (
    <>
      {docs.length === 0 && <p>There are no settings in this text: it holds comments only, or nothing.</p>}
      {docs.map((d, i) => (
        <section key={i} aria-labelledby={`${id}-d${i}`} ref={placed(places, d)}>
          <h4 id={`${id}-d${i}`}>{d.heading}</h4>
          {d.list !== undefined && <p className="help">{d.list === "partial" ? PARTIAL_LIST : NO_KIND_LIST}</p>}
          <Group fields={d.fields} depth={0} add={d.add} name={`document ${i + 1}`} />
          {d.other.length > 0 && (
            <section aria-labelledby={`${id}-o${i}`}>
              <h5 id={`${id}-o${i}`}>Other settings</h5>
              {change !== undefined && <p className="help">These are shown as they are stored and are edited as text.</p>}
              <ul className="other">
                {d.other.map((o, j) => <li key={j} ref={placed(places, o)}><code>{shown(o.path)}</code>{o.hidden === true ? <p className="help">{OTHER_HIDDEN}</p> : <pre>{shown(o.lines)}</pre>}</li>)}
              </ul>
            </section>
          )}
        </section>
      ))}
    </>
  );
  // `ref` is where focus lands when the fields appear in place of a button that took it away (tabIndex -1: reachable by a move, not by Tab).
  return (
    <div ref={ref} tabIndex={-1} className="config-fields" data-testid="config-fields" role="group" aria-label={label}>
      <Display value={{ text: shown, help }}>{change === undefined ? tree : <Editing value={{ change, rows, secrets, add, places, disabled }}>{tree}</Editing>}</Display>
    </div>
  );
}
