// The window of an apply start (ginsys/bronzeward#1514): the controller commits the plan only from `from` until `until`. The page
// takes the two ends from date and time inputs, which give a time of day in this browser's time zone, and says each end in that
// zone and in UTC, so that a person reads what was understood.

import type { components } from "./api/v1";

type PlanWindow = components["schemas"]["PlanApplyWindow"];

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

// The daily window of a standing rule (ginsys/bronzeward#1528): a time of day each for from and until, on the wall clock of a named time
// zone, every day. The page does no zone arithmetic: the server gives the instants a plan waits for.
export const RULE_WINDOW_REVISION = 46;
export const ruleWindowRefused = (revision: number) => `This server serves API revision ${revision}; a window on a rule needs revision ${RULE_WINDOW_REVISION} or later. Leave the window off to write a rule that sends at once.`;
export const RULE_WINDOW_FROM = "Give the time the window opens, such as 02:00.";
export const RULE_WINDOW_UNTIL = "Give the time the window closes, such as 04:00.";
export const RULE_WINDOW_SAME = "The window opens and closes at the same time. Give two different times; a close before the opening crosses midnight.";
export const RULE_WINDOW_ZONE = "Choose the time zone the two times are read in.";
export type RuleWindow = { from: string; until: string; timeZone: string };
// What the window part of the form means: no window, a window, or what is wrong with it.
export type RuleWindowInput = { kind: "none" } | { kind: "window"; window: RuleWindow } | { kind: "problem"; text: string };

const TIME_OF_DAY = /^([01]\d|2[0-3]):[0-5]\d$/;
// `on` is the form's tick. A time input gives "HH:MM", or "" while it is empty or only partly typed.
export function ruleWindowOf(on: boolean, from: string, until: string, timeZone: string, revision: number | undefined): RuleWindowInput {
  if (!on) return { kind: "none" };
  if (!TIME_OF_DAY.test(from)) return { kind: "problem", text: RULE_WINDOW_FROM };
  if (!TIME_OF_DAY.test(until)) return { kind: "problem", text: RULE_WINDOW_UNTIL };
  if (from === until) return { kind: "problem", text: RULE_WINDOW_SAME };
  if (timeZone.trim() === "") return { kind: "problem", text: RULE_WINDOW_ZONE };
  if (revision !== undefined && revision < RULE_WINDOW_REVISION) return { kind: "problem", text: ruleWindowRefused(revision) };
  return { kind: "window", window: { from, until, timeZone } };
}

// A rule's window said once, as the command says it.
export const ruleWindowWords = (w: RuleWindow): string => `every day from ${w.from} until ${w.until} ${w.timeZone} time${w.until < w.from ? " (ending the next day)" : ""}`;

// A plan a windowed rule approved has no start for a person to give: nobody starts it, and its window is the rule's. What a person can do
// instead is to end the approval or the rule and make a plan no rule approves (the apply page and bronzewardctl apply make one), which
// is approved and started as any other.
export const RULE_PLAN_ELSEWHERE = "Nobody starts a plan a rule approved. To send it another way, revoke its approval or the rule, then make a plan no rule approves (the apply page makes one), then approve it and start it, now or in a window you give when you approve.";
export const RULE_WINDOW_CHANGE = "A rule's window cannot be changed: revoke the rule and write another.";

// Where a plan a windowed rule approved stands against the rule's window, which the server gives as the occurrence open now or the next to open.
export const ruleWindowReading = (w: PlanWindow): string => {
  switch (w.state) {
    case "before": return `The rule's window has not opened: Bronzeward commits it only ${span(w)}, and the window repeats every day. ${RULE_PLAN_ELSEWHERE}`;
    case "open": return `The rule's window is open: Bronzeward commits it only ${span(w)}. A send begun just before the end can finish after it, and a busy controller can miss this occurrence, in which case the plan waits for the next while the plan and the rule last.`;
    case "closed": return `The rule's next window, ${span(w)}, opens too late: this plan or the rule expires first, so it is not committed and will not be. To send it, revoke its approval or the rule, then make a plan no rule approves (the apply page makes one), or write a rule with another window and make a new plan.`;
    default: return `The rule's window, ${span(w)}, is in a state this page does not know.`;
  }
};
