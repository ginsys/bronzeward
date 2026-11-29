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

import { createContext, useContext, useEffect, useId, useRef, useState, type ReactNode, type Ref } from "react";
import type { Edit, RowChange, Value } from "./config-edit.ts";
import type { DocView, Field, Node, RowsEdit } from "./config-tree.ts";
import { NO_ASSIST } from "./forms.tsx";

const OBJECT_LEVELS = ["h5", "h6"] as const;

/** What a control reports: the node it edits and the value now held. */
export type Change = (edit: Edit, value: Value) => void;
/** What a row button reports: the move or the remove of one row of a list or a map (ginsys/bronzeward#1271, build item 4). */
export type RowsChange = (change: RowChange) => void;
const Editing = createContext<{ readonly change: Change; readonly rows: RowsChange | undefined; readonly disabled: boolean } | undefined>(undefined);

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
  switch (node.kind) {
    case "text":
      return <span className="value">{node.text}</span>;
    case "ref":
      return <>Reference <code>{node.name}</code></>;
    case "object":
      return <Items fields={node.fields} />;
    case "list":
      if (editing?.rows !== undefined && node.edit !== undefined) return <ListRows name={name} node={node} edit={node.edit} />;
      return <ol className="rows">{node.rows.map((r, i) => <li key={i}><Value node={r} name={`${name} ${i + 1}`} /></li>)}</ol>;
    case "map":
      if (editing?.rows !== undefined && node.edit !== undefined) return <MapRows name={name} node={node} edit={node.edit} />;
      return (
        <dl className="rows">
          {node.rows.map((r, i) => <div key={i}><dt>{r.key}</dt><dd><Value node={r.node} name={`${name} ${r.key}`} /></dd></div>)}
        </dl>
      );
  }
}

// The row's own control where the node is a single field the form edits, else the node as it is. `label` is the visible label.
function RowValue({ id, label, node }: { id: string; label: string; node: Node }) {
  if (node.kind === "text" && node.edit !== undefined) {
    return (
      <>
        <label htmlFor={id}>{label}</label> <Control id={id} node={node} describedBy={undefined} />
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
  const aim = useRef<{ readonly node: Node; readonly target: string } | undefined>(undefined);
  const box = useRef<HTMLOListElement>(null);
  // The focus moves only once the view has changed (a refused change leaves it where it was).
  useEffect(() => {
    const a = aim.current;
    if (a === undefined || a.node === node) return;
    aim.current = undefined;
    const el = document.getElementById(a.target);
    (el !== null && !(el as HTMLButtonElement).disabled ? el : box.current)?.focus();
  });
  const press = (target: string, change: RowChange) => {
    aim.current = { node, target };
    ed.rows!(change);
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
            <li key={i} role="group" aria-label={label}>
              <RowValue id={`${id}-${i}-c`} label={`${name} ${i + 1}`} node={r} />{" "}
              <button type="button" id={`${id}-${i}-up`} aria-label={`Move up ${label}`} disabled={ed.disabled || i === 0} onClick={() => go(i - 1, "up")}>Move up</button>{" "}
              <button type="button" id={`${id}-${i}-down`} aria-label={`Move down ${label}`} disabled={ed.disabled || i === n - 1} onClick={() => go(i + 1, "down")}>Move down</button>{" "}
              <button type="button" aria-label={`Remove ${label}`} disabled={ed.disabled} onClick={() => press("", { kind: "remove", ...edit.address, index: i, at })}>Remove</button>
            </li>
          );
        })}
      </ol>
    </>
  );
}

