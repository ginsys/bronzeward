// The fields of a new document that are not one plain value (ginsys/bronzeward#1359; docs/spec/configuration-editing.md §4 item 11):
// a first list row, a secret's reference, an object's one setting, a map's first key. They are the controls of the add control
// (config-add.tsx), but with no press of their own: each reports what it holds at every change, and the page reads it at its one
// press, so what is in the field when the person presses is what is written. A field that holds something that cannot be written
// reports why, and a field with nothing in it reports nothing. A typed value is protected input: it is in no id, title or placeholder.

import { useEffect, useId, useMemo, useRef, useState } from "react";
import { keyRefusal, type NewValue, UNWRITABLE } from "./config-edit.ts";
import { KEY_REFUSALS } from "./config-add.tsx";
import { type Adding, ReferenceControl, SHARED_NO_SECRET } from "./config-fields.tsx";
import type { Offer } from "./config-tree.ts";
import type { Declaration } from "./declaration.tsx";
import { NO_ASSIST } from "./forms.tsx";

/**
 * What a field holds: nothing, something that cannot be written (`problem`, with `setting` the name of the setting of an object that holds it,
 * the innermost one), or the value to write with its declaration.
 */
export type Live = undefined | { readonly problem: string; readonly setting?: string | undefined } | { readonly value: NewValue; readonly declaration?: Declaration | undefined };
type Report = (state: Live) => void;
type Props<O extends Offer["kind"]> = { readonly offer: Extract<Offer, { kind: O }>; readonly name: string; readonly adding: Adding; readonly report: Report };

export const NOT_WHOLE = "takes a whole number.";
export const SEPARATOR = "holds a line or paragraph separator, which the server reads as a line break.";
export const NOT_A_CHOICE = "is not one of the values it takes.";

// Reports the state when it changes, through the latest callback, so a parent that makes a new function at each render does not loop.
function useReport(state: Live, report: Report) {
  const latest = useRef(report);
  latest.current = report;
  useEffect(() => latest.current(state), [state]);
}

function ValueLive({ offer, adding, report }: Props<"value">) {
  const id = useId();
  const [typed, setTyped] = useState("");
  const choices = offer.choices ?? (offer.type === "boolean" ? [true, false] : undefined);
  // What the state depends on, by value: an offer made again with the same type and choices must not make a new state.
  const shape = `${offer.type} ${choices?.join("\0") ?? ""}`;
  const state = useMemo((): Live => {
    if (typed === "") return undefined;
    if (choices !== undefined) {
      const chosen = choices.find((c) => String(c) === typed);
      return chosen === undefined ? { problem: NOT_A_CHOICE } : { value: { scalar: chosen } };
    }
    if (offer.type === "integer") return UNWRITABLE.test(typed) ? { problem: SEPARATOR } : /^-?\d+$/.test(typed) && Number.isSafeInteger(Number(typed)) ? { value: { scalar: Number(typed) } } : { problem: NOT_WHOLE };
    if (UNWRITABLE.test(typed)) return { problem: SEPARATOR };
    return { value: { scalar: typed } };
  }, [typed, shape]);
  useReport(state, report);
  const common = { id: `${id}-v`, disabled: adding.disabled, value: typed, onChange: (e: { target: { value: string } }) => setTyped(e.target.value), "aria-invalid": (state !== undefined && "problem" in state) || undefined };
  return (
    <p>
      <label htmlFor={`${id}-v`}>Value</label>{" "}
      {choices !== undefined ? (
        <select {...common}>
          <option value="">Choose a value</option>
          {choices.map((c) => <option key={String(c)} value={String(c)}>{String(c)}</option>)}
        </select>
      ) : (
        <input {...common} type="text" {...(offer.type === "integer" && { inputMode: "numeric" as const })} {...NO_ASSIST} />
      )}
    </p>
  );
}

function SecretLive({ offer, name, adding, report }: Props<"secret">) {
  if (adding.secrets.shared) return <p className="help">{SHARED_NO_SECRET}</p>;
  return (
    <ReferenceControl name={name} type={offer.type} declared={adding.secrets.declared} disabled={adding.disabled} onUse={() => {}}
      live={(r) => report(r === undefined ? undefined : "problem" in r ? r : { value: { reference: r.reference }, declaration: r.declaration })} />
  );
}

