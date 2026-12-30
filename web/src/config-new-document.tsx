// A new document of a fragment, chosen from the schema's kinds (docs/spec/configuration-editing.md §4 item 11; ginsys/bronzeward#1359):
// every kind of the contract's top-level choice by name and one line, a search, the fields the kind requires, and one press that
// writes the document with them. The kind's `apiVersion` and `kind` are written by that press and never typed. A required field that
// is empty is named and nothing is written, so no empty or placeholder node reaches the text; a field that takes a secret takes a
// reference only (config-add.tsx), and a kind the form cannot write says why and leaves the text editor to the person.

import { useEffect, useId, useRef, useState } from "react";
import type { components } from "./api/v1";
import { type DocumentToAdd, type Entry, type NewValue, UNWRITABLE } from "./config-edit.ts";
import { type Live, LiveOffer, NOT_A_CHOICE, NOT_WHOLE, SEPARATOR } from "./config-live-fields.tsx";
import type { Adding, Secrets } from "./config-fields.tsx";
import { KIND_GROUPS, kindGroup, type KindChoice, type KindRoute, LEGACY_NAME, type Setting } from "./config-tree.ts";
import type { Declaration } from "./declaration.tsx";
import { NO_ASSIST, useUnsaved } from "./forms.tsx";
import { useServerRevision } from "./shell.tsx";
import { useBody } from "./titles.tsx";
import { KIND_SET, KIND_SET_LEGEND, KIND_SET_NOT_READ } from "./words.ts";

// The first API revision with `GET /clusters/{id}/document-kinds`; an earlier server answers 404, so it is not asked
// (client contracts §7, item 1).
const KINDS_REVISION = 48;

/** Where the kinds come from: the contract of the draft's cluster, which is what decides what a fragment of it can hold, or in the library the version the fragment is for. */
export const NEW_DOCUMENT_CONTRACT = (contract: string, cluster = true) => `The kinds below are those of Talos ${contract}, ${cluster ? "the contract of this draft's cluster" : "the version this fragment is for"}.`;
export const NEW_DOCUMENT_SHARED = "A shared fragment is adopted by other clusters, which may run another Talos version.";
export const NO_KIND_MATCHES = "No kind matches. Search by a part of its name or of its description.";
export const WRITE_IN_TEXT = "Write it in the text editor";
export const NEED_START = "Not added: choose one setting to start with and give it a value. Nothing was written.";
/** A field that holds something that cannot be written is named with what is wrong, as an empty one is. */
export const cannotWrite = (name: string, problem: string) => `Not added: ${name} ${problem} Nothing was written.`;

const listed = (names: readonly string[]) => names.join(", ");
/** The names of the fields still empty, in the order the document gives them. Nothing is written until none is. */
export const emptyRequired = (names: readonly string[]) => `Not added: ${listed(names)} ${names.length === 1 ? "is" : "are"} still empty. Nothing was written.`;
/** What a kind the form cannot write says: the reason, and that the text editor is the way. */
export function textForKind(why: Exclude<KindRoute, { form: true }>["why"], names: readonly string[]): string {
  if (why === "free-form") return `The form cannot write ${listed(names)} of this kind. Write the document in the text editor.`;
  if (why === "nested") return `${listed(names)} of this kind has settings of its own that must be set, which the form cannot collect one by one. Write the document in the text editor.`;
  if (why === "shared-secret") return `${listed(names)} of this kind is a secret, and a shared fragment holds none. Write the document in the text editor, or keep the fragment at cluster scope.`;
  return "There is no secret list for this kind of document, so the form writes none of it. Write it in the text editor.";
}

type Props = {
  /** What the leave question names while a field of the new document holds something. */
  readonly what: string;
  readonly kinds: readonly KindChoice[];
  readonly contract: string;
  /** The draft's cluster, whose machines' kinds are marked; a library fragment has none. */
  readonly cluster?: string;
  /** The contract is the fragment's own version, not the one of the draft's cluster. */
  readonly ownVersion?: boolean;
  readonly shared: boolean;
  readonly secrets: Secrets;
  readonly disabled: boolean;
  /** The pane holds no document yet: the kinds are shown at once. Otherwise they are behind "Add another document". */
  readonly first: boolean;
  /** Writes the document into the held text, with the declarations its references need; true where it was written. */
  readonly onAdd: (doc: DocumentToAdd, declarations: Readonly<Record<string, Declaration>>) => boolean;
  /** Opens the text editor, for a kind the form cannot write. */
  readonly onText: () => void;
};

// What a required field holds before the press: text typed (a plain value), or what its control reports at each change (a list row, a
// reference, an object's setting). The press reads both as they stand, so no field has a step of its own.
type Held = { readonly typed: Readonly<Record<string, string>>; readonly live: Readonly<Record<string, Live>> };
const NONE: Held = { typed: {}, live: {} };

