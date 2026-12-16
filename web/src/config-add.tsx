// The form's add control (docs/spec/configuration-editing.md §4 items 3 and 7; ginsys/bronzeward#1271, build item 4b): a new row of a
// list, a new key of a map, or a setting the fragment does not set. It collects the whole new pair or row, through whatever new
// objects, maps and lists lead to one value or reference, and one press hands it over, so no empty or placeholder node is written.
//
// What a part takes is decided from its whole path before its box is shown (`Offer`, config-tree.ts). A map's key is part of the
// path: the key comes first, and what was typed for its value is dropped when the key turns the path into a listed one or back,
// because each kind of offer is its own component. A listed path takes the name of a secret only, never a value. A typed key or
// value is protected input: it is in no id, no title and no placeholder.

import { useEffect, useId, useRef, useState } from "react";
import { keyRefusal, type Entry, type KeyRefusal, type NewValue, type Value } from "./config-edit.ts";
import type { AddTarget, Offer } from "./config-tree.ts";
import type { Declaration } from "./declaration.tsx";
import { NO_ASSIST } from "./forms.tsx";
import { type Adding, ReferenceControl, SHARED_NO_SECRET } from "./config-fields.tsx";

export const ADD_NEEDS_VALUE = "Not added: type or choose a value first. An empty value is written in the text editor.";
export const ADD_NOT_WHOLE = "Not added: this setting takes a whole number.";
export const KEY_REFUSALS: Readonly<Record<KeyRefusal, string>> = {
  empty: "Type a key first.",
  spaces: "A key does not begin or end with a space here.",
  characters: "A key holds no line break and no control character here.",
  bar: 'A key with "|" cannot be marked, so it is added in the text editor.',
  reserved: "A merge key and a patch directive are written in the text editor.",
  duplicate: "This key is there already.",
};

type Part<O extends Offer["kind"]> = {
  readonly offer: Extract<Offer, { kind: O }>;
  /** What the value or row is called, as the reference control's heading names it. */
  readonly name: string;
  /** Hands the finished value up, with the declaration where it is a reference. */
  readonly done: (value: NewValue, declaration?: Declaration) => void;
  readonly adding: Adding;
  /** What the press that hands the value up says; a new document collects its fields with "Set" and writes them with one press. */
  readonly word?: string | undefined;
};

function ValuePart({ offer, done, adding, word }: Part<"value">) {
  const id = useId();
  const [typed, setTyped] = useState("");
  const [checked, setChecked] = useState(false);
  const [problem, setProblem] = useState<string>();
  const add = () => {
    let value: Value = typed;
    if (offer.choices !== undefined) {
      const chosen = offer.choices.find((c) => String(c) === typed);
      if (chosen === undefined) return setProblem(ADD_NEEDS_VALUE);
      value = chosen;
    } else if (offer.type === "boolean") value = checked;
    else if (typed === "") return setProblem(ADD_NEEDS_VALUE);
    else if (offer.type === "integer") {
      if (!/^-?\d+$/.test(typed) || !Number.isSafeInteger(Number(typed))) return setProblem(ADD_NOT_WHOLE);
      value = Number(typed);
    }
    setProblem(undefined);
    done({ scalar: value });
  };
  const common = { id: `${id}-v`, disabled: adding.disabled, "aria-invalid": problem !== undefined || undefined };
  return (
    <>
      <p>
        <label htmlFor={`${id}-v`}>Value</label>{" "}
        {offer.choices !== undefined ? (
          <select {...common} value={typed} onChange={(e) => setTyped(e.target.value)}>
            <option value="">Choose a value</option>
            {offer.choices.map((c) => <option key={String(c)} value={String(c)}>{String(c)}</option>)}
          </select>
        ) : offer.type === "boolean" ? (
          <input {...common} type="checkbox" checked={checked} onChange={(e) => setChecked(e.target.checked)} />
        ) : (
          <input {...common} type="text" {...(offer.type === "integer" && { inputMode: "numeric" as const })} {...NO_ASSIST} value={typed} onChange={(e) => setTyped(e.target.value)} />
        )}{" "}
        <button type="button" disabled={adding.disabled} onClick={add}>{word ?? "Add"}</button>
      </p>
      {problem !== undefined && <p role="status">{problem}</p>}
    </>
  );
}

function SecretPart({ offer, name, done, adding, word }: Part<"secret">) {
  if (adding.secrets.shared) return <p className="help">{SHARED_NO_SECRET}</p>;
  return <ReferenceControl name={name} type={offer.type} button={word ?? "Add this reference"} declared={adding.secrets.declared} disabled={adding.disabled} onUse={(reference, declaration) => done({ reference }, declaration)} />;
}

