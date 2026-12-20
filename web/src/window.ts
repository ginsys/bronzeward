// The window of an apply start (ginsys/bronzeward#1514): the controller commits the plan only from `from` until `until`. The page
// takes the two ends from date and time inputs, which give a time of day in this browser's time zone, and says each end in that
// zone and in UTC, so that a person reads what was understood.

import type { components } from "./api/v1";

type PlanWindow = NonNullable<NonNullable<components["schemas"]["PlanBody"]["applyStart"]>["window"]>;

export interface Window { from: string; until: string }
// What the form's two fields mean: apply now (no window), a window, or what is wrong with them.
export type WindowInput = { kind: "now" } | { kind: "window"; window: Window } | { kind: "problem"; text: string };

export const WINDOW_BOTH = "Give both a start and an end, or neither to apply now.";
export const WINDOW_ORDER = "The end must be after the start.";
export const WINDOW_NO_TIME = "That is not a date and time.";
export const WINDOW_GAP = "That time does not exist in your time zone: the clocks move forward over it. Choose another time.";

// The API revision that takes a window on an apply start. A client's minimum is lower, so the field is sent only to a server that
// serves it (client contracts §7 item 1).
export const WINDOW_REVISION = 45;
export const windowRefused = (revision: number) => `This server serves API revision ${revision}; a window on the start of an apply needs revision ${WINDOW_REVISION} or later. Leave both fields empty to start now.`;

// A time of day with no zone is read in this browser's zone, and a time the clocks skip (the hour a spring change leaves out) is
// moved forward by Date without a word. So the parts read back must be the parts typed; a text with a zone of its own is no case.
const LOCAL_TIME = /^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d)(?::\d\d(?:\.\d+)?)?$/;
const exists = (text: string, d: Date): boolean => {
  const m = LOCAL_TIME.exec(text);
  return m === null || (d.getFullYear() === +m[1]! && d.getMonth() + 1 === +m[2]! && d.getDate() === +m[3]! && d.getHours() === +m[4]! && d.getMinutes() === +m[5]!);
};

// `from` and `until` are the values of two datetime-local inputs, "2026-12-20T02:00" or empty.
export function windowOf(from: string, until: string): WindowInput {
  if (from === "" && until === "") return { kind: "now" };
  if (from === "" || until === "") return { kind: "problem", text: WINDOW_BOTH };
  const f = new Date(from), u = new Date(until);
  if (Number.isNaN(f.getTime()) || Number.isNaN(u.getTime())) return { kind: "problem", text: WINDOW_NO_TIME };
  if (!exists(from, f) || !exists(until, u)) return { kind: "problem", text: WINDOW_GAP };
  if (u.getTime() <= f.getTime()) return { kind: "problem", text: WINDOW_ORDER };
  return { kind: "window", window: { from: f.toISOString(), until: u.toISOString() } };
}

// A datetime-local field the person has only partly typed holds no value, so it reads as empty; with both fields so, the fields read as
// "apply now". The browser says it has such input (`validity.badInput`), and a press with any such field is refused before anything is
// approved or started.
export const WINDOW_PARTIAL = "A time is only partly typed. Finish both times, or clear them to apply now.";
export const partlyTyped = (...fields: (Element | RadioNodeList | null | undefined)[]): boolean =>
  fields.some((f) => (f as Partial<HTMLInputElement> | null | undefined)?.validity?.badInput === true);

// What the fields mean for the server this page talks to: a window is refused, before anything is sent, by a server that does not
// serve revision 45 (client contracts §7 item 1). A revision not read yet is no refusal: the shell reads it before any page.
export function windowFor(from: string, until: string, revision: number | undefined): WindowInput {
  const input = windowOf(from, until);
  return input.kind === "window" && revision !== undefined && revision < WINDOW_REVISION ? { kind: "problem", text: windowRefused(revision) } : input;
}

const zoneOf = (d: Date) => new Intl.DateTimeFormat("en-GB", { timeZoneName: "short" }).formatToParts(d).find((p) => p.type === "timeZoneName")?.value ?? "";
const pad = (n: number) => String(n).padStart(2, "0");
// Seconds are shown where the instant has them, with the fraction the server holds (it keeps microseconds, which a Date cannot), so
// that a window set from the command line in seconds or less does not read as an empty one. Zones differ by whole minutes, so the
// seconds are the same in every zone.
const secs = (iso: string, d: Date) => {
  const fraction = /\.(\d+)/.exec(iso)?.[1]?.replace(/0+$/, "") ?? "";
  return d.getUTCSeconds() === 0 && fraction === "" ? "" : `:${pad(d.getUTCSeconds())}${fraction === "" ? "" : `.${fraction}`}`;
};
const local = (d: Date, s: string) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}${s} ${zoneOf(d)}`;
const utc = (d: Date, s: string) => `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())} ${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}${s} UTC`;
// One instant: 2026-12-20 02:00 CET (2026-12-20 01:00 UTC).
export const instant = (iso: string): string => { const d = new Date(iso), s = secs(iso, d); return `${local(d, s)} (${utc(d, s)})`; };
// "from … until …", the span a window covers.
export const span = (w: Pick<Window, "from" | "until">): string => `from ${instant(w.from)} until ${instant(w.until)}`;

// A window cannot be changed, and the old plan is still eligible for commitment when its window opens, so the way to change one is
// stated wherever a window is made or read: revoke the approval first (persistence and API §8.1).
export const WINDOW_CHANGE = "A window cannot be changed. To change one that has not opened, revoke the plan's approval first, then make, approve and start a new plan; otherwise this plan is still eligible for commitment when its window opens.";
// The window bounds the commitment, as the expiry does (persistence and API §17 decision 85): a send begun before the end is not
// stopped by it, and a busy controller can miss the whole window, which leaves the plan not committed.
export const WINDOW_SEND_AFTER = "A send begun just before the end can finish after it, and a busy controller can miss the whole window, which leaves the plan not committed.";

export const windowReading = (w: PlanWindow): string => {
  switch (w.state) {
    case "before": return `Its window has not opened: Bronzeward commits it only ${span(w)}.`;
    case "open": return `Its window is open: Bronzeward commits it only ${span(w)}. ${WINDOW_SEND_AFTER}`;
    case "closed": return `Its window closed before it was committed, so it is not committed: ${span(w)}.`;
    default: return `Its window, ${span(w)}, is in a state this page does not know.`;
  }
};