// A map of an editable view: a row of key and value, with Remove. A key is not edited: a rename is a remove and a new key in the text.
function MapRows({ name, node, edit }: { name: string; node: Extract<Node, { kind: "map" }>; edit: RowsEdit }) {
  const ed = useContext(Editing)!;
  const id = useId();
  const aim = useRef<Node | undefined>(undefined);
  const box = useRef<HTMLDListElement>(null);
  useEffect(() => {
    if (aim.current === undefined || aim.current === node) return;
    aim.current = undefined;
    box.current?.focus();
  });
  return (
    <>
      {node.rows.length === 0 && <span className="value">No rows.</span>}
      <dl className="rows" ref={box} tabIndex={-1} aria-label={name}>
        {node.rows.map((r, i) => (
          <div key={i} role="group" aria-label={`${name} ${r.key}`}>
            <dt>{r.node.kind === "text" && r.node.edit !== undefined ? <label htmlFor={`${id}-${i}-c`}>{r.key}</label> : r.key}</dt>
            <dd>
              {r.node.kind === "text" && r.node.edit !== undefined ? <Control id={`${id}-${i}-c`} node={r.node} describedBy={undefined} /> : <Value node={r.node} name={`${name} ${r.key}`} />}{" "}
              <button type="button" aria-label={`Remove ${name} ${r.key}`} disabled={ed.disabled}
                onClick={() => {
                  aim.current = node;
                  ed.rows!({ kind: "removeKey", ...edit.address, key: r.key, at: edit.starts[i]! });
                }}>Remove</button>
            </dd>
          </div>
        ))}
      </dl>
    </>
  );
}

// The fields of an object inside a row, or a run of plain fields of a group: a label, its value, its help text tied to the value.
function Items({ fields, prefix }: { fields: readonly Field[]; prefix?: string }) {
  const id = useId();
  const editing = useContext(Editing) !== undefined;
  return (
    <dl>
      {fields.map((f, i) => {
        const help = `${prefix ?? id}-h${i}`;
        const describedBy = f.help === undefined ? undefined : help;
        // A control is labelled by its key (a real label, tied by id), and carries its help text as its description.
        if (editing && f.node.kind === "text" && f.node.edit !== undefined) {
          const control = `${help}-c`;
          return (
            <div key={i}>
              <dt><label htmlFor={control}>{f.name}</label></dt>
              <dd><Control id={control} node={f.node} describedBy={describedBy} /></dd>
              {f.help !== undefined && <dd id={help} className="help">{f.help}</dd>}
            </div>
          );
        }
        return (
          <div key={i}>
            <dt>{f.name}</dt>
            <dd aria-describedby={describedBy}><Value node={f.node} name={f.name} /></dd>
            {f.help !== undefined && <dd id={help} className="help">{f.help}</dd>}
          </div>
        );
      })}
    </dl>
  );
}

// A group: its plain fields in one list, an object field as a group of its own with a heading, in document order.
function Group({ fields, depth }: { fields: readonly Field[]; depth: number }) {
  const id = useId();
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
          <section key={i} aria-labelledby={head}>
            <Heading id={head}>{f.name}</Heading>
            {f.help !== undefined && <p className="help" id={`${head}-help`}>{f.help}</p>}
            <Group fields={(f.node as Extract<Node, { kind: "object" }>).fields} depth={depth + 1} />
          </section>
        );
      })}
    </>
  );
}

/**
 * The documents of a parsed view, one section each, then each one's Other settings with their raw lines. With `change` the fields
 * that carry an edit are controls (`disabled` while the page takes no edit), and an Other settings row says it is edited as text.
 */
export function ConfigFields({ docs, label, ref, change, rows, disabled = false }: { docs: readonly DocView[]; label: string; ref?: Ref<HTMLDivElement>; change?: Change; rows?: RowsChange; disabled?: boolean }) {
  const id = useId();
  const tree = (
    <>
      {docs.length === 0 && <p>There are no settings in this text: it holds comments only, or nothing.</p>}
      {docs.map((d, i) => (
        <section key={i} aria-labelledby={`${id}-d${i}`}>
          <h4 id={`${id}-d${i}`}>{d.heading}</h4>
          <Group fields={d.fields} depth={0} />
          {d.other.length > 0 && (
            <section aria-labelledby={`${id}-o${i}`}>
              <h5 id={`${id}-o${i}`}>Other settings</h5>
              {change !== undefined && <p className="help">These are shown as they are stored and are edited as text.</p>}
              <ul className="other">
                {d.other.map((o, j) => <li key={j}><code>{o.path}</code><pre>{o.lines}</pre></li>)}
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
      {change === undefined ? tree : <Editing value={{ change, rows, disabled }}>{tree}</Editing>}
    </div>
  );
}
