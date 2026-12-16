// @vitest-environment happy-dom
// ginsys/bronzeward#1353, row 5, part 2: the Audit page (design docs/design/console-pages.md §5.22): when, who with their role, what was
// done in words, to what by name, and through which route; no Act and no Request column and no identifier.

import { readdirSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { ReadResult } from "./request.ts";
import { Audit } from "./resources.tsx";
import { when } from "./states.tsx";
import { actWords } from "./titles.ts";
import { ACT_WORDS } from "./words.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ok = (data: unknown): ReadResult<unknown> => ({ kind: "ok", data });
const missing: ReadResult<unknown> = { kind: "refused", status: 404, problem: null };
const at = "2026-11-19T10:00:00Z";
const ACT = "act_k2pq3rstuvwxyz234567abcdef";
const PRN = "idn_k2pq3rstuvwxyz234567abcdea";
const PRN2 = "idn_zzzzzzzzzzzzzzzzzzzzzzzzza";
const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const MCH = "mch_k2pq3rstuvwxyz234567abcdef";
const FRV = "frv_k2pq3rstuvwxyz234567abcdef";
const IDENTIFIER = /\b[a-z]{2,3}_[a-z0-9-]{8,}/;

const item = (over: Record<string, unknown>) => ({
  id: ACT, principal: PRN, principalKind: "human", via: "api", role: "publisher", action: "draft.publish", subjects: [DRF], idempotencyKey: null,
  requestId: "req_k2pq3rstuvwxyz234567abcdef", epoch: "ep_a", at, ...over,
});

let root: Root;
let box: HTMLElement;
let answers: Record<string, ReadResult<unknown>>;
const settle: Reads["settle"] = (res, set, live, held) => {
  if (res.kind !== "ok" && held()) return true;
  if (live()) set(res);
  return false;
};
const reads = (): Reads => ({
  client: { read: async <T,>(path: string) => (path.startsWith("/principals") ? answers["/principals"] : answers[path] ?? answers[path.split("?")[0]!] ?? missing) as ReadResult<T> },
  settle, undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
});
const shown = async () => {
  await act(async () => root.render(h(ReadsProvider, { value: reads() }, h(Audit, {}))));
  await act(async () => void (await new Promise((r) => setTimeout(r, 80))));
};
const rows = () => [...box.querySelectorAll('[aria-label="Acts"] tbody tr')].map((r) => [...r.children].map((c) => c.textContent));
const attributes = () => [...box.querySelectorAll("[title], [aria-label]")].flatMap((e) => [e.getAttribute("title") ?? "", e.getAttribute("aria-label") ?? ""]);

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  answers = {
    "/acts": ok({ items: [
      item({}),
      item({ id: "act_zzzzzzzzzzzzzzzzzzzzzzzzzz", principal: PRN2, principalKind: "service", role: null, via: "tool", action: "token.revoke", subjects: [PRN2] }),
      item({ id: "act_yyyyyyyyyyyyyyyyyyyyyyyyyy", action: "draft.fragment.update", subjects: [DRF, FRV] }),
      item({ id: "act_xxxxxxxxxxxxxxxxxxxxxxxxxx", action: "machine.freeze", subjects: [MCH] }),
      item({ id: "act_wwwwwwwwwwwwwwwwwwwwwwwwww", action: "a.new.action", subjects: [] }),
    ] }),
    "/principals": ok({ items: [{ id: PRN, kind: "human", display: "Ada Lovelace", subject: "s", issuer: "https://idp.example" }] }),
    [`/drafts/${DRF}`]: ok({ id: DRF, title: "Add the office labels" }),
    [`/machines/${MCH}`]: ok({ id: MCH, name: "worker-1" }),
    [`/fragment-revisions/${FRV}`]: ok({ id: FRV, number: 4 }),
  };
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the Audit page", () => {
  test("has the columns When, Who, Did, To and Through, and no Act or Request column", async () => {
    await shown();
    expect([...box.querySelectorAll('[aria-label="Acts"] thead th')].map((c) => c.textContent)).toEqual(["When", "Who", "Did", "To", "Through"]);
  });

  test("says each act in words: who with their role, what was done, to what by name, through which route", async () => {
    await shown();
    const [published, revoked, saved, froze, unknown] = rows();
    expect(published).toEqual([when(at), "Ada Lovelace (publisher)", "Requested publication of a draft", "Add the office labels", "the API"]);
    expect(revoked![2]).toBe("Revoked a service token");
    expect(revoked![4]).toBe("an operator command");
    expect(saved![3]).toContain("revision 4");
    expect(froze![2]).toBe("Froze a machine");
    expect(froze![3]).toBe("worker-1");
    // An action this client has no words for is shown as the server named it, not hidden.
    expect(unknown![2]).toBe("a.new.action");
    expect(unknown![3]).toBe("nothing");
  });

  test("shows no identifier in its text, titles or labels", async () => {
    await shown();
    expect(box.textContent).not.toMatch(IDENTIFIER);
    for (const a of attributes()) expect(a).not.toMatch(IDENTIFIER);
  });

  test("a principal that is the subject of an act is named like the actor, and one not named is a person or service not named", async () => {
    const TARGET = "idn_k2pq3rstuvwxyz234567abcdeq";
    answers["/acts"] = ok({ items: [item({ action: "identity.revoke", subjects: [TARGET] }), item({ id: "act_vvvvvvvvvvvvvvvvvvvvvvvvvv", action: "grant.create", subjects: [PRN2, TARGET] })] });
    answers["/principals"] = ok({ items: [
      { id: PRN, kind: "human", display: "Ada Lovelace", subject: "s", issuer: "https://idp.example" },
      { id: TARGET, kind: "human", display: "Grace Hopper", subject: "t", issuer: "https://idp.example" },
    ] });
    await shown();
    expect(rows()[0]![3]).toBe("Grace Hopper");
    expect(rows()[1]![3]).toBe("a person or service not named, Grace Hopper");
    expect(box.textContent).not.toMatch(IDENTIFIER);
  });

  test("a person or service whose name is not read is a person or service not named", async () => {
    await shown();
    expect(rows()[1]![1]).toBe("a person or service not named (service)");
  });

  test("an empty list says nothing was recorded yet", async () => {
    answers["/acts"] = ok({ items: [] });
    await shown();
    expect(box.textContent).toContain("Nothing recorded yet.");
  });
});