// One setting of an object, picked by name; its value is the child's.
function ObjectLive({ offer, adding, report }: Props<"object">) {
  const id = useId();
  const [picked, pick] = useState("");
  const [child, setChild] = useState<Live>();
  const setting = offer.settings.find((s) => s.name === picked);
  const state = useMemo((): Live => (setting === undefined || child === undefined ? undefined : "problem" in child ? { problem: child.problem, setting: child.setting ?? setting.name } : { value: { key: setting.name, value: child.value }, declaration: child.declaration }), [setting, child]);
  useReport(state, report);
  return (
    <>
      <p>
        <label htmlFor={`${id}-s`}>Setting</label>{" "}
        <select id={`${id}-s`} value={setting === undefined ? "" : picked} disabled={adding.disabled} aria-describedby={setting?.help === undefined ? undefined : `${id}-h`} onChange={(e) => { setChild(undefined); pick(e.target.value); }}>
          <option value="">Choose a setting</option>
          {offer.settings.map((s) => <option key={s.name} value={s.name}>{s.name}</option>)}
        </select>
      </p>
      {setting !== undefined && (
        <div key={setting.name}>
          {setting.help !== undefined && <p className="help" id={`${id}-h`}>{setting.help}</p>}
          <LiveOffer offer={setting.offer} name={setting.name} adding={adding} report={setChild} />
        </div>
      )}
    </>
  );
}

// A key first: nothing for its value shows until the key is one that can be written.
function MapLive({ offer, adding, report }: Props<"map">) {
  const id = useId();
  const [key, setKey] = useState("");
  const [child, setChild] = useState<Live>();
  const refused = keyRefusal(key, []);
  // `entry` makes a new offer at each call: asked once per key, or the value below reports a new state at every render, and that renders
  // this part again without end.
  const value = useMemo(() => (refused === undefined ? offer.entry(key) : undefined), [offer, key, refused]);
  const state = useMemo((): Live => {
    if (key === "") return undefined;
    if (refused !== undefined) return { problem: KEY_REFUSALS[refused] };
    // A key the form has no value control for holds nothing: the value typed under the key before is gone from the page, and is not written.
    if (value === undefined) return undefined;
    return child === undefined ? undefined : "problem" in child ? child : { value: { key, value: child.value }, declaration: child.declaration };
  }, [key, refused, child, value]);
  useReport(state, report);
  return (
    <>
      <p><label htmlFor={`${id}-k`}>Key</label> <input id={`${id}-k`} type="text" {...NO_ASSIST} value={key} disabled={adding.disabled} aria-invalid={(key !== "" && refused !== undefined) || undefined} onChange={(e) => setKey(e.target.value)} /></p>
      {key !== "" && refused !== undefined && <p role="status">{KEY_REFUSALS[refused]}</p>}
      {value !== undefined && <LiveOffer key={`${value.kind}`} offer={value} name={key} adding={adding} report={setChild} />}
    </>
  );
}

function ListLive({ offer, name, adding, report }: Props<"list">) {
  const [child, setChild] = useState<Live>();
  const state = useMemo((): Live => (child === undefined || "problem" in child ? child : { value: { item: child.value }, declaration: child.declaration }), [child]);
  useReport(state, report);
  return <LiveOffer offer={offer.item} name={`${name} row`} adding={adding} report={setChild} />;
}

/** The control of an offer that reports what it holds, as the add control's does with its press (config-add.tsx). */
export function LiveOffer({ offer, name, adding, report }: { offer: Offer; name: string; adding: Adding; report: Report }) {
  const rest = { name, adding, report };
  switch (offer.kind) {
    case "value":
      return <ValueLive key={`${offer.type} ${offer.choices?.join(" ") ?? ""}`} offer={offer} {...rest} />;
    case "secret":
      return <SecretLive offer={offer} {...rest} />;
    case "object":
      return <ObjectLive offer={offer} {...rest} />;
    case "map":
      return <MapLive offer={offer} {...rest} />;
    case "list":
      return <ListLive offer={offer} {...rest} />;
  }
}
