import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { Handover } from "./handover.tsx";
import { actFor, DRAFT, type Followed, handOver, HANDOVER_SENTENCE, type Io, type Line, LINES, MISSING, missingRoles, NO_ETAG } from "./handover.ts";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { Position } from "./nextstep.tsx";
import { ShellContext } from "./shell.tsx";
import { Write, type WriteSpec, Writes } from "./write.ts";

const REL = `rel_${"r".repeat(26)}`;
const A = `mch_${"a".repeat(26)}`;
const B = `mch_${"b".repeat(26)}`;

// What the server holds for one machine; the position is derived from it as the server decides it.
// `ruled`: a standing rule covers the machine's adopt plans (persistence and API §10.3.3).
interface M { applied: boolean; desired: boolean; plan: "none" | "proposed" | "approved"; drift?: boolean; unresolved?: boolean; refusePlan?: boolean; holdsAfterApproval?: number; ruled?: boolean }

// A server for the handover: the draft, the machines and what each write does to them. `log` is every write sent.
// `entries` is what the draft holds besides the machines' imports (default: an assignment entry for every machine, so a press has
// none to add); `heads` the machines that hold an assignment head, served on the second page of `GET /assignments`;
// `noHeads` makes that read fail; `noAnswerETag` leaves the ETag out of an assignment's answer.
function world(draft: { state: string; running?: boolean; etag?: string; followed?: Followed; entries?: { kind: string; machine: string }[]; heads?: string[]; noHeads?: boolean; noAnswerETag?: boolean }, machines: Record<string, M>) {
  const log: string[] = [];
  // The If-Match each publication carried, and each operation followed to its end.
  const ifMatches: (string | undefined)[] = [];
  const puts: { machine: string; ifMatch: string | undefined; body: unknown }[] = [];
  const follows: string[] = [];
  // A publication takes effect once: the draft is published and each machine's Desired is the release.
  const publishNow = () => {
    draft.state = "published";
    for (const m of Object.values(machines)) m.desired = true;
  };
  let waits = 0;
  const waitsAfter: Record<string, number> = {};
  const step = (m: M): Position["step"] =>
    m.unresolved === true ? "operation-unresolved"
      : m.plan === "approved" ? "awaiting-dispatch"
        : m.plan === "proposed" ? "awaiting-approval"
          : m.drift === true ? "drift-open"
            : m.desired && !m.applied ? "needs-plan"
              : !m.desired && !m.applied ? "not-handed-over" : "no-step";
  const position = (id: string): Position => {
    const m = machines[id]!;
    return {
      machine: { id, applied: m.applied ? { release: REL } : null, desired: m.desired ? REL : null, openDrift: m.drift === true ? {} : null },
      plan: m.plan === "none" ? null : { id: `pln_${id}`, state: m.plan, operation: "adopt", release: REL, approvalCurrent: m.plan === "approved" },
      step: step(m),
    } as unknown as Position;
  };
  const wrote = (spec: WriteSpec, outcome: Write["outcome"]) => Object.assign(new Write(spec), { outcome });
  const done = (data: unknown) => ({ kind: "done" as const, status: 201, data, replayed: false });
  const refused = (status: number) => ({ kind: "refused" as const, status, problem: null, replayed: false });
  const lines: Record<string, Line> = {};
  const plans: { machine: string; operation: string; releaseId: string }[] = [];
  const io: Io = {
    read: <T,>(path: string) => {
      const machine = /^\/machines\/(mch_\w+)\/position$/.exec(path)?.[1];
      if (machine !== undefined) return Promise.resolve({ kind: "ok", data: position(machine) } as never);
      if (path.startsWith("/assignments")) {
        if (draft.noHeads === true) return Promise.resolve(undefined as T);
        const items = path.includes("cursor=c2") ? (draft.heads ?? []).map((machine) => ({ id: `asg_${machine}`, machine })) : [];
        return Promise.resolve({ kind: "ok", data: path.includes("cursor=c2") ? { items } : { items, next: "c2" } } as never);
      }
      if (path.startsWith("/drafts/")) {
        const entries = draft.entries ?? Object.keys(machines).map((machine) => ({ kind: "assignment", machine, revision: "asr_1" }));
        return Promise.resolve({ kind: "ok", data: { ...draft, entries }, etag: draft.etag ?? '"1"' } as never);
      }
      return Promise.resolve(undefined as T);
    },
    follow: (op) => {
      follows.push(op);
      // A running publication ends when it is followed to its end.
      if (draft.running === true) {
        draft.running = false;
        publishNow();
      }
      return Promise.resolve(draft.followed ?? { kind: "released" });
    },
    send: (spec) => {
      log.push(`${spec.method} ${spec.path}`);
      const put = /^\/drafts\/drf_1\/assignments\/(mch_\w+)$/.exec(spec.path);
      if (put !== null) {
        puts.push({ machine: put[1]!, ifMatch: spec.ifMatch, body: spec.body });
        if (spec.ifMatch !== (draft.etag ?? '"1"')) return Promise.resolve(wrote(spec, refused(412)));
        draft.etag = `"${Number((draft.etag ?? '"1"').replaceAll('"', "")) + 1}"`;
        draft.entries = [...(draft.entries ?? []), { kind: "assignment", machine: put[1]! }];
        return Promise.resolve(wrote(spec, { ...done({ draft: "drf_1" }), status: 200, ...(draft.noAnswerETag !== true && { etag: draft.etag }) }));
      }
      if (spec.path.endsWith("/publications")) {
        ifMatches.push(spec.ifMatch);
        // The server's draft is at its own ETag: a publication that does not carry it is refused (412).
        if (draft.state !== "open" || spec.ifMatch !== (draft.etag ?? '"1"')) return Promise.resolve(wrote(spec, refused(412)));
        // A publication already running for this draft revision is answered with its operation, not a second one.
        if (draft.running !== true) publishNow();
        return Promise.resolve(wrote(spec, done({ id: "op_1" })));
      }
      if (spec.path === "/plans") {
        const body = spec.body as { machine: string; operation: string; releaseId: string; skipStandingRules?: boolean };
        // The button only ever hands over: an adopt plan for the machine's Desired release.
        if (body.operation !== "adopt" || body.releaseId !== REL) throw new Error(`unexpected plan ${JSON.stringify(body)}`);
        plans.push(body);
        const id = body.machine;
        const m = machines[id]!;
        if (m.refusePlan === true) return Promise.resolve(wrote(spec, refused(409)));
        if (m.holdsAfterApproval !== -1) m.plan = m.ruled === true && body.skipStandingRules !== true ? "approved" : "proposed";
        return Promise.resolve(wrote(spec, done({ id: `pln_${id}` })));
      }
      const id = /^\/plans\/pln_(mch_\w+)\/approvals$/.exec(spec.path)![1]!;
      machines[id]!.plan = "approved";
      waitsAfter[id] = waits;
      return Promise.resolve(wrote(spec, done({ id: "apr_1" })));
    },
    wait: () => {
      waits++;
      // The controller records the handover of an approved plan after its wait.
      for (const [id, m] of Object.entries(machines)) if (m.plan === "approved" && m.holdsAfterApproval !== Infinity && waits - (waitsAfter[id] ?? 0) >= (m.holdsAfterApproval ?? 1)) Object.assign(m, { applied: true, plan: "none" });
      return Promise.resolve();
    },
    say: (key, line) => void (lines[key] = line),
    live: () => true,
  };
  return { io, log, lines, machines, plans, ifMatches, follows, puts };
}
const fresh = (): M => ({ applied: false, desired: false, plan: "none" });
// The draft's ETag as the page shows it.
const SHOWN = '"1"';
const text = (l: Line | undefined) => `${l?.state}: ${l?.text}`;

