// The window of an apply start (ginsys/bronzeward#1514): the controller sends the plan only from `from` until `until`. The page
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

// `from` and `until` are the values of two datetime-local inputs, "2026-12-20T02:00" or empty.
export function windowOf(from: string, until: string): WindowInput {
  if (from === "" && until === "") return { kind: "now" };
  if (from === "" || until === "") return { kind: "problem", text: WINDOW_BOTH };
  const f = new Date(from), u = new Date(until);
  if (Number.isNaN(f.getTime()) || Number.isNaN(u.getTime())) return { kind: "problem", text: WINDOW_NO_TIME };
  if (u.getTime() <= f.getTime()) return { kind: "problem", text: WINDOW_ORDER };
  return { kind: "window", window: { from: f.toISOString(), until: u.toISOString() } };
}

const zoneOf = (d: Date) => new Intl.DateTimeFormat("en-GB", { timeZoneName: "short" }).formatToParts(d).find((p) => p.type === "timeZoneName")?.value ?? "";
const pad = (n: number) => String(n).padStart(2, "0");
const local = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())} ${zoneOf(d)}`;
const utc = (d: Date) => `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())} ${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())} UTC`;
// One instant: 2026-12-20 02:00 CET (2026-12-20 01:00 UTC).
export const instant = (iso: string): string => { const d = new Date(iso); return `${local(d)} (${utc(d)})`; };
// "from … until …", the span a window covers.
export const span = (w: Pick<Window, "from" | "until">): string => `from ${instant(w.from)} until ${instant(w.until)}`;

// A window cannot be changed, and the old plan still sends when its window opens, so the way to change one is stated wherever a
// window is made or read: revoke the approval first (persistence and API §8.1).
export const WINDOW_CHANGE = "A window cannot be changed. To change one that has not opened, revoke the plan's approval first, then make, approve and start a new plan; otherwise this plan still sends when its window opens.";

export const windowReading = (w: PlanWindow): string => {
  switch (w.state) {
    case "before": return `Its window has not opened: Bronzeward sends it only ${span(w)}.`;
    case "open": return `Its window is open: Bronzeward sends it only ${span(w)}.`;
    case "closed": return `Its window closed before it was sent, so it is not sent: ${span(w)}.`;
    default: return `Its window, ${span(w)}, is in a state this page does not know.`;
  }
};