function Required({ s, held, update, adding, disabled }: { s: Setting; held: Held; update: (f: (h: Held) => Held) => void; adding: Adding; disabled: boolean }) {
  const id = useId();
  const offer = s.offer;
  const help = s.help === undefined ? undefined : <p className="help" id={`${id}-h`}>{s.help}</p>;
  const typed = held.typed[s.name] ?? "";
  const type = (v: string) => update((h) => ({ ...h, typed: { ...h.typed, [s.name]: v } }));
  if (offer.kind === "value") {
    const common = { id: `${id}-v`, disabled, value: typed, "aria-describedby": s.help === undefined ? undefined : `${id}-h`, onChange: (e: { target: { value: string } }) => type(e.target.value) };
    const choices = offer.choices ?? (offer.type === "boolean" ? [true, false] : undefined);
    return (
      <fieldset data-testid={`required-${s.name}`}>
        <p>
          <label htmlFor={`${id}-v`}>{s.name}</label>{" "}
          {choices !== undefined ? (
            <select {...common}>
              <option value="">Choose a value</option>
              {choices.map((c) => <option key={String(c)} value={String(c)}>{String(c)}</option>)}
            </select>
          ) : (
            <input {...common} type="text" {...(offer.type === "integer" && { inputMode: "numeric" as const })} {...NO_ASSIST} />
          )}
        </p>
        {help}
      </fieldset>
    );
  }
  return (
    <fieldset data-testid={`required-${s.name}`}>
      <legend>{s.name}</legend>
      {help}
      <LiveOffer offer={offer} name={s.name} adding={adding} report={(state) => update((h) => ({ ...h, live: { ...h.live, [s.name]: state } }))} />
    </fieldset>
  );
}

// What a typed required value gives: nothing while empty, the value, or why it cannot be written (a number that is not whole).
function typedLive(s: Setting, text: string): Live {
  if (s.offer.kind !== "value" || text === "") return undefined;
  if (s.offer.choices !== undefined) {
    const chosen = s.offer.choices.find((c) => String(c) === text);
    return chosen === undefined ? { problem: NOT_A_CHOICE } : { value: { scalar: chosen } };
  }
  if (s.offer.type === "boolean") return { value: { scalar: text === "true" } };
  if (s.offer.type === "integer") return UNWRITABLE.test(text) ? { problem: SEPARATOR } : /^-?\d+$/.test(text) && Number.isSafeInteger(Number(text)) ? { value: { scalar: Number(text) } } : { problem: NOT_WHOLE };
  if (UNWRITABLE.test(text)) return { problem: SEPARATOR };
  return { value: { scalar: text } };
}

function Fill({ kind, props, back, done }: { kind: KindChoice; props: Props; back: () => void; done: () => void }) {
  const [held, update] = useState<Held>(NONE);
  const [status, setStatus] = useState<string>();
  const adding: Adding = { add: () => false, secrets: props.secrets, disabled: props.disabled };
  // What the fields hold is in the document only after the press, so leaving drops it: the page asks while a control the
  // person changed is still there and not empty. A field prefilled by the form is not theirs.
  const changed = useRef(new Set<Element>());
  const [, touch] = useState(0);
  const [typed, setTyped] = useState(false);
  useEffect(() => setTyped([...changed.current].some((el) => el.isConnected && (el as HTMLInputElement).value !== "")));
  useUnsaved(props.what, typed);
  const route = kind.route;
  if (!route.form) {
    return (
      <div>
        <h4>{kind.name}</h4>
        <p className="help">{kind.line}</p>
        <p>{textForKind(route.why, route.names)}</p>
        <p>
          <button type="button" onClick={props.onText}>{WRITE_IN_TEXT}</button>{" "}
          <button type="button" className="outline" disabled={props.disabled} onClick={back}>Choose another kind</button>
        </p>
      </div>
    );
  }
  const add = () => {
    const entries: Entry[] = [];
    const empty: string[] = [];
    const declarations: Record<string, Declaration> = {};
    // Each field is read as it stands now: what the person typed or chose is what is written, with no step between.
    for (const s of kind.required) {
      const here: Live = s.offer.kind === "value" ? typedLive(s, held.typed[s.name] ?? "") : held.live[s.name];
      if (here === undefined) empty.push(s.name);
      else if ("problem" in here) return setStatus(cannotWrite(s.name, here.problem));
      else {
        entries.push({ key: s.name, value: here.value });
        // The reference a nested value ends in, if it does, is the one the declaration is for.
        const r = leafReference(here.value);
        if (here.declaration !== undefined && r !== undefined) declarations[r] = here.declaration;
      }
    }
    if (empty.length > 0) return setStatus(emptyRequired(empty));
    if (kind.start !== undefined) {
      const first = held.live["start"];
      if (first === undefined || ("value" in first && !("key" in first.value))) return setStatus(NEED_START);
      if ("problem" in first) return setStatus(cannotWrite(first.setting ?? "the setting", first.problem));
      entries.push(first.value as Entry);
      const r = leafReference(first.value);
      if (first.declaration !== undefined && r !== undefined) declarations[r] = first.declaration;
    }
    setStatus(undefined);
    if (props.onAdd({ head: kind.head, entries }, declarations)) done();
  };
  return (
    <div role="group" aria-label={`Add ${kind.name}`} onChange={(e) => { changed.current.add(e.target as Element); touch((n) => n + 1); }}>
      <h4>Add {kind.name}</h4>
      <p className="help">{kind.line}</p>
      {kind.required.map((s) => <Required key={s.name} s={s} held={held} update={update} adding={adding} disabled={props.disabled} />)}
      {kind.start !== undefined && (
        <fieldset data-testid="required-start">
          <legend>One setting to start with</legend>
          <LiveOffer offer={kind.start} name="setting" adding={adding} report={(state) => update((h) => ({ ...h, live: { ...h.live, start: state } }))} />
        </fieldset>
      )}
      <p>
        <button type="button" disabled={props.disabled} onClick={add}>Add this document</button>{" "}
        <button type="button" className="outline" disabled={props.disabled} onClick={back}>Choose another kind</button>
      </p>
      {status !== undefined && <p role="status">{status}</p>}
    </div>
  );
}