describe("the press adds the empty assignment a connected machine lacks (ginsys/bronzeward#1068)", () => {
  test("a machine with no assignment gets one that selects nothing, before the publication, each write under the ETag the one before answered", async () => {
    const w = world({ state: "open", entries: [] }, { [A]: fresh(), [B]: fresh() });
    await handOver("drf_1", [A, B], w.io, SHOWN);
    expect(w.puts).toEqual([
      { machine: A, ifMatch: '"1"', body: { profiles: [], fragments: {} } },
      { machine: B, ifMatch: '"2"', body: { profiles: [], fragments: {} } },
    ]);
    expect(w.log.slice(0, 3)).toEqual([`PUT /drafts/drf_1/assignments/${A}`, `PUT /drafts/drf_1/assignments/${B}`, "POST /drafts/drf_1/publications"]);
    expect(w.ifMatches).toEqual(['"3"']);
    expect(text(w.lines[A])).toBe(`done: ${LINES.managed}`);
  });

  test("a machine the draft already holds an assignment for, or that holds a head on a later page of the list, is left as it is", async () => {
    const w = world({ state: "open", entries: [{ kind: "assignment", machine: A }], heads: [B] }, { [A]: fresh(), [B]: fresh() });
    await handOver("drf_1", [A, B], w.io, SHOWN);
    expect(w.puts).toEqual([]);
    expect(w.ifMatches).toEqual([SHOWN]);
  });

  test("a press with only the one machine missing writes only that one", async () => {
    const w = world({ state: "open", entries: [{ kind: "assignment", machine: A }] }, { [A]: fresh(), [B]: fresh() });
    await handOver("drf_1", [A, B], w.io, SHOWN);
    expect(w.puts.map((x) => x.machine)).toEqual([B]);
  });

  test("an entry or a head the press cannot read stops it before any write, in words", async () => {
    for (const bad of [{ entries: [{ machine: A }] }, { entries: [{ kind: "assignment" }] }, { entries: [{ kind: "import-base", machine: A }, { kind: "assignment" }] }]) {
      const w = world({ state: "open", ...bad } as never, { [A]: fresh(), [B]: fresh() });
      await handOver("drf_1", [A, B], w.io, SHOWN);
      expect(w.log, JSON.stringify(bad)).toEqual([]);
      expect(text(w.lines[DRAFT]), JSON.stringify(bad)).toBe(`stopped: ${LINES.noAssignmentRead}`);
    }
    const w = world({ state: "open", entries: [], heads: [undefined as never] }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.log).toEqual([]);
    expect(text(w.lines[DRAFT])).toBe(`stopped: ${LINES.noAssignmentRead}`);
  });

  test("an import entry of the draft is no reason to stop: the press still writes the assignment it lacks", async () => {
    const w = world({ state: "open", entries: [{ kind: "import-base", machine: A }] }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.log.filter((l) => l.startsWith("PUT")).length).toBe(1);
  });

  test("assignments that cannot be read stop the press before any write, in words", async () => {
    const w = world({ state: "open", entries: [], noHeads: true }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.log).toEqual([]);
    expect(text(w.lines[DRAFT])).toBe(`stopped: ${LINES.noAssignmentRead}`);
  });

  test("a draft that changed under the page refuses the first write: the press stops there, publishes nothing and plans nothing", async () => {
    const w = world({ state: "open", entries: [], etag: '"7"' }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.log).toEqual([`PUT /drafts/drf_1/assignments/${A}`]);
    expect(w.lines[DRAFT]?.state).toBe("stopped");
    expect(w.lines[DRAFT]?.write).toBeDefined();
  });

  test("an assignment's answer with no ETag stops the press: nothing more is written, nothing is published, and the line says to read the draft again", async () => {
    const w = world({ state: "open", entries: [], noAnswerETag: true }, { [A]: fresh(), [B]: fresh() });
    await handOver("drf_1", [A, B], w.io, SHOWN);
    expect(w.log).toEqual([`PUT /drafts/drf_1/assignments/${A}`]);
    expect(text(w.lines[DRAFT])).toBe(`stopped: ${LINES.noAnswerETag}`);
  });

  test("a draft already published gets no assignment write: a second press only reads and continues", async () => {
    const w = world({ state: "published", entries: [] }, { [A]: { ...fresh(), desired: true } });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.puts).toEqual([]);
  });

  test("a press that holds no ETag sends nothing, assignments included", async () => {
    const w = world({ state: "open", entries: [] }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, undefined);
    expect(w.log).toEqual([]);
    expect(text(w.lines[DRAFT])).toBe(`stopped: ${NO_ETAG}`);
  });
});

