// A result or error record of an operation as named fields, never as JSON (docs/design/console-pages.md §5.15): each key is
// said as words ("appliedRelease" is "Applied release"), a nested record's keys follow its parent's, and each value is said as the
// page says it everywhere else: an identifier by the name of the thing, a time as a date, any other text only when it is safe text.
// The record is the server's, so its keys are not known to this client: the walk is general and bounded.

import { Fragment, type ReactNode } from "react";
import { viewOf } from "./list.tsx";
import { Who } from "./principals.tsx";
import { principalId } from "./principals.ts";
import { safeText } from "./safe.ts";
import { when } from "./states.tsx";
import { Named } from "./titles.tsx";
import { FIELD_NOT_NAMED, NOT_SHOWN, THING_NOT_NAMED } from "./words.ts";

export const MOST_FIELDS = 40;
const MOST_DEPTH = 3;
// An identifier is a two or three letter prefix, an underscore and exactly 26 characters of the base32 alphabet (a-z, 2-7), in any case, that
// is not part of a longer word: a letter or digit right before it or right after it makes it part of another word, while an underscore, a
// space, a dash, a dot, a slash, a quote or a bracket on either side is a delimiter and stays. The shapes are pinned by record-fields.test.ts.
const IDENTIFIER = /^[a-z]{2,3}_[a-z2-7]{26}$/i;
const EMBEDDED = /(?<![a-z0-9])[a-z]{2,3}_[a-z2-7]{26}(?![a-z0-9])/gi;
const TIME = /^\d{4}-\d\d-\d\dT\d\d:\d\d/;

const MOST_KEY = 60;
const MOST_ITEMS = 10;
const LOOKS_LIKE_ONE = /[a-z]{2,3}_[a-z0-9-]{8,}/i;
// A key is the server's too: one that is not safe text, is long, or is or holds an identifier is "a field", never itself.
// A value's text with each identifier in it replaced by words and the rest of the text kept (design console-pages §5.15). The expression is
// pinned by a table of value shapes (record-fields.test.ts).
export const withoutIdentifiers = (text: string): string => text.replace(EMBEDDED, THING_NOT_NAMED);

const words = (key: string) =>
  safeText(key) === undefined || key.length > MOST_KEY || LOOKS_LIKE_ONE.test(key) ? FIELD_NOT_NAMED : key.replace(/([a-z0-9])([A-Z])/g, "$1 $2").replace(/[-_]+/g, " ").trim().toLowerCase();
const said = (path: string[]) => {
  const text = path.map(words).join(" ");
  return text.charAt(0).toUpperCase() + text.slice(1);
};

function scalar(v: string | number | boolean | null): ReactNode {
  if (v === null) return "none";
  if (typeof v === "boolean") return v ? "yes" : "no";
  if (typeof v === "number") return String(v);
  if (principalId(v)) return <Who id={v} />;
  if (IDENTIFIER.test(v)) return viewOf(v) === undefined ? THING_NOT_NAMED : <Named id={v} />;
  if (TIME.test(v) && !Number.isNaN(Date.parse(v))) return when(v);
  const text = safeText(v);
  return text === undefined ? NOT_SHOWN : withoutIdentifiers(text);
}

type Row = [string, ReactNode];

function rowsOf(v: unknown, path: string[], depth: number, out: Row[]): void {
  if (out.length > MOST_FIELDS) return;
  if (v === null || typeof v === "string" || typeof v === "number" || typeof v === "boolean") {
    out.push([said(path), scalar(v)]);
  } else if (Array.isArray(v)) {
    if (depth >= MOST_DEPTH) out.push([said(path), NOT_SHOWN]);
    else if (v.every((x) => x === null || typeof x === "string" || typeof x === "number" || typeof x === "boolean")) {
      // The first few, then how many more: the list is the server's, and its length is not bounded.
      const shown = v.slice(0, MOST_ITEMS);
      out.push([said(path), v.length === 0 ? "none" : <>{shown.map((x, i) => <Fragment key={i}>{i > 0 && ", "}{scalar(x)}</Fragment>)}{v.length > MOST_ITEMS && `, and ${v.length - MOST_ITEMS} more`}</>]);
    } else {
      v.slice(0, MOST_ITEMS).forEach((x, i) => rowsOf(x, [...path, String(i + 1)], depth + 1, out));
      if (v.length > MOST_ITEMS) out.push([said([...path, "more"]), `and ${v.length - MOST_ITEMS} more not shown`]);
    }
  } else if (typeof v === "object" && depth < MOST_DEPTH) {
    for (const [k, x] of Object.entries(v)) rowsOf(x, [...path, k], depth + 1, out);
  } else out.push([said(path), NOT_SHOWN]);
}

export function RecordFields({ v }: { v: unknown }) {
  const rows: Row[] = [];
  if (typeof v === "object" && v !== null && !Array.isArray(v)) for (const [k, x] of Object.entries(v)) rowsOf(x, [k], 1, rows);
  else rowsOf(v, ["Value"], 1, rows);
  if (rows.length === 0) return <>none</>;
  return (
    <dl className="record">
      {rows.slice(0, MOST_FIELDS).map(([k, x], i) => <Fragment key={i}><dt>{k}</dt><dd>{x}</dd></Fragment>)}
      {rows.length > MOST_FIELDS && <><dt>More</dt><dd>and more fields not shown</dd></>}
    </dl>
  );
}