// One setting of a new or present object, picked by name.
function ObjectPart({ offer, done, adding, word }: Part<"object">) {
  const id = useId();
  const [picked, pick] = useState("");
  const setting = offer.settings.find((s) => s.name === picked);
  return (
    <>
      <p>
        <label htmlFor={`${id}-s`}>Setting</label>{" "}
        <select id={`${id}-s`} value={setting === undefined ? "" : picked} disabled={adding.disabled} aria-describedby={setting?.help === undefined ? undefined : `${id}-h`} onChange={(e) => pick(e.target.value)}>
          <option value="">Choose a setting</option>
          {offer.settings.map((s) => <option key={s.name} value={s.name}>{s.name}</option>)}
        </select>
      </p>
      {setting !== undefined && (
        <div key={setting.name}>
          {setting.help !== undefined && <p className="help" id={`${id}-h`}>{setting.help}</p>}
          <OfferPart offer={setting.offer} name={setting.name} adding={adding} word={word} done={(value, declaration) => done({ key: setting.name, value }, declaration)} />
        </div>
      )}
    </>
  );
}

// A key first: nothing for its value shows until the key is one that can be added.
function MapPart({ offer, done, adding, present, word }: Part<"map"> & { readonly present: readonly string[] }) {
  const id = useId();
  const [key, setKey] = useState("");
  const refused = keyRefusal(key, present);
  const value = refused === undefined ? offer.entry(key) : undefined;
  return (
    <>
      <p><label htmlFor={`${id}-k`}>Key</label> <input id={`${id}-k`} type="text" {...NO_ASSIST} value={key} disabled={adding.disabled} aria-invalid={(key !== "" && refused !== undefined) || undefined} onChange={(e) => setKey(e.target.value)} /></p>
      {key !== "" && refused !== undefined && <p role="status">{KEY_REFUSALS[refused]}</p>}
      {value !== undefined && <OfferPart offer={value} name={key} adding={adding} word={word} done={(v, declaration) => done({ key, value: v }, declaration)} />}
    </>
  );
}

function ListPart({ offer, name, done, adding, word }: Part<"list">) {
  return <OfferPart offer={offer.item} name={`${name} row`} adding={adding} word={word} done={(item, declaration) => done({ item }, declaration)} />;
}

// Each kind is its own component, so a change of kind (a key that turns its path into a listed one) drops what the other held.
export function OfferPart({ offer, name, done, adding, word }: Part<Offer["kind"]>) {
  const rest = { name, done, adding, ...(word !== undefined && { word }) };
  switch (offer.kind) {
    case "value":
      return <ValuePart key={`${offer.type} ${offer.choices?.join(" ") ?? ""}`} offer={offer} {...rest} />;
    case "secret":
      return <SecretPart offer={offer} {...rest} />;
    case "object":
      return <ObjectPart offer={offer} {...rest} />;
    case "map":
      return <MapPart offer={offer} present={[]} {...rest} />;
    case "list":
      return <ListPart offer={offer} {...rest} />;
  }
}

const TITLES = { object: "Add a setting to", map: "Add a key to", list: "Add a row to" } as const;

/**
 * The control under an object, a map or a list: closed until the person opens it. `name` is what the collection is called. Its
 * boxes start again once the collection has another number of rows, so what was typed for one row is never offered for the next.
 * After an add it stays open, with the focus on its own title.
 */
export function AddControl({ target, name, adding }: { target: AddTarget; name: string; adding: Adding }) {
  const offer = target.offer;
  const title = `${TITLES[offer.kind]} ${name}`;
  const summary = useRef<HTMLElement>(null);
  // Set by an add that was written: the button pressed goes with the old boxes, and the focus goes to the title.
  const added = useRef(false);
  useEffect(() => {
    if (!added.current) return;
    added.current = false;
    summary.current?.focus();
  });
  const done = (value: NewValue, declaration?: Declaration) => {
    if (adding.add(target, value as Entry, declaration)) added.current = true;
  };
  return (
    <details className="add" data-testid="add">
      <summary ref={summary}>{title}</summary>
      <div key={`${offer.kind} ${target.size}`} role="group" aria-label={title}>
        {offer.kind === "map" ? <MapPart offer={offer} present={target.keys} name={name} done={done} adding={adding} /> : <OfferPart offer={offer} name={name} done={done} adding={adding} />}
      </div>
    </details>
  );
}