describe("the handover button (ginsys/bronzeward#1066): one press, every act the existing route, once", () => {
  test("all roles, a fresh draft of two machines: one publish, one plan and one approval each, nothing else, and both end managed", async () => {
    const w = world({ state: "open" }, { [A]: fresh(), [B]: fresh() });
    await handOver("drf_1", [A, B], w.io, SHOWN);
    expect([...w.log].sort()).toEqual([
      "POST /drafts/drf_1/publications", "POST /plans", "POST /plans", `POST /plans/pln_${A}/approvals`, `POST /plans/pln_${B}/approvals`,
    ].sort());
    expect(w.log[0]).toBe("POST /drafts/drf_1/publications");
    expect(text(w.lines[DRAFT])).toBe(`done: ${LINES.published}`);
    expect(text(w.lines[A])).toBe(`done: ${LINES.managed}`);
    expect(text(w.lines[B])).toBe(`done: ${LINES.managed}`);
    // Only adopt plans for the Desired release are made: the button never applies (the mock refuses any other plan).
    expect(w.plans.map((p) => p.machine).sort()).toEqual([A, B]);
    expect(w.plans.every((p) => p.operation === "adopt" && p.releaseId === REL)).toBe(true);
    expect(LINES.managed).toContain("nothing was sent to it");
  });

  test("a plan a standing rule covers is made to wait for the person, who approves it in the same press", async () => {
    const w = world({ state: "published" }, { [A]: { ...fresh(), desired: true, ruled: true } });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.plans).toEqual([expect.objectContaining({ skipStandingRules: true })]);
    expect(w.log).toEqual(["POST /plans", `POST /plans/pln_${A}/approvals`]);
    expect(text(w.lines[A])).toBe(`done: ${LINES.managed}`);
  });

  test("a publication already running for the draft is followed through the operation the server answers, and the machines then go on", async () => {
    const w = world({ state: "open", running: true }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, SHOWN);
    // One request, answered with the running operation: no second publication exists, and the press waits for that one.
    expect(w.log.filter((l) => l.endsWith("/publications"))).toHaveLength(1);
    expect(text(w.lines[DRAFT])).toBe(`done: ${LINES.published}`);
    expect(text(w.lines[A])).toBe(`done: ${LINES.managed}`);
  });

  test("a second press after the page closed halfway: A's plan waits for approval, B is managed, so exactly one approval is sent", async () => {
    const w = world({ state: "published" }, { [A]: { ...fresh(), desired: true, plan: "proposed" }, [B]: { ...fresh(), desired: true, applied: true } });
    await handOver("drf_1", [A, B], w.io, SHOWN);
    expect(w.log).toEqual([`POST /plans/pln_${A}/approvals`]);
    expect(text(w.lines[DRAFT])).toBe("done: Already published.");
    expect(text(w.lines[A])).toBe(`done: ${LINES.managed}`);
    expect(text(w.lines[B])).toBe(`done: ${LINES.already}`);
  });

  test("a machine whose plan is refused stops alone with its write shown; the other ends managed; pressing again acts on the failed one only", async () => {
    const w = world({ state: "open" }, { [A]: fresh(), [B]: { ...fresh(), refusePlan: true } });
    await handOver("drf_1", [A, B], w.io, SHOWN);
    expect(w.lines[B]?.state).toBe("stopped");
    expect(w.lines[B]?.write?.outcome).toMatchObject({ kind: "refused", status: 409 });
    expect(text(w.lines[A])).toBe(`done: ${LINES.managed}`);
    w.log.length = 0;
    delete w.machines[B]!.refusePlan;
    await handOver("drf_1", [A, B], w.io, SHOWN);
    expect(w.log).toEqual(["POST /plans", `POST /plans/pln_${B}/approvals`]);
    expect(text(w.lines[A])).toBe(`done: ${LINES.already}`);
    expect(text(w.lines[B])).toBe(`done: ${LINES.managed}`);
  });

  test("a machine with an Applied configuration and an open drift record gets no write and keeps its separate steps", async () => {
    const w = world({ state: "open" }, { [A]: fresh(), [B]: { ...fresh(), applied: true, desired: true, drift: true } });
    await handOver("drf_1", [A, B], w.io, SHOWN);
    expect(w.log.filter((l) => l.includes(B))).toEqual([]);
    expect(w.log.filter((l) => l === "POST /plans")).toHaveLength(1);
    expect(text(w.lines[B])).toBe(`left: ${LINES.applied}`);
    expect(text(w.lines[A])).toBe(`done: ${LINES.managed}`);
  });

  test("the same act never repeats in one press: a created plan the position does not show stops the machine", async () => {
    const w = world({ state: "published" }, { [A]: { ...fresh(), desired: true, holdsAfterApproval: -1 } });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.log).toEqual(["POST /plans"]);
    expect(text(w.lines[A])).toBe(`stopped: ${LINES.repeated}`);
  });

  test("an approved plan the controller has not recorded is waited for, then left to a later press with the words for it", async () => {
    const w = world({ state: "published" }, { [A]: { ...fresh(), desired: true, plan: "approved", holdsAfterApproval: Infinity } });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.log).toEqual([]);
    expect(text(w.lines[A])).toBe(`waiting: ${LINES.slow}`);
    // The line while it waits says the person need not stay.
    expect(LINES.waiting).toContain("you can leave this page");
  });

  test("an unresolved operation stops its machine in words", async () => {
    const w = world({ state: "published" }, { [A]: { ...fresh(), desired: true, plan: "none", unresolved: true } });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(text(w.lines[A])).toBe(`stopped: ${LINES.unresolved}`);
    expect(w.log).toEqual([]);
  });

  test("a discarded draft is not published and no machine is read", async () => {
    const w = world({ state: "discarded" }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.log).toEqual([]);
    expect(text(w.lines[DRAFT])).toBe(`stopped: ${LINES.draftGone("discarded")}`);
    expect(w.lines[A]).toBeUndefined();
  });

  test("a publish the server refuses stops everything with that write shown", async () => {
    const w = world({ state: "open" }, { [A]: fresh() });
    const send = w.io.send;
    w.io.send = (spec) => (spec.path.endsWith("/publications") ? Promise.resolve(Object.assign(new Write(spec), { outcome: { kind: "refused" as const, status: 412, problem: null, replayed: false } })) : send(spec));
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.lines[DRAFT]?.state).toBe("stopped");
    expect(w.lines[DRAFT]?.write?.outcome).toMatchObject({ status: 412 });
    expect(w.lines[A]).toBeUndefined();
  });

  test("a press invalidated after a read and before its write sends nothing: the draft's publication and a machine's plan and approval alike", async () => {
    // The page left, or the shell invalidated the press's reads (an epoch change), between a read answering and the
    // write that read decided: the write is not sent, whatever the read said.
    for (const stop of ["draft", "position"] as const) {
      const w = world({ state: stop === "draft" ? "open" : "published" }, { [A]: { ...fresh(), desired: true } });
      let alive = true;
      const read = w.io.read;
      w.io.read = async <T,>(path: string) => {
        const r = await read<T>(path);
        if (path.startsWith(stop === "draft" ? "/drafts/" : "/machines/")) alive = false;
        return r;
      };
      w.io.live = () => alive;
      await handOver("drf_1", [A], w.io, SHOWN);
      expect(w.log, stop).toEqual([]);
    }
  });

  test("the publication carries the ETag the page showed, even where the press's own read of the draft is newer", async () => {
    const w = world({ state: "open" }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.ifMatches).toEqual([SHOWN]);
    // Another author changed the draft after the page showed it: the server's ETag differs, the page's is sent,
    // the publication is refused (412) with that write shown, and nothing else is sent.
    const other = world({ state: "open", etag: '"2"' }, { [A]: fresh() });
    await handOver("drf_1", [A], other.io, SHOWN);
    expect(other.ifMatches).toEqual([SHOWN]);
    expect(other.log).toEqual(["POST /drafts/drf_1/publications"]);
    expect(other.lines[DRAFT]?.write?.outcome).toMatchObject({ kind: "refused", status: 412 });
    expect(other.lines[A]).toBeUndefined();
  });

  test("with no ETag kept for the draft nothing is sent, and the line says to read the draft again", async () => {
    const w = world({ state: "open" }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, undefined);
    expect(w.log).toEqual([]);
    expect(text(w.lines[DRAFT])).toBe(`stopped: ${NO_ETAG}`);
    expect(w.lines[A]).toBeUndefined();
  });

  test("the publication is followed through the progress reader, and its end decides: a failed one stops everything in the reader's words", async () => {
    const w = world({ state: "open", followed: { kind: "ended", text: "Publication operation op_1 failed: boom. Nothing has been sent to any machine." } }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.follows).toEqual(["op_1"]);
    expect(text(w.lines[DRAFT])).toBe("stopped: Publication operation op_1 failed: boom. Nothing has been sent to any machine.");
    expect(w.log).toEqual(["POST /drafts/drf_1/publications"]);
    expect(w.lines[A]).toBeUndefined();
  });

  test("a profile's pin the publication was refused for travels with the draft's line, so the page names the profile and the fragment", async () => {
    const pin = { profile: "edge", revision: "frv_old", kind: "cluster" as const };
    const w = world({ state: "open", followed: { kind: "ended", text: "The publication failed: validation-failed. Nothing has been sent to any machine.", pin } }, { [A]: fresh() });
    await handOver("drf_1", [A], w.io, SHOWN);
    expect(w.lines[DRAFT]!.pin).toEqual(pin);
    const plain = world({ state: "open", followed: { kind: "ended", text: "x" } }, { [A]: fresh() });
    await handOver("drf_1", [A], plain.io, SHOWN);
    expect(plain.lines[DRAFT]).not.toHaveProperty("pin");
  });

  test("a publication whose progress cannot be read stops in words, and one followed on a page that left says nothing", async () => {
    const unread = world({ state: "open", followed: { kind: "unread" } }, { [A]: fresh() });
    await handOver("drf_1", [A], unread.io, SHOWN);
    expect(text(unread.lines[DRAFT])).toBe(`stopped: ${LINES.publishUnread}`);
    expect(unread.lines[A]).toBeUndefined();
    const left = world({ state: "open", followed: { kind: "stopped" } }, { [A]: fresh() });
    await handOver("drf_1", [A], left.io, SHOWN);
    expect(left.lines[A]).toBeUndefined();
    expect(left.lines[DRAFT]?.text).toBe(LINES.publishing);
  });
});