// The reference a nested entry ends in, if it ends in one.
function leafReference(v: NewValue): string | undefined {
  if ("key" in v) return leafReference(v.value);
  if ("item" in v) return leafReference(v.item);
  return "reference" in v ? v.reference : undefined;
}

/** The chooser of a new document: closed behind one press where the fragment holds a document already, open where it holds none. */
export function NewDocument(props: Props) {
  const id = useId();
  const [shown, show] = useState(props.first);
  const [query, search] = useState("");
  const [picked, pick] = useState<string>();
  const opener = useRef<HTMLButtonElement>(null);
  const open = props.first || shown;
  const finish = () => {
    pick(undefined);
    search("");
    if (!props.first) {
      show(false);
      queueMicrotask(() => opener.current?.focus());
    }
  };
  const kind = props.kinds.find((k) => k.def === picked);
  const q = query.trim().toLowerCase();
  const matching = props.kinds.filter((k) => q === "" || k.name.toLowerCase().includes(q) || k.line.toLowerCase().includes(q));
  // What the cluster's machines already set (persistence-api §3.2.5): undefined while not asked or not answered, null where
  // the read failed. The old whole configuration has no kind of its own, so the answer says it apart. An entry is matched by
  // its document kind, never by its name: one the schema gives no kind is named by its definition.
  const revision = useServerRevision();
  const set = useBody<components["schemas"]["DocumentKindsBody"]>(props.cluster !== undefined && revision !== undefined && revision >= KINDS_REVISION ? `/clusters/${encodeURIComponent(props.cluster)}/document-kinds` : undefined);
  const isSet = (k: KindChoice) => set != null && (k.name === LEGACY_NAME ? set.legacy : k.head !== null && set.kinds.includes(k.head.kind));
  const note = set === null ? KIND_SET_NOT_READ : props.kinds.some(isSet) ? KIND_SET_LEGEND : undefined;
  return (
    <div data-testid="new-document">
      {!open && <p><button type="button" ref={opener} className="outline" disabled={props.disabled} onClick={() => show(true)}>Add another document</button></p>}
      {open && (
        <section aria-label="New document">
          <h4>{props.first ? "Choose a document" : "Add another document"}</h4>
          <p className="help">{NEW_DOCUMENT_CONTRACT(props.contract, props.cluster !== undefined && props.ownVersion !== true)}{props.shared && ` ${NEW_DOCUMENT_SHARED}`}</p>
          {kind !== undefined ? <Fill key={kind.def} kind={kind} props={props} back={() => pick(undefined)} done={finish} /> : (
            <>
              <p><label htmlFor={`${id}-q`}>Search the kinds</label>{" "}<input id={`${id}-q`} type="text" {...NO_ASSIST} value={query} onChange={(e) => search(e.target.value)} /></p>
              {note !== undefined && <p className="help" data-testid="kind-marks">{note}</p>}
              {matching.length === 0 ? <p role="status">{NO_KIND_MATCHES}</p> : KIND_GROUPS.map((group) => {
                const here = matching.filter((k) => kindGroup(k.def) === group);
                return here.length === 0 ? null : (
                  <section key={group} data-testid="kind-group" aria-label={group}>
                    <h5>{group}</h5>
                    <ul data-testid="kinds" aria-label={`Document kinds: ${group}`}>
                      {here.map((k) => (
                        <li key={k.def}><button type="button" className="outline" disabled={props.disabled} onClick={() => pick(k.def)}>{k.name}</button> {isSet(k) && <><span className="badge">{KIND_SET}</span> </>}<span className="help">{k.line}</span></li>
                      ))}
                    </ul>
                  </section>
                );
              })}
              {!props.first && <p><button type="button" className="outline" onClick={finish}>Close</button></p>}
            </>
          )}
        </section>
      )}
    </div>
  );
}
