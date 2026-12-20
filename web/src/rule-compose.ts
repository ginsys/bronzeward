// What the Write a rule page offers from a release, and the sentence of what the rule records (operator experience
// §5.10). No route serves what a release composes, so it is read as `bronzewardctl rule create` reads it
// (cmd/bronzewardctl/rule_create.go, compose) and matched as the server matches a rule (internal/api/matching.go,
// composedSQL): a machine's assignment revision's profiles, each profile revision's pinned fragments, and the
// assignment's own fragments. A name stands for the release's source of that kind and name; a fragment's only for the
// cluster's own or an adopted shared one, in the layer the assignment selects it in.

import type { components } from "./api/v1";
import { ruleWindowWords } from "./window.ts";

type S = components["schemas"];
type Release = S["ReleaseBody"];
type Source = S["ReleaseSourceBody"];

// What one machine composes. `failed` names what could not be read; the machine then offers no content.
export interface Composed { covered: boolean; composed: string[]; failed: string[] }
// `paths` is every read the composition needs so far; `pending` while one of them has not answered.
export interface Composition { pending: boolean; paths: string[]; of: ReadonlyMap<string, Composed> }
export interface Listing { id: string; pinnedBy: string | undefined; machines: string[] }
// A read's body: undefined while it has not answered, null when it failed.
type Body = (path: string) => unknown;

const LAYERS = ["global", "site", "cluster", "role", "workload", "override"];

export const revisionPath = (id: string) => `/${id.startsWith("prv_") ? "profile" : "fragment"}-revisions/${encodeURIComponent(id)}`;
const unread = (path: string) => `${path} was not read`;

type Assignment = { machine: string; profiles: string[]; fragments: Record<string, string[]> };
type Revision = { name: string; layer?: string; fragments?: string[] };

export function composition(rel: Release, machines: readonly string[], body: Body): Composition {
  const paths = new Set<string>();
  let pending = false;
  const read = <T>(path: string): T | null | undefined => {
    paths.add(path);
    const got = body(path) as T | null | undefined;
    if (got === undefined) pending = true;
    return got;
  };
  const of = new Map<string, Composed>();
  const covered = machines.filter((m) => rel.machines.some((r) => r.machine === m));
  for (const m of machines) of.set(m, { covered: covered.includes(m), composed: [], failed: [] });
  if (covered.length === 0) return { pending, paths: [], of };

  // The assignment revisions say whose they are: one that was not read may be any machine's without one.
  const assignments = new Map<string, Assignment>();
  const lost: string[] = [];
  for (const s of rel.sources) {
    if (s.kind !== "assignment" || s.revision === null) continue;
    const path = `/assignment-revisions/${encodeURIComponent(s.revision)}`;
    const a = read<Assignment>(path);
    if (a === null) lost.push(unread(path));
    else if (a !== undefined) assignments.set(a.machine, a);
  }
  const own = (s: Source) => s.scope === "cluster" || s.adoptionRevision !== null;
  // The revisions of the release's sources of `kind` that `name` (and, for a fragment, `layer`) stands for.
  const standing = (kind: "profile" | "fragment", name: string, layer: string, failed: string[]) => {
    const hits: { id: string; revision: Revision }[] = [];
    const broken: string[] = [];
    let waiting = false;
    for (const s of rel.sources) {
      if (s.kind !== kind || s.revision === null || (kind === "fragment" && !own(s))) continue;
      const path = revisionPath(s.revision);
      const r = read<Revision>(path);
      if (r === null) broken.push(unread(path));
      else if (r === undefined) waiting = true;
      else if (r.name === name && (kind !== "fragment" || r.layer === layer)) hits.push({ id: s.revision, revision: r });
    }
    if (hits.length === 0 && !waiting) failed.push(...(broken.length > 0 ? broken : [`the release names no source of the ${kind} ${name}`]));
    return hits;
  };

  for (const m of covered) {
    const a = assignments.get(m);
    const mine = of.get(m)!;
    if (a === undefined) {
      mine.failed.push(...lost);
      continue;
    }
    const items: string[] = [];
    const failed: string[] = [];
    for (const name of a.profiles) {
      for (const p of standing("profile", name, "", failed)) {
        items.push(p.id);
        for (const pin of p.revision.fragments ?? []) {
          const path = revisionPath(pin);
          const r = read<Revision>(path);
          // A client offers no revision it could not read, a pin still being read included.
          if (r === null) failed.push(unread(path));
          else if (r !== undefined) items.push(pin);
        }
      }
    }
    for (const layer of LAYERS) {
      for (const name of a.fragments[layer] ?? []) items.push(...standing("fragment", name, layer, failed).map((f) => f.id));
    }
    mine.failed = [...new Set(failed)];
    mine.composed = mine.failed.length > 0 ? [] : [...new Set(items)];
  }
  return { pending, paths: [...paths], of };
}