describe("the act a position calls for", () => {
  const p = (step: Position["step"], more: Record<string, unknown> = {}) => ({ machine: { applied: null, desired: REL, ...((more["machine"] as object) ?? {}) }, plan: more["plan"] ?? null, step }) as unknown as Position;
  test("each step of a machine with no Applied", () => {
    expect(actFor(p("needs-plan"))).toEqual({ kind: "plan", release: REL });
    expect(actFor(p("awaiting-approval", { plan: { id: "pln_1" } }))).toEqual({ kind: "approve", plan: "pln_1" });
    expect(actFor(p("awaiting-dispatch"))).toEqual({ kind: "wait" });
    expect(actFor(p("operation-in-flight"))).toEqual({ kind: "wait" });
    expect(actFor(p("operation-unresolved")).kind).toBe("stop");
    expect(actFor(p("not-handed-over")).kind).toBe("stop");
    expect(actFor(p("import-paused")).kind).toBe("stop");
  });
  test("a machine that has an Applied reads as managed", () => {
    expect(actFor(p("no-step", { machine: { applied: {} } }))).toEqual({ kind: "managed" });
  });
});

describe("the page: the sentence, and the roles", () => {
  const noReads: Reads = { client: { read: () => new Promise(() => {}) }, settle: () => true, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null };
  const page = (roles: readonly ("viewer" | "author" | "publisher" | "warden")[]) =>
    renderToStaticMarkup(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles, offline: false } }, h(ReadsProvider, { value: noReads }, h(Handover, { draft: "drf_1", cluster: "", machines: [A], etag: () => SHOWN, seeChange: () => undefined, written: () => {} })))));
  const button = (markup: string) => /<button[^>]*>Adopt these machines<\/button>/.exec(markup)![0];

  test("for a warden the button is on and the sentence says what the press does in order, and that nothing is sent to a machine", () => {
    const markup = page(["viewer", "author", "publisher", "warden"]);
    expect(button(markup)).not.toContain("disabled");
    expect(markup).toContain(HANDOVER_SENTENCE);
    expect(HANDOVER_SENTENCE).toMatch(/publishes the draft, then creates an adopt plan for each machine and approves each plan as you/);
    expect(HANDOVER_SENTENCE).toMatch(/^Adopting records what each machine runs as its starting point/);
    expect(HANDOVER_SENTENCE).toContain("It sends nothing to any machine.");
    expect(HANDOVER_SENTENCE).not.toMatch(/read|reviewed/);
  });

  test("below warden the button is off and names the role and the separate steps", () => {
    // Handover needs only warden: the roles below it come with it.
    expect(missingRoles(["warden"])).toEqual([]);
    expect(missingRoles(["viewer", "author", "publisher"])).toEqual(["warden"]);
    for (const roles of [["viewer"], ["viewer", "author"], ["viewer", "author", "publisher"]] as const) {
      const markup = page(roles);
      expect(button(markup), roles.join()).toContain("disabled");
      expect(markup).toContain(MISSING(missingRoles(roles)).replace(/'/g, "&#x27;"));
    }
  });
});