// ginsys/bronzeward#1419: an act keeps the identifiers it named and they no longer resolve once their cluster is deleted. The deletion keeps the
// names of its cluster and its machines, so those read "orchard (deleted)"; any other identifier that no longer resolves is "a deleted record".
describe("the Audit page after a cluster deletion", () => {
  const CL = "cl_k2pq3rstuvwxyz234567abcdef";
  const MCH_GONE = "mch_k2pq3rstuvwxyz234567abcdeg";
  const MCH_NAMELESS = "mch_k2pq3rstuvwxyz234567abcdeh";
  const deletion = { id: "cdl_k2pq3rstuvwxyz234567abcdef", cluster: CL, name: "orchard", machines: [{ id: MCH_GONE, name: "ash" }, { id: MCH_NAMELESS, name: null }] };
  const subjects = (...of: string[]) => ({ items: [item({ action: "cluster.delete", subjects: of })] });

  test("names a deleted cluster and a deleted machine by the name the deletion kept, and any other missing record as a deleted record", async () => {
    answers["/acts"] = ok(subjects(CL, MCH_GONE, DRF));
    answers["/cluster-deletions"] = ok({ items: [deletion] });
    answers[`/drafts/${DRF}`] = missing;
    await shown();
    expect(rows()[0]![3]).toBe("orchard (deleted), ash (deleted), a deleted record");
    expect(box.textContent).not.toMatch(IDENTIFIER);
    for (const a of attributes()) expect(a).not.toMatch(IDENTIFIER);
  });

  test("the deletion itself, named by an act, is the deletion of its cluster and opens its record", async () => {
    const CDL = "cdl_k2pq3rstuvwxyz234567abcdef";
    answers["/acts"] = ok(subjects(CL, CDL));
    answers["/cluster-deletions"] = ok({ items: [deletion] });
    answers[`/cluster-deletions/${CDL}`] = ok({ ...deletion, id: CDL });
    await shown();
    expect(rows()[0]![3]).toBe("orchard (deleted), Deletion of orchard");
    expect([...box.querySelectorAll('[aria-label="Acts"] a')].map((a) => a.getAttribute("href"))).toContain(`/deletions/${CDL}`);
    expect(box.textContent).not.toMatch(IDENTIFIER);
  });

  test("an approval that left with the cluster is a deleted record, and a record whose read failed otherwise is not", async () => {
    const APR = "apr_k2pq3rstuvwxyz234567abcdea";
    answers["/acts"] = ok(subjects(APR, DRF));
    answers["/cluster-deletions"] = ok({ items: [deletion] });
    answers[`/approvals/${APR}`] = missing;
    // A draft whose read failed (here a 503) may be there: it keeps the words it had, and no deletion is read for it.
    answers[`/drafts/${DRF}`] = { kind: "unavailable", status: 503, problem: null };
    await shown();
    expect(rows()[0]![3]).toBe("a deleted record, name unavailable");
    expect(box.textContent).not.toMatch(IDENTIFIER);
  });

  test("a deleted machine the deletion kept no name for is a deleted record", async () => {
    answers["/acts"] = ok(subjects(MCH_NAMELESS));
    answers["/cluster-deletions"] = ok({ items: [deletion] });
    await shown();
    expect(rows()[0]![3]).toBe("a deleted record");
  });

  test("reads the deletions only for a subject that did not resolve, and keeps its own words while none was recorded", async () => {
    answers["/cluster-deletions"] = ok({ items: [] });
    answers["/acts"] = ok(subjects(DRF));
    answers[`/drafts/${DRF}`] = missing;
    await shown();
    expect(rows()[0]![3]).toBe("name unavailable");
    const asked: string[] = [];
    const base = reads();
    const read = base.client.read;
    base.client.read = (async (path: string) => (asked.push(path), read(path))) as typeof read;
    answers["/acts"] = ok({ items: [item({})] });
    answers[`/drafts/${DRF}`] = ok({ id: DRF, title: "Add the office labels" });
    await act(async () => root.render(h(ReadsProvider, { value: { ...base, view: "w" } }, h(Audit, {}))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 80))));
    expect(asked.filter((p) => p.startsWith("/cluster-deletions"))).toEqual([]);
  });
});