// The revisions offered, each once with the chosen machines that compose it: each profile, followed by the fragments
// it pins, then the rest in the order they were composed.
export function listed(c: Composition, machines: readonly string[], body: Body): Listing[] {
  const by = new Map<string, string[]>();
  for (const m of machines) for (const id of c.of.get(m)?.composed ?? []) by.set(id, [...(by.get(id) ?? []), m]);
  const out: Listing[] = [];
  const done = new Set<string>();
  const row = (id: string, pinnedBy: string | undefined) => {
    if (done.has(id) || !by.has(id)) return;
    done.add(id);
    out.push({ id, pinnedBy, machines: by.get(id)! });
  };
  for (const id of by.keys()) {
    if (!id.startsWith("prv_")) continue;
    row(id, undefined);
    for (const pin of (body(revisionPath(id)) as Revision | null | undefined)?.fragments ?? []) row(pin, id);
  }
  for (const id of by.keys()) row(id, undefined);
  return out;
}

// Whether this release composes only ticked revisions for a machine. It judges this release's content alone.
export function coverageLine(machine: string, of: Composed, ticked: ReadonlySet<string>, named: (id: string) => string): string {
  if (!of.covered) return `${machine}: this release does not cover it.`;
  if (of.failed.length > 0) return `${machine}: no content offered: ${of.failed.join("; ")}.`;
  if (of.composed.length === 0) return `${machine}: this release composes no profile or fragment revision for it.`;
  const missing = of.composed.filter((id) => !ticked.has(id));
  return missing.length === 0 ? `${machine}: this release composes only ticked revisions.` : `${machine}: not ticked: ${missing.map(named).join(", ")}.`;
}

// A server time as its second and the nanoseconds within it: Date.parse alone keeps milliseconds, and the command
// compares what is finer too.
const instant = (at: string): readonly [number, number] => [Date.parse(at.replace(/\.\d+/, "")), Number((/\.(\d+)/.exec(at)?.[1] ?? "").padEnd(9, "0").slice(0, 9))];

// The cluster's releases, newest first by publication time, a tie by identifier, as the command picks the newest.
export function releasesOf(all: readonly Release[], cluster: string): Release[] {
  return all.filter((r) => r.cluster === cluster).sort((a, b) => {
    const [[as, an], [bs, bn]] = [instant(a.publishedAt), instant(b.publishedAt)];
    return bs - as || bn - an || (a.id < b.id ? 1 : a.id > b.id ? -1 : 0);
  });
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const two = (n: number) => String(n).padStart(2, "0");
// 7 Dec 2026 00:12 UTC, as the specification writes a rule's estimated end.
export const utcMinute = (at: Date): string =>
  `${at.getUTCDate()} ${MONTHS[at.getUTCMonth()]} ${at.getUTCFullYear()} ${two(at.getUTCHours())}:${two(at.getUTCMinutes())} UTC`;

// §5.10 step 8. `machines` are hostnames, or null for every worker.
export function ruleSentence(c: { days: number; until: Date; operation: "adopt" | "apply-config"; machines: readonly string[] | null; cluster: string; count: number; window?: { from: string; until: string; timeZone: string } }): string {
  const names = c.machines;
  const who = names === null ? `any worker of ${c.cluster}, one added later included`
    : `${names.length > 1 ? `${names.slice(0, -1).join(", ")} or ${names.at(-1)}` : names.join("")} of ${c.cluster}`;
  const fits = c.operation === "adopt"
    ? "when every profile and fragment revision its release composes for that machine is among those chosen here, a machine for which it composes none included. The adoption changes nothing on the machine, and no rule approves the adoption of a drifted machine."
    : `when its release composes at least one profile or fragment revision for that machine, every one it composes is ${c.count === 1 ? "the revision chosen here" : `among the ${c.count} chosen here`}, and it keeps the machine's applied import. The controller then sends it when its gates allow.`;
  const window = c.window === undefined ? ""
    : ` The controller commits such a plan only inside this window, ${ruleWindowWords(c.window)}; a plan made outside it waits for the next opening, and is never sent when none opens before the plan or this rule expires.`
      + " A send begun just before the end can finish after it. A window cannot be changed: revoke the rule and write another.";
  return `This records a standing approval rule written by you. For ${c.days === 1 ? "1 day" : `${c.days} days`} from when it is recorded (until about ${utcMinute(c.until)}), `
    + `${c.operation === "adopt" ? "a plan to adopt a machine" : "a plan to apply without a reboot"} made for ${who}, by anyone who can make one, is approved as it is made, with no person looking at it, ${fits}`
    + window
    + " The imported configuration and the hostname filled from the machine's name are not part of the list, and a release that drops some of the chosen revisions, or reorders the machine's own fragments, still fits."
    + " No rule approves a plan that already exists, a revert, a reboot, a control plane machine's plan, or the plans of the apply page, \"Adopt these machines\" and bronzewardctl apply."
    + " The rule ends when it expires, when a warden revokes it, or when the server sees that you no longer hold warden or your access is revoked; after a recovery it approves nothing.";
}
