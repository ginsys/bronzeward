// What the imports list and the import page say is the next step of an import (docs/design/console-pages.md §5.16,
// ginsys/bronzeward#1352): review, continue, take over or abandon. The words are built from `offers`, the same rule that
// decides which buttons the import page's Claim panel draws, so a sentence never names what no button does. Nothing here reads.

import type { components } from "./api/v1";
import type { Bar, BarAction } from "./cluster-state.ts";
import { offers } from "./claim.tsx";

type Ingestion = components["schemas"]["IngestionBody"];
type Facts = Pick<Ingestion, "state" | "mode" | "leaseUntil" | "expiresAt">;

// `done` is true where nothing is left to do; `again` where the import ended and the next step is a new import.
export interface Next { done: boolean; again: boolean; text: string }

export function nextOf(b: Facts, now: number): Next {
  const o = offers(b, now);
  const step = (text: string, again = false): Next => ({ done: false, again, text });
  if (b.state === "released") return { done: true, again: false, text: "It is released into its draft." };
  if (b.state === "paused") {
    return step(o.review ? "Review it, then continue or abandon it." : "Its review time has passed. Continue it, or abandon it.");
  }
  if (b.state === "held" || b.state === "resumed") {
    if (o.verbs.includes("takeover")) return step("Take it over, or abandon it.");
    // A transient run cannot be taken over, so once its lease lapses it is abandoned and imported again.
    if (b.mode === "transient" && now > Date.parse(b.leaseUntil)) return step("Abandon it and import again.");
    if (b.mode === "transient") return step("Its run holds the claim. It can be abandoned now; transient staging cannot be taken over.");
    // A takeover needs the lease to lapse before the claim expires, and a heartbeat never takes the lease past the expiry.
    const window = Date.parse(b.leaseUntil) < Date.parse(b.expiresAt);
    return step(window ? "Its run holds the claim. It can be abandoned now, and taken over once its lease lapses." : "Its run holds the claim. It can be abandoned now.");
  }
  return step("It ended. Import it again.", true);
}

// The list's cell: the sentence, or "Nothing to do".
export const nextCell = (b: Facts, now: number): string => {
  const n = nextOf(b, now);
  return n.done ? "Nothing to do" : n.text;
};

// The import page's bar. The claim's actions (continue, take over, abandon) stay in the Claim panel below it, so the bar has no button
// for them; an import that ended offers the one action that is not a claim's, to import again, at `againTo`.
export function importBar(b: Facts, now: number, againTo: string): Bar {
  const n = nextOf(b, now);
  const action: BarAction | undefined = n.again ? { to: againTo, label: "Import again", needs: [], filled: false } : undefined;
  return { stage: undefined, label: n.done ? "Nothing to do" : "Next step", text: n.text, action };
}