// The words of every action the server records. The server's writers are read as text: the route table's `action:` fields and the
// token commands' `recordToolAct` calls, with the removal routes that build `draft.<kind>.remove`. A new action with no words, or words for
// an action no writer records, fails here. What this cannot see: an action built any other way than those three.
const repository = resolve(process.cwd(), "..");
const source = (dir: string) =>
  readdirSync(join(repository, dir)).filter((f) => f.endsWith(".go") && !f.endsWith("_test.go")).map((f) => readFileSync(join(repository, dir, f), "utf8")).join("\n");
const recordedActions = (): string[] => {
  const api = source("internal/api");
  const auth = source("internal/auth");
  const literal = [...api.matchAll(/action:\s*"([a-z0-9.-]+)"/g)].map((m) => m[1]!);
  const removals = [...api.matchAll(/removal\("([a-z]+)",/g)].map((m) => `draft.${m[1]}.remove`);
  // The token commands pass their action to a helper that passes it on, so the literals of these two families are read as they stand.
  const tool = [...auth.matchAll(/"((?:token|grant)\.[a-z0-9-]+)"/g)].map((m) => m[1]!);
  return [...new Set([...literal, ...removals, ...tool])].filter((a) => a !== "draft.").sort();
};

describe("the words of the server's actions", () => {
  test("the control: the scan finds the actions it is meant to find", () => {
    const found = recordedActions();
    expect(found.length).toBeGreaterThan(40);
    for (const a of ["plan.approve", "draft.fragment.remove", "token.revoke", "grant.create"]) expect(found, a).toContain(a);
  });

  test("every recorded action has words, and every word is for a recorded action", () => {
    const found = recordedActions();
    expect(found.filter((a) => !(a in ACT_WORDS))).toEqual([]);
    expect(Object.keys(ACT_WORDS).filter((a) => !found.includes(a))).toEqual([]);
  });

  test("an action with no words is the server's own word, and a hostile one is not shown", () => {
    expect(actWords("plan.approve")).toBe("Approved a plan");
    // An act is the record of a request, also one the server refuses: a write is worded as submitted or requested, never as done.
    expect(actWords("draft.fragment.update")).toBe("Submitted a fragment to a draft");
    expect(actWords("recovery.mark")).toBe("Marked a recovery scope");
    expect(actWords("ingestion.mark")).toBe("Submitted marks for protected values to an import");
    // The routes that answer 202 queue work that may fail later, so their acts are requests; a route that commits its change with its act is done.
    for (const queued of ["draft.publish", "ingestion.start", "ingestion.continue", "ingestion.takeover", "ingestion.mark"]) expect(actWords(queued), queued).toMatch(/^(Requested|Submitted)/);
    for (const done of ["draft.profile.update", "draft.assignment.update", "draft.adoption.update", "ingestion.abandon", "plan.approve"]) expect(actWords(done), done).not.toMatch(/^(Requested|Submitted)/);
    expect(actWords("a.new.action")).toBe("a.new.action");
    expect(actWords("bad‮action")).toBe("(not shown)");
  });
});
