import { readFileSync } from "node:fs";
import { parse } from "yaml";
import { describe, expect, test, vi } from "vitest";
import { cutContext, discoverCluster, type Env, endpointNote, fileRefusal, isAddress, type Line, nameOf, NO_EPOCH_YET, onboardCluster, type Plan, pressOnboarding, readable, sender,stoppedSentence } from "./onboard.ts";
import type { Client } from "./request.ts";
import { EPOCH_CHANGED_ASIDE, type Outcome, Writes, type WriteSpec } from "./write.ts";

const CANARY = "BWSYNTH-onboard-canary";
const ID = "YnJvbnpld2FyZC1lMmUtb25ib2FyZC1jbHVzdGVyLTA=";
const talosconfig = (extra = "") => `# ${CANARY}\ncontext: a\ncontexts:\n  a:\n    endpoints: [10.0.0.1:50000]\n    nodes: [10.9.9.9]\n    ca: QS1DQQ==\n    crt: QS1DUlQ=\n    key: ${CANARY}-key\n  b:\n    endpoints: [10.1.0.1]\n    ca: Qi1DQQ==\n    crt: Qi1DUlQ=\n    key: Qi1LRVk=\n${extra}`;

const problem = (status: number, code: string, extra: Record<string, unknown> = {}) => ({ type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra });
const done = (data: unknown, status = 201, etag?: string): Outcome => ({ kind: "done", status, data, replayed: false, ...(etag !== undefined && { etag }) });
const refused = (status: number, code: string, extra: Record<string, unknown> = {}): Outcome => ({ kind: "refused", status, problem: problem(status, code, extra), replayed: false });
// What the write layer ends a send as when every attempt was answered 503 talos-access-unavailable: it repeats that 503
// (REPEATED_503) and ends `not-done` with the problem, never `refused`. A mock of this answer as `refused` is an outcome
// the write layer cannot return.
const unavailable = (extra: Record<string, unknown> = {}): Outcome => ({ kind: "not-done", why: "every attempt was answered 503, which commits nothing", problem: problem(503, "talos-access-unavailable", extra) });

const MEMBERS = [
  { nodeId: "n1", hostname: "cp-1", address: "10.0.0.1", addressUncertain: false, addresses: [] as { address: string; answered: boolean }[], role: "controlplane", smbiosUuid: "11111111-2222-3333-4444-555555555555", platform: "metal", answered: true },
  { nodeId: "n2", hostname: "W_2", address: "10.0.0.2", addressUncertain: false, addresses: [] as { address: string; answered: boolean }[], role: "worker", smbiosUuid: "", platform: "metal", answered: true },
  { nodeId: "n3", hostname: "w-3", address: "10.0.0.3", addressUncertain: false, addresses: [] as { address: string; answered: boolean }[], role: "worker", smbiosUuid: "", platform: "", answered: false },
];
const DISCOVERY = { clusterId: ID, version: "v1.14.5", contract: "v1.14", supported: true, endpoint: "10.0.0.1:50000", kubernetesEndpoint: "https://10.0.0.1:6443", members: MEMBERS, complete: true };

// The server, in memory: what the routes the onboarding uses keep and answer. `fail` answers a route's
// next send with the outcome given, once.
class Server {
  requests: string[] = [];
  sends: { route: string; body: unknown }[] = [];
  released: string[] = [];
  clusters = new Map<string, { id: string; name: string; talosClusterId: string }>();
  machines = new Map<string, { id: string; cluster: string; key: string; name?: unknown; talosEndpoint?: string }>();
  drafts = new Map<string, { id: string; cluster: string; title: string; state: string; rev: number; entries: { kind: string; machine: string; revision: string | null }[] }>();
  // The machines that hold an assignment head (`GET /assignments`).
  heads: string[] = [];
  ingestions = new Map<string, { id: string; machine: string; draft: string; state: string; polls: number }>();
  keys = 0;
  secretsMissing: string[] = [];
  discovery: typeof DISCOVERY = DISCOVERY;
  fail = new Map<string, Outcome>();
  // A route whose next send commits and then answers with this outcome: the answer was lost.
  lost = new Map<string, Outcome>();
  // The installation's epoch, and the epoch each write was sent under (`spec.epoch`, none when the caller named none).
  // A write sent under another epoch than this one is set aside, as the write layer does on a 412 epoch-mismatch.
  epoch = "e1";
  epochs: (string | undefined)[] = [];
  // Called with the route of each write the server committed: a test moves `epoch` here.
  committed: (route: string) => void = () => {};
  private n = 0;
  private id = (p: string) => `${p}_${++this.n}`;

  env = (): Env => ({
    send: async (spec: WriteSpec) => {
      const route = `${spec.method} ${spec.path}`;
      this.requests.push(route);
      this.sends.push({ route, body: structuredClone(spec.body) });
      this.epochs.push(spec.epoch);
      if (spec.epoch !== undefined && spec.epoch !== this.epoch) {
        spec.released?.({} as never);
        return { kind: "set-aside", why: EPOCH_CHANGED_ASIDE, ambiguous: false, problem: null };
      }
      const f = this.fail.get(route);
      if (f !== undefined) {
        this.fail.delete(route);
        spec.released?.({} as never);
        return f;
      }
      const o = this.write(spec);
      this.committed(route);
      const gone = this.lost.get(route);
      if (gone !== undefined) {
        this.lost.delete(route);
        return gone;
      }
      if (o.kind !== "unknown") spec.released?.({} as never);
      return o;
    },
    read: async (path: string) => ({ kind: "ok", ...this.get(path) }) as never,
    wait: async () => {},
  });

  private write(spec: WriteSpec): Outcome {
    const b = spec.body as Record<string, string>;
    switch (`${spec.method} ${spec.path.replace(/\/(cl|mch|drf)_[0-9]+/g, "/{id}")}`) {
      case "POST /discoveries":
        return done(this.discovery, 200);
      case "POST /clusters": {
        const have = [...this.clusters.values()].find((c) => c.name === b["name"] || c.talosClusterId === b["talosClusterId"]);
        if (have !== undefined) return refused(409, "conflict", { cluster: have.id });
        const c = { id: this.id("cl"), name: b["name"]!, talosClusterId: b["talosClusterId"]! };
        this.clusters.set(c.id, c);
        return done({ ...c, endpoint: b["endpoint"], contract: b["contract"] });
      }
      case "POST /clusters/{id}/first-keys":
        this.keys++;
        return done({ cluster: spec.path.split("/")[2], kind: "talosconfig", replaced: this.keys > 1, secretsMissing: this.secretsMissing }, 200);
      case "POST /machines": {
        const key = b["smbiosUuid"] ?? b["talosNodeId"]!;
        const have = [...this.machines.values()].find((m) => m.key === key);
        if (have !== undefined) return refused(409, "conflict", { machine: have.id });
        // A name another machine of the cluster holds, as the server refuses it.
        const holder = b["name"] === undefined ? undefined : [...this.machines.values()].find((m) => m.cluster === b["cluster"] && m.name === b["name"]);
        if (holder !== undefined) return refused(409, "name-in-use", { machine: holder.id });
        const m = { id: this.id("mch"), cluster: b["cluster"]!, key, name: b["name"], talosEndpoint: b["talosEndpoint"]! };
        this.machines.set(m.id, m);
        return done({ ...m, name: b["name"] ?? null });
      }
      case "POST /drafts": {
        const d = { id: this.id("drf"), cluster: b["cluster"]!, title: b["title"]!, state: "open", rev: 1, entries: [] };
        this.drafts.set(d.id, d);
        return done(d, 201, `"${d.rev}"`);
      }
      case "PUT /drafts/{id}/assignments/{id}": {
        const [, , draft, , machine] = spec.path.split("/");
        const d = this.drafts.get(draft!)!;
        if (spec.ifMatch !== `"${d.rev}"`) return refused(412, "precondition-failed", { draft: d.id });
        d.rev++;
        d.entries = [...d.entries.filter((e) => !(e.kind === "assignment" && e.machine === machine)), { kind: "assignment", machine: machine!, revision: `asr_${d.rev}` }];
        return done({ draft: d.id, entry: d.entries.at(-1) }, 200, `"${d.rev}"`);
      }
      case "POST /ingestions": {
        const d = this.drafts.get(b["draft"]!)!;
        if (spec.ifMatch !== `"${d.rev}"`) return refused(412, "precondition-failed", { draft: d.id });
        d.rev++;
        const i = { id: this.id("ing"), machine: b["machine"]!, draft: d.id, state: "held", polls: 0 };
        this.ingestions.set(i.id, i);
        return done({ ingestion: i.id, operation: "op_1" }, 202);
      }
    }
    throw new Error(`the fake has no route for ${spec.method} ${spec.path}`);
  }

  private get(path: string): { data: unknown; etag?: string } {
    this.requests.push(`GET ${path}`);
    const [p, q = ""] = path.split("?");
    const query = new URLSearchParams(q);
    if (p === "/drafts") return { data: { items: [...this.drafts.values()] } };
    if (p === "/assignments") return { data: { items: this.heads.map((machine) => ({ id: `asg_${machine}`, machine })) } };
    if (p === "/ingestions") return { data: { items: [...this.ingestions.values()].filter((i) => i.machine === query.get("machine")) } };
    const m = /^\/(machines|drafts|ingestions)\/(.+)$/.exec(p!);
    if (/^\/clusters\/cl_[0-9]+$/.test(p!)) return { data: this.clusters.get(p!.slice("/clusters/".length)) };
    if (m?.[1] === "machines") return { data: this.machines.get(m[2]!) };
    if (m?.[1] === "drafts") return { data: this.drafts.get(m[2]!), etag: `"${this.drafts.get(m[2]!)!.rev}"` };
    if (m?.[1] === "ingestions") {
      const i = this.ingestions.get(m[2]!)!;
      if (++i.polls > 1 && i.state === "held") i.state = "released";
      return { data: i };
    }
    throw new Error(`the fake has no read for ${path}`);
  }
}

async function planOf(s: Server): Promise<Plan> {
  const r = await discoverCluster(s.env(), talosconfig(), {});
  if (!r.ok) throw new Error(r.why);
  r.plan.name = "lab";
  r.plan.kube = DISCOVERY.kubernetesEndpoint;
  return r.plan;
}

const run = async (s: Server, plan: Plan) => {
  let lines: Line[] = [];
  const ok = await onboardCluster(s.env(), plan, (l) => (lines = l));
  return { ok, lines };
};
const posts = (s: Server) => s.requests.filter((r) => r.startsWith("POST"));

describe("the cut of one context (cutContext)", () => {
  const dir = "../internal/talos/discover/testdata";
  const sample = readFileSync(`${dir}/two-contexts.talosconfig`, "utf8");
  const golden = readFileSync(`${dir}/two-contexts.b.talosconfig`, "utf8");

  test("parses to the document discover.OneContext writes for the same file (the Go golden)", () => {
    expect(parse(cutContext(sample, "b").document)).toEqual(parse(golden));
    expect(cutContext(sample, "b").endpoint).toBe("10.1.0.1");
  });

  test("takes the current context without a name, and keeps no other context, endpoint, node or auth block", () => {
    const cut = cutContext(sample, undefined);
    const doc = parse(cut.document) as { context: string; contexts: Record<string, Record<string, unknown>> };
    expect(doc.context).toBe("a");
    expect(Object.keys(doc.contexts)).toEqual(["a"]);
    expect(Object.keys(doc.contexts["a"]!).sort()).toEqual(["ca", "crt", "endpoints", "key"]);
    for (const left of ["10.9.9.9", "a-password", "b-identity", "Qi1LRVk=", "# Synthetic"]) expect(cut.document).not.toContain(left);
    expect(cut.endpoint).toBe("10.0.0.1:50000");
  });

  test("refuses what is no talosconfig, an unknown context and a context without credentials, quoting none of the text", () => {
    const refusals = [
      () => cutContext(`{ not: [valid, ${CANARY}`, undefined),
      () => cutContext(`hello: ${CANARY}`, undefined),
      () => cutContext(sample, "c"),
      () => cutContext(`context: a\ncontexts:\n  a:\n    ca: ${CANARY}\n`, undefined),
    ];
    for (const f of refusals) {
      let why = "";
      try {
        f();
      } catch (e) {
        why = String(e);
      }
      expect(why).not.toBe("");
      expect(why).not.toContain(CANARY);
    }
  });

  test("the parser's warnings reach no console call, whatever the file holds", () => {
    const spies = [vi.spyOn(console, "warn"), vi.spyOn(console, "error"), vi.spyOn(console, "log"), vi.spyOn(console, "info"), vi.spyOn(process, "emitWarning")];
    try {
      cutContext(`context: a\ncontexts:\n  a:\n    ca: QQ==\n    crt: QQ==\n    key: !secret ${CANARY}-tag\n`, undefined);
      for (const s of spies) expect(s).not.toHaveBeenCalled();
    } finally {
      for (const s of spies) s.mockRestore();
    }
  });
});

// The page's send over the real write layer, whose client answers from a script.
describe("the page's send (sender)", () => {
  const ok = async () => ({ status: 200, headers: new Headers({ "Bronzeward-Epoch": "e1" }), data: {} });
  const lose = async () => {
    throw new Error("synthetic: the answer was lost");
  };
  const layer = (...script: (() => Promise<unknown>)[]) => {
    const writes = new Writes(() => "p", async () => {});
    const calls: string[] = [];
    writes.client = { currentEpoch: "e1", attempt: async (m: string, path: string) => (m === "GET" ? ok() : (calls.push(path), script.shift()!())) } as unknown as Client;
    return { writes, calls };
  };
  const secret = (document = CANARY, released: () => void = () => {}): WriteSpec => ({ method: "POST", path: "/clusters/cl_1/first-keys", resource: "/clusters/cl_1", body: { document }, released });
  // What the layer still holds of the document: an open write with its body.
  const holding = (w: Writes) => w.open.filter((x) => x.spec.body !== undefined);

  test("an unknown write that carries the document is repeated as the same write: one body held, and none once it is done", async () => {
    const { writes, calls } = layer(lose, lose, ok);
    const send = sender(writes, () => true);
    expect((await send(secret())).kind).toBe("unknown");
    expect((await send(secret())).kind).toBe("unknown");
    expect(holding(writes)).toHaveLength(1);
    expect((await send(secret())).kind).toBe("done");
    expect(calls).toHaveLength(3);
    expect(holding(writes)).toHaveLength(0);
  });

  test("the discovery, which carries the cut document too, is a write the sender keeps", async () => {
    const specs: WriteSpec[] = [];
    const s = new Server();
    const env = { ...s.env(), send: async (spec: WriteSpec) => (specs.push(spec), s.env().send(spec)) };
    expect((await discoverCluster(env, talosconfig(), {})).ok).toBe(true);
    expect(specs[0]).toMatchObject({ path: "/discoveries", released: expect.any(Function) });
  });

  test("a second send while the first is in flight sends nothing and shares its answer", async () => {
    let answer!: () => void;
    const { writes, calls } = layer(() => new Promise((r) => (answer = () => r(ok()))));
    const send = sender(writes, () => true);
    const a = send(secret());
    const b = send(secret());
    await Promise.resolve();
    answer();
    expect([(await a).kind, (await b).kind]).toEqual(["done", "done"]);
    expect(calls).toHaveLength(1);
  });

  test("a page entered again repeats what the page before it left open, and the new page's hook is the one told", async () => {
    const { writes, calls } = layer(lose, ok);
    expect((await sender(writes, () => true)(secret())).kind).toBe("unknown");
    const released = vi.fn();
    expect((await sender(writes, () => true)(secret(CANARY, released))).kind).toBe("done");
    expect(calls).toHaveLength(2);
    expect(released).toHaveBeenCalledTimes(1);
    expect(holding(writes)).toHaveLength(0);
  });

  test("another file's body dismisses the open write first, releasing its body", async () => {
    const { writes } = layer(lose, lose);
    const first = vi.fn();
    const send = sender(writes, () => true);
    await send(secret("first-document", first));
    await send(secret("second-document"));
    expect(first).toHaveBeenCalledTimes(1);
    expect(holding(writes).map((w) => (w.spec.body as { document: string }).document)).toEqual(["second-document"]);
  });

  test("a write on another route dismisses the open one: onboarding another cluster after an unknown first key holds one document", async () => {
    const { writes } = layer(lose, lose);
    const send = sender(writes, () => true);
    await send(secret());
    await send({ method: "POST", path: "/discoveries", resource: "/clusters", body: { document: "other-document" }, released: () => {} });
    expect(holding(writes).map((w) => (w.spec.body as { document: string }).document)).toEqual(["other-document"]);
  });

  test("another body sent while the first is in flight waits for its answer, then dismisses what it left open", async () => {
    let lost!: () => void;
    const { writes } = layer(() => new Promise((_r, rej) => (lost = () => rej(new Error("synthetic: the answer was lost")))), lose);
    const send = sender(writes, () => true);
    const first = send(secret("first-document"));
    const second = send(secret("second-document"));
    await Promise.resolve();
    lost();
    expect([(await first).kind, (await second).kind]).toEqual(["unknown", "unknown"]);
    expect(holding(writes).map((w) => (w.spec.body as { document: string }).document)).toEqual(["second-document"]);
  });

  test("three callers in a row leave one document held: each waits for the one before it", async () => {
    let lost!: () => void;
    const { writes } = layer(() => new Promise((_r, rej) => (lost = () => rej(new Error("synthetic: the answer was lost")))), lose, lose);
    const send = sender(writes, () => true);
    const a = send(secret("a-document"));
    const b = send(secret("b-document"));
    const c = send(secret("c-document"));
    await new Promise((r) => setTimeout(r, 0));
    expect(holding(writes).map((w) => (w.spec.body as { document: string }).document)).toEqual(["a-document"]);
    lost();
    await Promise.all([a, b, c]);
    expect(holding(writes).map((w) => (w.spec.body as { document: string }).document)).toEqual(["c-document"]);
  });

  test("a request whose page is left while it waits for the open write sends nothing", async () => {
    let lost!: () => void;
    const { writes, calls } = layer(() => new Promise((_r, rej) => (lost = () => rej(new Error("synthetic: the answer was lost")))));
    let here = true;
    const a = sender(writes, () => true)(secret("a-document"));
    const b = sender(writes, () => here)(secret("b-document"));
    await new Promise((r) => setTimeout(r, 0));
    here = false;
    lost();
    expect((await a).kind).toBe("unknown");
    expect((await b).kind).toBe("not-done");
    expect(calls).toHaveLength(1);
    expect(holding(writes)).toHaveLength(0);
  });

  test("a queued request that would reuse an open write sends nothing once its page is left", async () => {
    let lost!: () => void;
    const { writes, calls } = layer(() => new Promise((_r, rej) => (lost = () => rej(new Error("synthetic: the answer was lost")))), lose);
    let here = true;
    const a = sender(writes, () => true)(secret("a-document"));
    const b = sender(writes, () => true)(secret("b-document"));
    const again = sender(writes, () => here)(secret("b-document"));
    await new Promise((r) => setTimeout(r, 0));
    here = false;
    lost();
    expect([(await a).kind, (await b).kind, (await again).kind]).toEqual(["unknown", "unknown", "not-done"]);
    expect(calls).toHaveLength(2);
  });

  test("a write that carries no document is a new write each time, and nothing is sent once the page is left", async () => {
    const { writes, calls } = layer(lose, lose);
    const plain: WriteSpec = { method: "POST", path: "/machines", resource: "/machines", body: {} };
    const send = sender(writes, () => true);
    await send(plain);
    await send(plain);
    expect(writes.open).toHaveLength(2);
    expect((await sender(writes, () => false)(secret())).kind).toBe("not-done");
    expect(calls).toHaveLength(2);
  });
});

describe("onboarding a cluster from a talosconfig (ONBOARD-01's steps, over an in-memory server)", () => {
  test("the first key's line names the parts of the secrets set the server says are missing, and nothing when none are (ginsys/bronzeward#1483)", async () => {
    const s = new Server();
    s.secretsMissing = ["etcd-ca", "kubernetes-service-account-key"];
    const line = (await run(s, await planOf(s))).lines.find((l) => l.key === "first-key")!;
    expect(line.detail).toBe("the stored secrets set lacks the etcd certificate authority, the Kubernetes service account key");
    const full = new Server();
    expect((await run(full, await planOf(full))).lines.find((l) => l.key === "first-key")!.detail).toBeUndefined();
  });

  test("discovers with one context only, then records the cluster, sends the first key once, records the machines, opens the draft and imports each machine into it", async () => {
    const s = new Server();
    const plan = await planOf(s);
    const { ok, lines } = await run(s, plan);
    expect(ok).toBe(true);
    expect(lines.filter((l) => l.state !== "done").map((l) => [l.key, l.state])).toEqual([["machine:n3", "skipped"]]);
    expect(posts(s)).toEqual([
      "POST /discoveries", "POST /clusters", `POST /clusters/cl_1/first-keys`, "POST /machines", "POST /machines", "POST /drafts", "POST /ingestions", "POST /ingestions",
    ]);
    // The discovery and the first key carry the cut document: one context, the file's comment gone.
    for (const route of ["POST /discoveries", "POST /clusters/cl_1/first-keys"]) {
      const sent = s.sends.find((x) => x.route === route)!.body as { kind: string; document: string };
      expect(sent.kind).toBe("talosconfig");
      expect(Object.keys((parse(sent.document) as { contexts: object }).contexts)).toEqual(["a"]);
      expect(sent.document).not.toContain("10.9.9.9");
      expect(sent.document).not.toContain(`# ${CANARY}`);
    }
    // The first control-plane member that answered carries the first key.
    expect((s.sends.find((x) => x.route === "POST /clusters/cl_1/first-keys")!.body as { endpoint: string }).endpoint).toBe("10.0.0.1");
    // A machine is recorded by its SMBIOS UUID when the node reports one, else by its node ID; a hostname the
    // API cannot take as a name is left out, and the member that did not answer is not recorded.
    expect(s.sends.filter((x) => x.route === "POST /machines").map((x) => x.body)).toEqual([
      { cluster: "cl_1", smbiosUuid: MEMBERS[0]!.smbiosUuid, platform: "metal", talosEndpoint: "10.0.0.1", name: "cp-1" },
      { cluster: "cl_1", talosNodeId: "n2", platform: "metal", talosEndpoint: "10.0.0.2" },
    ]);
    expect([...s.ingestions.values()].map((i) => i.state)).toEqual(["released", "released"]);
    expect(lines.map((l) => l.key)).toEqual(["cluster", "first-key", "machine:n1", "machine:n2", "machine:n3", "draft", "import:n1", "import:n2", "assignment:n1", "assignment:n2"]);
  });

  // One failure per step: the run stops there, says which step, and a run again finishes the rest
  // without sending anything twice that the server kept.
  const failures: [string, string, Outcome, string][] = [
    ["the cluster", "POST /clusters", refused(422, "validation-failed"), "cluster"],
    ["the first key", "POST /clusters/cl_1/first-keys", refused(422, "validation-failed"), "first-key"],
    // Not a refusal of the name, which the run goes past (the tests of onboard naming).
    ["a machine", "POST /machines", refused(403, "forbidden"), "machine:n1"],
    ["the draft", "POST /drafts", refused(422, "validation-failed"), "draft"],
    ["an import", "POST /ingestions", refused(409, "conflict"), "import:n1"],
    ["an import whose answer was lost before it committed", "POST /ingestions", { kind: "unknown", why: "the connection ended", problem: null }, "import:n1"],
  ];
  test.each(failures)("%s fails: the run stops at it, and running again finishes, then changes nothing", async (_n, route, outcome, key) => {
    const s = new Server();
    const plan = await planOf(s);
    s.fail.set(route, outcome);
    const first = await run(s, plan);
    expect(first.ok).toBe(false);
    const failed = first.lines.find((l) => l.state === "failed" || l.state === "unknown")!;
    expect(failed.key).toBe(key);
    expect(first.lines.at(-1)).toBe(failed);
    expect(first.lines.slice(0, -1).every((l) => l.state === "done" || l.state === "skipped")).toBe(true);
    // A first key that did not end well is released with its write, so nothing here holds the file any more:
    // running again says so, and the file chosen again finds what the server holds.
    let again = plan;
    if (key === "first-key") {
      expect((await run(s, plan)).lines.find((l) => l.key === key)?.detail).toContain("choose the file again");
      again = await planOf(s);
    }
    const second = await run(s, again);
    expect(second.ok).toBe(true);
    expect(second.lines.every((l) => l.state === "done" || l.state === "skipped" || l.state === "existing")).toBe(true);
    const sent = s.requests.length;
    const third = await run(s, again);
    expect(third.ok).toBe(true);
    expect(s.requests.slice(sent).filter((r) => r.startsWith("POST"))).toEqual([]);
    // Nothing is recorded twice, and each machine was imported once.
    expect(s.clusters.size).toBe(1);
    expect(s.machines.size).toBe(2);
    expect(s.drafts.size).toBe(1);
    expect(s.ingestions.size).toBe(2);
  });

  test("a failed step's line is in words, with the problem's code and request number only in its reference", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.fail.set("POST /drafts", refused(422, "validation-failed", { detail: "a title is needed", instance: "req_d" }));
    const line = (await run(s, plan)).lines.at(-1)!;
    expect(line).toMatchObject({ key: "draft", state: "failed", reference: { status: 422 } });
    expect(line.detail).toMatch(/^not saved\. /);
    expect(line.detail).not.toMatch(/validation-failed|req_d|The server answered/);
    expect(line.detail).toContain("The server says: a title is needed.");
  });

  test("a step whose outcome is unknown says to check the current state, with no next step to repeat", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.fail.set("POST /ingestions", { kind: "unknown", why: "the connection ended", problem: problem(503, "dependency-unavailable", { instance: "req_u" }) });
    const line = (await run(s, plan)).lines.at(-1)!;
    expect(line).toMatchObject({ key: "import:n1", state: "unknown", reference: { status: 503 } });
    expect(line.detail).toMatch(/^unknown whether it was saved: the connection ended\. Check the current state before you do it again\. /);
    expect(line.detail).not.toMatch(/req_u|dependency-unavailable/);
    // The problem's own next step ("Try again ...") would send the person to repeat an act that may have happened.
    expect(line.detail).not.toMatch(/try again/i);
  });

  test("an import that committed but whose answer was lost is found through GET /ingestions?machine= on the next run, and not started again", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.lost.set("POST /ingestions", { kind: "unknown", why: "the connection ended", problem: null });
    const first = await run(s, plan);
    expect(first.ok).toBe(false);
    expect(first.lines.at(-1)).toMatchObject({ key: "import:n1", state: "unknown" });
    const machine = plan.machines["n1"]!;
    expect([...s.ingestions.values()].filter((i) => i.machine === machine)).toHaveLength(1);
    const sent = s.requests.length;
    const second = await run(s, plan);
    expect(second.ok).toBe(true);
    const after = s.requests.slice(sent);
    expect(after).toContain(`GET /ingestions?machine=${machine}`);
    // Only the second machine's import is started: the first was adopted.
    expect(after.filter((r) => r === "POST /ingestions")).toHaveLength(1);
    expect([...s.ingestions.values()].filter((i) => i.machine === machine)).toHaveLength(1);
    expect(second.lines.find((l) => l.key === "import:n1")?.state).toBe("existing");
  });

  test("a cluster the server already holds keeps its own name: the file chosen again under another name finds the same draft and imports", async () => {
    const s = new Server();
    expect((await run(s, await planOf(s))).ok).toBe(true);
    const again = await planOf(s);
    again.name = "another";
    const { ok, lines } = await run(s, again);
    expect(ok).toBe(true);
    expect(lines[0]).toMatchObject({ key: "cluster", label: "Cluster lab", state: "existing" });
    expect(again.name).toBe("lab");
    expect(s.drafts.size).toBe(1);
    expect(s.ingestions.size).toBe(2);
  });

  test("an IPv6 member is sent bracketed, for the first key and for its machine", async () => {
    const s = new Server();
    s.discovery = { ...DISCOVERY, members: [{ ...MEMBERS[0]!, address: "fd00::1" }, { ...MEMBERS[1]!, address: "fd00::2" }, MEMBERS[2]!] };
    expect((await run(s, await planOf(s))).ok).toBe(true);
    expect((s.sends.find((x) => x.route.endsWith("/first-keys"))!.body as { endpoint: string }).endpoint).toBe("[fd00::1]");
    const endpoints = s.sends.filter((x) => x.route === "POST /machines").map((x) => (x.body as { talosEndpoint: string }).talosEndpoint);
    expect(endpoints).toEqual(["[fd00::1]", "[fd00::2]"]);
  });

  test("after a reload the same file finds what the server holds: cluster, machines, draft and imports are adopted, the first key is sent again", async () => {
    const s = new Server();
    expect((await run(s, await planOf(s))).ok).toBe(true);
    const before = { c: s.clusters.size, m: s.machines.size, d: s.drafts.size, i: s.ingestions.size };
    const again = await run(s, await planOf(s));
    expect(again.ok).toBe(true);
    expect(again.lines.map((l) => l.state)).toEqual(["existing", "done", "existing", "existing", "skipped", "existing", "existing", "existing", "existing", "existing"]);
    expect({ c: s.clusters.size, m: s.machines.size, d: s.drafts.size, i: s.ingestions.size }).toEqual(before);
    expect(s.keys).toBe(2);
  });

  test("stops at a machine the server holds in another cluster, and runs nothing after it", async () => {
    const s = new Server();
    s.machines.set("mch_x", { id: "mch_x", cluster: "cl_other", key: MEMBERS[0]!.smbiosUuid });
    const plan = await planOf(s);
    const { ok, lines } = await run(s, plan);
    expect(ok).toBe(false);
    expect(lines.find((l) => l.state === "failed")?.key).toBe("machine:n1");
    expect(posts(s)).not.toContain("POST /drafts");
  });

  test("an unsupported contract, and a cluster with no control-plane member that answered, are refused before anything is recorded", async () => {
    for (const [found, why] of [
      [{ ...DISCOVERY, supported: false }, "v1.14"],
      [{ ...DISCOVERY, members: MEMBERS.map((m) => ({ ...m, answered: false })) }, "control-plane"],
    ] as const) {
      const s = new Server();
      s.discovery = found;
      const r = await discoverCluster(s.env(), talosconfig(), {});
      expect(r.ok).toBe(false);
      if (!r.ok) expect(r.why).toContain(why);
      expect(s.requests).toEqual(["POST /discoveries"]);
    }
  });

  test("the talosconfig reaches no line, no kept state and no refusal text, and the plan drops it once the first key's write is released", async () => {
    const s = new Server();
    s.fail.set("POST /machines", refused(422, "validation-failed", { detail: "synthetic rule" }));
    const plan = await planOf(s);
    expect(plan.document).toContain(CANARY);
    const first = await run(s, plan);
    expect(plan.document).toBeUndefined();
    expect(JSON.stringify(first.lines)).not.toContain(CANARY);
    expect(JSON.stringify(plan)).not.toContain(CANARY);
    const second = await run(s, plan);
    expect(second.ok).toBe(true);
    expect(JSON.stringify([second.lines, plan])).not.toContain(CANARY);
    // Only the discovery and the first key ever carried the key, and the file's comment was in no request.
    expect(new Set(s.sends.filter((x) => JSON.stringify(x.body).includes(`${CANARY}-key`)).map((x) => x.route))).toEqual(new Set(["POST /discoveries", "POST /clusters/cl_1/first-keys"]));
    expect(s.sends.filter((x) => JSON.stringify(x.body).includes(`# ${CANARY}`))).toEqual([]);
  });

  test("a refused discovery says why, quotes no text of the file and makes no plan", async () => {
    const s = new Server();
    const env = s.env();
    s.fail.set("POST /discoveries", unavailable({ detail: "synthetic: the endpoint did not answer" }));
    const r = await discoverCluster(env, talosconfig(), {});
    expect(r.ok).toBe(false);
    if (!r.ok) {
      // In words: no code, and the problem goes to the reference the page shows beside the note.
      expect(r.why).toContain("The server could not work with Talos for this machine or cluster.");
      expect(r.why).not.toContain("talos-access-unavailable");
      expect(r.why).not.toContain(CANARY);
      expect(r.reference?.status).toBe(503);
      expect(r.reference?.problem.type).toBe("urn:bronzeward:problem:talos-access-unavailable");
    }
  });
});

// The endpoint, in words, before anything is sent (ginsys/bronzeward#1049). The discovery route takes an IP
// address or a DNS name and resolves a name once (persistence-api.md §3.3), so a name from the file is sent.
const named = (endpoint: string) => talosconfig().replace("[10.0.0.1:50000]", `[${endpoint}]`);

test("a chosen file of 0 bytes is named, one over the bound is refused, and a readable one or none says nothing", () => {
  const empty = (name: string) => `The browser read nothing from ${name}: it has 0 bytes. If it is a link to another file, choose that file itself.`;
  expect(fileRefusal({ name: "talosconfig", size: 0 })).toBe(empty("talosconfig"));
  expect(fileRefusal({ name: "talos\u0007config", size: 0 })).toBe(empty("the chosen file"));
  expect(fileRefusal({ name: "talosconfig", size: 512 * 1024 + 1 })).toBe("The file is larger than 512 KiB, the most a first key may be.");
  expect(fileRefusal({ name: "talosconfig", size: 512 * 1024 })).toBeUndefined();
  // No file chosen is a file of no name and no bytes.
  expect(fileRefusal({ name: "", size: 0 })).toBeUndefined();
  // Only a chosen file that nothing refuses has its text read: with none chosen, a typed endpoint is not announced.
  expect(readable({ name: "talosconfig", size: 4 })).toBe(true);
  expect(readable({ name: "talosconfig", size: 0 })).toBe(false);
  expect(readable({ name: "", size: 0 })).toBe(false);
});

describe("what counts as an address follows the server's first split", () => {
  // The shape is all the page judges, to say whether the server resolved a name: everything is sent, and
  // the server's own sentence says what is wrong with it (an octet, a port, the brackets).
  test.each([
    "10.0.0.1",
    "10.0.0.1:50000",
    "[::1]",
    "[::1]:50000",
    "[fd00::1]",
    "[::ffff:10.0.0.1]:50000",
    "::1",
    "fd00::3",
    "999.0.0.1",
    "10.0.0.1:99999",
    "[::1]50000",
    "[::1",
    "[10.0.0.1]",
  ])("%s has the shape of an address", (endpoint) => {
    expect(isAddress(endpoint)).toBe(true);
  });
  test.each([
    "node.example.test",
    "node.example.test:50000",
    "cafe:50000",
    "cafe",
    "10.0.0.1.example.test",
    "10.0.0:50000",
    "",
    "[node.example.test]:50000",
    "[node.example.test]",
    "[cafe]",
    "[dead.beef]:50000",
    "[x:y@[::1]",
    "node:80:90",
  ])("%s is a name, or not an address at all", (endpoint) => {
    expect(isAddress(endpoint)).toBe(false);
  });
});

describe("the endpoint the page will use, said before the button", () => {
  test("an address from the file, or typed, is the endpoint the page will try", () => {
    expect(endpointNote(talosconfig(), "", "")).toBe("The page will try the cluster at 10.0.0.1:50000.");
    expect(endpointNote(talosconfig(), "b", "")).toBe("The page will try the cluster at 10.1.0.1.");
    expect(endpointNote(named("node.example.test"), "", "10.2.0.1")).toBe("The page will try the cluster at 10.2.0.1.");
  });

  test("a name, from the file or typed, is the endpoint the page will try, as it stands", () => {
    const say = (endpoint: string) => `The page will try the cluster at ${endpoint}.`;
    expect(endpointNote(named("node.example.test"), "", "")).toBe(say("node.example.test"));
    expect(endpointNote(named("cafe:50000"), "", "")).toBe(say("cafe:50000"));
    expect(endpointNote(talosconfig(), "", "[node.example.test]:50000")).toBe(say("[node.example.test]:50000"));
    expect(endpointNote(named("999.0.0.1"), "", "")).toBe(say("999.0.0.1"));
    expect(endpointNote(talosconfig(), "", "lb.example.test")).toBe(say("lb.example.test"));
  });

  test("a context that lists several endpoints says the page tries them in order, starting with the first; a typed one is alone", () => {
    const several = talosconfig().replace("endpoints: [10.0.0.1:50000]", "endpoints: [cp.example.test, 10.0.0.2, 10.0.0.3]");
    expect(endpointNote(several, "", "")).toBe("The page will try the 3 endpoints in order, starting with cp.example.test.");
    expect(endpointNote(several, "", "10.9.9.9")).toBe("The page will try the cluster at 10.9.9.9.");
    // One entry, and an entry that is not text, are not a list.
    expect(endpointNote(talosconfig(), "", "")).toBe("The page will try the cluster at 10.0.0.1:50000.");
    expect(endpointNote(talosconfig().replace("endpoints: [10.0.0.1:50000]", "endpoints: [10.0.0.1:50000, 7]"), "", "")).toBe("The page will try the cluster at 10.0.0.1:50000.");
  });

  test("a list is described by the entries the page will try", () => {
    const list = (entries: string) => endpointNote(talosconfig().replace("endpoints: [10.0.0.1:50000]", `endpoints: [${entries}]`), "", "");
    expect(list("bad/entry, a.test")).toBe("The page will try 1 of the 2 endpoints in order, starting with a.test. An entry that cannot be an endpoint is not tried.");
    expect(list("a.test, bad/entry, b.test")).toBe("The page will try 2 of the 3 endpoints in order, starting with a.test. An entry that cannot be an endpoint is not tried.");
    expect(list("bad/entry, \"admin:s3cret@10.0.0.2\"")).toBe(`None of the 2 endpoints can be an endpoint, so the page will try none. Give one IP address or DNS name, for example 10.55.0.2 (an IPv6 address in square brackets), with no https:// and no list.`);
  });

  test("a context with no endpoint and none typed asks for an IP address", () => {
    const none = talosconfig().replace("    endpoints: [10.0.0.1:50000]\n", "");
    expect(endpointNote(none, "", "")).toBe("The talosconfig's context names no endpoint: type the IP address of a control-plane node.");
  });

  test("no file, or a file that is not a talosconfig, says nothing", () => {
    expect(endpointNote(undefined, "", "")).toBeUndefined();
    expect(endpointNote("hello: world", "", "")).toBeUndefined();
    expect(endpointNote(talosconfig(), "c", "")).toBeUndefined();
  });
});

describe("a name is sent as it stands, and discovery's failures are whole sentences with no lead of their own", () => {
  test("a name from the file, and a typed one, are sent as they are, and the plan keeps what was sent", async () => {
    for (const [text, typed, sent] of [
      [named("node.example.test"), "", "node.example.test"],
      [talosconfig(), "lb.example.test:50000", "lb.example.test:50000"],
    ] as const) {
      const s = new Server();
      const r = await discoverCluster(s.env(), text, { endpoint: typed });
      expect(r.ok).toBe(true);
      expect((s.sends[0]!.body as { endpoint: string }).endpoint).toBe(sent);
      if (r.ok) expect(r.plan.endpoint).toBe(sent);
    }
  });

  test("a refused read of a name says to type a control-plane node's address; one of an address does not", async () => {
    for (const [typed, hint] of [["lb.example.test", true], ["10.0.0.1", false]] as const) {
      const s = new Server();
      s.fail.set("POST /discoveries", unavailable({ title: "Talos is unavailable", detail: "the endpoint did not resolve", instance: "req_x" }));
      const r = await discoverCluster(s.env(), talosconfig(), { endpoint: typed });
      expect(r.ok).toBe(false);
      if (r.ok) continue;
      expect(r.why.startsWith("The server could not work with Talos for this machine or cluster. The server's explanation follows. The server says: the endpoint did not resolve.")).toBe(true);
      expect(r.why).not.toMatch(/req_x|Talos is unavailable|The server answered/);
      expect(r.why.includes(" is a name: the nodes' certificates may not list it. Add the name to machine.certSANs of the control-plane machines, or type the IP address, and the port if it is not 50000, of a control-plane node in the endpoint field.")).toBe(hint);
    }
  });

  test("a typed address wins over a name in the file and is sent", async () => {
    const s = new Server();
    const r = await discoverCluster(s.env(), named("node.example.test"), { endpoint: "10.2.0.1" });
    expect(r.ok).toBe(true);
    expect((s.sends[0]!.body as { endpoint: string }).endpoint).toBe("10.2.0.1");
  });

  test.each([
    ["a file that is not a talosconfig", "hello: world", {}, "The file is not a talosconfig."],
    ["a context the file does not hold", talosconfig(), { context: "c" }, "The talosconfig holds no context of that name."],
    ["a context with no endpoint", talosconfig().replace("    endpoints: [10.0.0.1:50000]\n", ""), {}, "The talosconfig's context names no endpoint: type the IP address of a control-plane node."],
  ])("%s", async (_what, text, options, why) => {
    const s = new Server();
    const r = await discoverCluster(s.env(), text, options);
    expect(r).toEqual({ ok: false, why });
    expect(s.requests).toEqual([]);
  });

  test("a refused read says what happened and what to do, with the problem's code, title and request number only in the reference", async () => {
    const s = new Server();
    s.fail.set("POST /discoveries", refused(400, "invalid-request", { title: "The request is malformed", detail: "document is required", instance: "req_x" }));
    const r = await discoverCluster(s.env(), talosconfig(), {});
    expect(r).toMatchObject({ ok: false, why: "The request was malformed, so the server did not act on it. Check what you entered and change it before sending again. If nothing looks wrong, report it with the reference below. The server says: document is required.", reference: { status: 400 } });
    expect(JSON.stringify(r)).toContain("req_x");
    if (!r.ok) expect(r.why).not.toMatch(/req_x|invalid-request|The request is malformed|The server answered/);
  });

  test("a refusal with no problem document is the status alone, and carries no reference", async () => {
    const env: Env = { ...new Server().env(), send: async () => ({ kind: "refused", status: 502, problem: null, replayed: false }) };
    expect(await discoverCluster(env, talosconfig(), {})).toEqual({ ok: false, why: "The server answered 502." });
  });

  test("a failed send names what happened, capitalised and with one full stop", async () => {
    const env: Env = { ...new Server().env(), send: async () => ({ kind: "not-done", why: "the page was left", problem: null }) };
    expect(await discoverCluster(env, talosconfig(), {})).toEqual({ ok: false, why: "The page was left." });
  });

  test("an unsupported contract and a cluster with no control-plane member answer in whole sentences", async () => {
    for (const [found, why] of [
      [{ ...DISCOVERY, contract: "v1.16", supported: false }, "Contract v1.16 is not one this server supports (supported: v1.14, v1.15), so it would refuse the cluster."],
      // While a server of the previous release still serves, this console's list holds what that server refuses.
      [{ ...DISCOVERY, contract: "v1.15", supported: false }, "Contract v1.15 is not one this server supports, so it would refuse the cluster."],
      [{ ...DISCOVERY, members: MEMBERS.map((m) => ({ ...m, answered: false })) }, "No control-plane member answered, so no address can carry the first key. Run it again once one does."],
    ] as const) {
      const s = new Server();
      s.discovery = found;
      expect(await discoverCluster(s.env(), talosconfig(), {})).toEqual({ ok: false, why });
    }
  });
});

describe("onboard naming: a machine is named by the hostname its node reports", () => {
  const long = `${`${"a".repeat(63)}.`.repeat(3)}${"a".repeat(61)}`;
  const names: [string, string, { name?: string; note?: string }][] = [
    ["a short hostname", "cp-1", { name: "cp-1" }],
    ["a full hostname", "alcorak.office.ginsys.net", { name: "alcorak.office.ginsys.net" }],
    ["a one-label hostname of digits", "42", { name: "42" }],
    ["the longest hostname", long, { name: long }],
    ["upper case, lowered and said so", "Alcorak.Office.Ginsys.Net", { name: "alcorak.office.ginsys.net", note: "named by its hostname in lower case" }],
    ["no hostname", "", { note: "no name: the node reported no hostname" }],
    ["a letter only Unicode lowercasing changes", "İ.example", { note: 'no name: the hostname "İ.example" is not a valid name' }],
    ["an underscore", "W_2", { note: 'no name: the hostname "W_2" is not a valid name' }],
    ["a trailing dot", "alcorak.office.", { note: 'no name: the hostname "alcorak.office." is not a valid name' }],
    ["an address", "10.0.0.1", { note: 'no name: the hostname "10.0.0.1" is not a valid name' }],
    ["254 characters", `${long}a`, { note: `no name: the hostname ${JSON.stringify(`${long.slice(0, 64)}…`)} is not a valid name` }],
  ];
  test.each(names)("%s", (_what, hostname, want) => {
    expect(nameOf(hostname)).toEqual(want);
  });

  test("a run names each machine it records by its full hostname and says in its line why one stays unnamed", async () => {
    const s = new Server();
    s.discovery = {
      ...DISCOVERY,
      members: [
        { ...MEMBERS[0]!, hostname: "alcorak.office.ginsys.net" },
        { ...MEMBERS[1]!, hostname: "W_2" },
        { ...MEMBERS[1]!, nodeId: "n4", address: "10.0.0.4", hostname: "" },
        { ...MEMBERS[1]!, nodeId: "n5", address: "10.0.0.5", hostname: "Node-5.Example.Net" },
      ],
    };
    const { ok, lines } = await run(s, await planOf(s));
    expect(ok).toBe(true);
    expect(s.sends.filter((x) => x.route === "POST /machines").map((x) => (x.body as { name?: string }).name)).toEqual(["alcorak.office.ginsys.net", undefined, undefined, "node-5.example.net"]);
    expect(lines.filter((l) => l.key.startsWith("machine:")).map((l) => [l.key, l.detail])).toEqual([
      ["machine:n1", undefined],
      ["machine:n2", 'no name: the hostname "W_2" is not a valid name'],
      ["machine:n4", "no name: the node reported no hostname"],
      ["machine:n5", "named by its hostname in lower case"],
    ]);
  });

  test("a name another machine holds never stops the run: the machine is recorded without it and the line names the holder", async () => {
    const s = new Server();
    s.discovery = {
      ...DISCOVERY,
      members: [
        { ...MEMBERS[0]!, hostname: "alcorak.office.ginsys.net" },
        { ...MEMBERS[1]!, hostname: "alcorak.office.ginsys.net" },
      ],
    };
    const { ok, lines } = await run(s, await planOf(s));
    expect(ok).toBe(true);
    expect(s.sends.filter((x) => x.route === "POST /machines").map((x) => (x.body as { name?: string }).name)).toEqual(["alcorak.office.ginsys.net", "alcorak.office.ginsys.net", undefined]);
    const holder = [...s.machines.values()].find((m) => m.name === "alcorak.office.ginsys.net")!.id;
    // The words never carry the holder's identifier; the line carries it beside them, for the link.
    expect(lines.filter((l) => l.key.startsWith("machine:")).map((l) => [l.key, l.state, l.detail, l.holder])).toEqual([
      ["machine:n1", "done", undefined, undefined],
      ["machine:n2", "done", 'no name: the name "alcorak.office.ginsys.net" is already held by another machine of the cluster; rename that machine, then name this one', holder],
    ]);
    expect(s.machines.size).toBe(2);
  });

  test("a name the server's grammar refuses is treated the same: the machine is recorded without it", async () => {
    const s = new Server();
    s.discovery = { ...DISCOVERY, members: [{ ...MEMBERS[0]!, hostname: "cp-1" }] };
    s.fail.set("POST /machines", refused(400, "invalid-request"));
    const { ok, lines } = await run(s, await planOf(s));
    expect(ok).toBe(true);
    expect(s.sends.filter((x) => x.route === "POST /machines").map((x) => (x.body as { name?: string }).name)).toEqual(["cp-1", undefined]);
    expect(lines.find((l) => l.key === "machine:n1")?.detail).toBe('no name: the server refused the hostname "cp-1" as a name');
  });
});

describe("every write of an onboarding is sent under the epoch its plan's first press began under (ginsys/bronzeward#1075)", () => {
  const press = async (s: Server, plan: Plan, epoch: string | undefined, valid: () => boolean = () => true) => {
    let lines: Line[] = [];
    // The client's own epoch is the server's, as the client sees it through the answers it reads.
    const r = await pressOnboarding(s.env(), plan, { current: () => (epoch === undefined ? undefined : s.epoch), valid }, (l) => (lines = l));
    return { ...r, lines };
  };
  const writes = (s: Server) => s.sends.map((x, i) => ({ route: x.route, epoch: s.epochs[i] })).filter((x) => x.route !== "POST /discoveries");

  test("the cluster, the first key, each machine, the draft and each import carry the epoch of the press, not a later one", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.epochs.length = 0;
    s.sends.length = 0;
    const r = await press(s, plan, "e1");
    expect(r.ok).toBe(true);
    expect(writes(s).map((w) => w.route.replace(/cl_[0-9]+/, "{cl}"))).toEqual(["POST /clusters", "POST /clusters/{cl}/first-keys", "POST /machines", "POST /machines", "POST /drafts", "POST /ingestions", "POST /ingestions", "PUT /drafts/drf_4/assignments/mch_2", "PUT /drafts/drf_4/assignments/mch_3"]);
    expect(new Set(writes(s).map((w) => w.epoch))).toEqual(new Set(["e1"]));
  });

  test("the epoch changes after the first key: the next write carries the old epoch, is set aside in the write layer's words, and no later write goes out", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.committed = (route) => {
      if (route.endsWith("/first-keys")) s.epoch = "e2";
    };
    s.sends.length = 0;
    s.epochs.length = 0;
    const r = await press(s, plan, "e1");
    expect(r.ok).toBe(false);
    expect(r.epochChanged).toBe(true);
    expect(writes(s).map((w) => [w.route.replace(/cl_[0-9]+/, "{cl}"), w.epoch])).toEqual([
      ["POST /clusters", "e1"],
      ["POST /clusters/{cl}/first-keys", "e1"],
      ["POST /machines", "e1"],
    ]);
    const done = r.lines.filter((l) => l.state === "done").map((l) => l.label);
    expect(done).toEqual(["Cluster lab", "First key"]);
    const stopped = r.lines.find((l) => l.state === "failed")!;
    expect(stopped.detail).toBe(`not saved: ${EPOCH_CHANGED_ASIDE}.`);
    expect(plan.unsent).toEqual(["Machine cp-1", "Machine W_2", "Draft", "Imports", "Assignments"]);
  });

  test("an epoch stop before the first key drops the page's copy of the talosconfig, which nothing will send now", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.committed = (route) => {
      if (route === "POST /clusters") s.epoch = "e2";
    };
    expect(plan.document).toBeDefined();
    const r = await press(s, plan, "e1");
    expect(r.epochChanged).toBe(true);
    expect(plan.keyed).toBe(false);
    expect(plan.document).toBeUndefined();
    expect(plan.unsent).toEqual(["Machines", "Draft", "Imports", "Assignments"]);
  });

  test("the shell ends the reads of the press with the epoch moved: nothing more is sent, not even a write that would be refused, and the plan is retired", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.sends.length = 0;
    s.epochs.length = 0;
    let open = true;
    s.committed = (route) => {
      if (route.endsWith("/first-keys")) {
        open = false;
        s.epoch = "e2";
      }
    };
    const r = await press(s, plan, "e1", () => open);
    expect(r.ok).toBe(false);
    expect(r.epochChanged).toBe(true);
    expect(writes(s).map((w) => w.route.replace(/cl_[0-9]+/, "{cl}"))).toEqual(["POST /clusters", "POST /clusters/{cl}/first-keys"]);
    expect(r.lines.find((l) => l.state === "failed")!.detail).toBe("not saved: the page's reads ended.");
    expect(plan.document).toBeUndefined();
  });

  test("the shell ends the reads with the epoch unchanged (a revocation, a sign-out): the press stops quietly, says nothing of an epoch, and the plan can be run again", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.sends.length = 0;
    s.epochs.length = 0;
    let open = true;
    s.committed = (route) => {
      if (route.endsWith("/first-keys")) open = false;
    };
    const r = await press(s, plan, "e1", () => open);
    expect(r.ok).toBe(false);
    expect(r.epochChanged).toBe(false);
    expect(writes(s).map((w) => w.route.replace(/cl_[0-9]+/, "{cl}"))).toEqual(["POST /clusters", "POST /clusters/{cl}/first-keys"]);
    expect(stoppedSentence("Machine cp-1", r.epochChanged, false, plan.unsent)).toContain("Running it again");
    open = true;
    const again = await press(s, plan, "e1");
    expect(again.ok).toBe(true);
    expect(plan.epoch).toBe("e1");
  });

  test("a second press of the same plan sends under the epoch of the first, so the ids it holds are never sent under the new one; a new plan begins under the new epoch", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.committed = (route) => {
      if (route.endsWith("/first-keys")) s.epoch = "e2";
    };
    await press(s, plan, "e1");
    s.sends.length = 0;
    s.epochs.length = 0;
    const again = await press(s, plan, "e2");
    expect(again.ok).toBe(false);
    expect(again.epochChanged).toBe(true);
    expect(plan.epoch).toBe("e1");
    expect(writes(s).map((w) => w.epoch)).toEqual(["e1"]);
    s.committed = () => {};
    const fresh = await planOf(s);
    s.sends.length = 0;
    s.epochs.length = 0;
    const r = await press(s, fresh, "e2");
    expect(r.ok).toBe(true);
    expect(fresh.epoch).toBe("e2");
    expect(new Set(writes(s).map((w) => w.epoch))).toEqual(new Set(["e2"]));
  });

  test("a client that holds no epoch sends nothing and says so, and the press after it learns one pins the plan and runs", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.sends.length = 0;
    s.epochs.length = 0;
    let known: string | undefined;
    const current = () => known;
    let lines: Line[] = [];
    const first = await pressOnboarding(s.env(), plan, { current, valid: () => true }, (l) => (lines = l));
    expect(first).toEqual({ ok: false, epochChanged: false });
    expect(lines).toEqual([{ key: "epoch", label: "Epoch", state: "failed", detail: NO_EPOCH_YET }]);
    expect(writes(s)).toEqual([]);
    expect(plan.epoch).toBeUndefined();
    expect(plan.document).toBeDefined();
    // The page reads again and the client holds an epoch: the same plan runs, every write under it.
    known = "e1";
    const second = await pressOnboarding(s.env(), plan, { current, valid: () => true }, () => {});
    expect(second.ok).toBe(true);
    expect(plan.epoch).toBe("e1");
    expect(new Set(writes(s).map((w) => w.epoch))).toEqual(new Set(["e1"]));
  });

  test("a stop that only a read saw (the answer discarded under a new epoch) still says the epoch changed and retires the plan", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.clusters.set("cl_9", { id: "cl_9", name: "lab", talosClusterId: ID });
    const env: Env = { ...s.env(), read: async () => ((s.epoch = "e2"), { kind: "discarded" } as never) };
    const r = await pressOnboarding(env, plan, { current: () => s.epoch, valid: () => true }, () => {});
    expect(r.ok).toBe(false);
    expect(r.epochChanged).toBe(true);
    expect(plan.document).toBeUndefined();
  });

  test("a stop inside the imports names each import not finished, not only the steps after it", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.committed = (route) => {
      if (route === "POST /drafts") s.epoch = "e2";
    };
    const r = await press(s, plan, "e1");
    expect(r.epochChanged).toBe(true);
    expect(plan.unsent).toEqual(["Import cp-1", "Import W_2", "Assignments"]);
  });

  test("an import whose write was answered before the epoch moved is not described as unsent: the page says not finished", async () => {
    const s = new Server();
    const plan = await planOf(s);
    const base = s.env();
    const env: Env = { ...base, read: async (path: string) => (/^\/ingestions\/ing_/.test(path) ? ((s.epoch = "e2"), { kind: "discarded" } as never) : base.read(path)) };
    const r = await pressOnboarding(env, plan, { current: () => s.epoch, valid: () => true }, () => {});
    expect(r.epochChanged).toBe(true);
    expect(posts(s).filter((x) => x === "POST /ingestions")).toHaveLength(1);
    expect(stoppedSentence("Import cp-1", true, true, plan.unsent)).toContain("not finished: Import cp-1, Import W_2");
    expect(stoppedSentence("Import cp-1", true, true, plan.unsent)).not.toContain("not sent");
  });

  test("the shell keeps the page while it held the file: the sentence sends the person to the machines, never to a disabled button", () => {
    expect(stoppedSentence("Cluster lab", true, true, ["First key"], true)).toBe(
      "Stopped at Cluster lab. The installation's epoch changed after this onboarding began, so nothing more was sent under it (not finished: First key). Open the machines and connect the cluster again: choosing the file finds what is recorded and finishes the rest under the new epoch.",
    );
  });

  test("the page's sentence after an epoch stop says what is not finished and offers the file, never the run again", () => {
    expect(stoppedSentence("Machine cp-1", true, true, ["Draft", "Imports"])).toBe(
      "Stopped at Machine cp-1. The installation's epoch changed after this onboarding began, so nothing more was sent under it (not finished: Draft, Imports). Choosing the file again finds what is recorded and finishes the rest under the new epoch.",
    );
    expect(stoppedSentence("Imports", true, true, [])).not.toContain("not finished");
    expect(stoppedSentence("Draft", false, false, ["Imports"])).toBe("Stopped at Draft. Running it again finds what is recorded and finishes the rest.");
    expect(stoppedSentence("First key", false, true, undefined)).toBe("Stopped at First key. Running it again finds what is recorded and finishes the rest: choose the file again.");
  });
});

describe("Connect gives each imported machine an assignment that selects nothing (ginsys/bronzeward#1068)", () => {
  const empty = (s: Server) => s.sends.filter((x) => x.route.startsWith("PUT /drafts/") && x.route.includes("/assignments/"));

  test("one empty assignment per machine whose import was released, under the draft's current ETag each time", async () => {
    const s = new Server();
    const plan = await planOf(s);
    const { ok, lines } = await run(s, plan);
    expect(ok).toBe(true);
    // n3 did not answer: no machine, no import, no assignment.
    expect(empty(s)).toHaveLength(2);
    for (const w of empty(s)) expect(w.body).toEqual({ profiles: [], fragments: {} });
    expect(lines.filter((l) => l.key.startsWith("assignment:")).map((l) => [l.key, l.state])).toEqual([["assignment:n1", "done"], ["assignment:n2", "done"]]);
    expect(s.epochs.every((e) => e === undefined)).toBe(true);
  });

  test("a run again, from the same file, sends none: the draft holds each machine's entry, and the lines say they exist", async () => {
    const s = new Server();
    await run(s, await planOf(s));
    const before = empty(s).length;
    const again = await run(s, await planOf(s));
    expect(again.ok).toBe(true);
    expect(empty(s)).toHaveLength(before);
    expect(again.lines.filter((l) => l.key.startsWith("assignment:")).map((l) => l.state)).toEqual(["existing", "existing"]);
  });

  test("a machine that already holds an assignment head is never written over", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.heads = ["mch_2"]; // the fake numbers: cl_1, mch_2 (cp-1), mch_3 (W_2), drf_4
    const { ok, lines } = await run(s, plan);
    expect(ok).toBe(true);
    const written = empty(s).map((w) => w.route.split("/").at(-1));
    expect(written).toHaveLength(1);
    expect(written).not.toContain(s.heads[0]);
    expect(lines.filter((l) => l.key.startsWith("assignment:")).map((l) => l.state).sort()).toEqual(["done", "existing"]);
    // Only what the run wrote is said to select nothing: a machine that already had one is left as it is.
    const said = Object.fromEntries(lines.filter((l) => l.key.startsWith("assignment:")).map((l) => [l.state, l.detail]));
    expect(said["done"]).toContain("selects nothing");
    expect(said["existing"]).toContain("left as it is");
    expect(said["existing"]).not.toContain("selects nothing");
  });

  test("a machine whose import has not been released gets none: the Imports step stops first and the step is named as not finished", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.fail.set("POST /ingestions", refused(500, "internal-error"));
    const { ok } = await run(s, plan);
    expect(ok).toBe(false);
    expect(empty(s)).toHaveLength(0);
    expect(plan.unsent).toContain("Assignments");
  });

  test("a failed write stops the step with its line, and running again writes only what is missing", async () => {
    const s = new Server();
    const plan = await planOf(s);
    s.fail.set("PUT /drafts/drf_4/assignments/mch_3", refused(500, "internal-error")); // the fake numbers: cl_1, mch_2, mch_3, drf_4
    const first = await run(s, plan);
    expect(first.ok).toBe(false);
    expect(first.lines.find((l) => l.state === "failed")?.key).toMatch(/^assignment:/);
    const second = await run(s, plan);
    expect(second.ok).toBe(true);
    expect(s.drafts.values().next().value!.entries.filter((e) => e.kind === "assignment")).toHaveLength(2);
  });
});

describe("a context that lists several endpoints is tried in order, and a typed endpoint alone", () => {
  const LIST = ["10.0.0.1", "10.0.0.2", "10.0.0.3"];
  const several = named(LIST.join(", "));
  const unreachable = (endpoint: string): Outcome => unavailable({ title: "Talos is unavailable", detail: `the endpoint ${endpoint} did not answer` });
  // A server whose endpoints in `dead` answer as an unreachable one does, and which records each endpoint a discovery was sent to.
  const tryList = (dead: string[], answer?: (endpoint: string) => Outcome | undefined) => {
    const s = new Server();
    const asked: string[] = [];
    const env: Env = {
      ...s.env(),
      send: async (spec: WriteSpec) => {
        if (spec.path === "/discoveries") {
          const endpoint = (spec.body as { endpoint: string }).endpoint;
          asked.push(endpoint);
          const o = answer?.(endpoint) ?? (dead.includes(endpoint) ? unreachable(endpoint) : undefined);
          if (o !== undefined) {
            spec.released?.({} as never);
            return o;
          }
        }
        return s.env().send(spec);
      },
    };
    return { env, asked };
  };

  test("the cut keeps the whole list of text entries, in order", () => {
    expect(cutContext(several, undefined).endpoints).toEqual(LIST);
    expect(cutContext(named("10.0.0.1:50000, 7"), undefined).endpoints).toEqual(["10.0.0.1:50000"]);
  });

  // Every order of live and dead endpoints for a list of three: the page reads through the first live one and goes no further.
  test.each(Array.from({ length: 8 }, (_, mask) => mask))("live and dead, pattern %i", async (mask) => {
    const dead = LIST.filter((_, i) => ((mask >> i) & 1) === 1);
    const { env, asked } = tryList(dead);
    const r = await discoverCluster(env, several, {});
    const firstLive = LIST.find((e) => !dead.includes(e));
    if (firstLive === undefined) {
      expect(asked).toEqual(LIST);
      expect(r.ok).toBe(false);
      if (!r.ok) for (const e of LIST) expect(r.why).toContain(`the endpoint ${e} did not answer`);
      return;
    }
    expect(asked).toEqual(LIST.slice(0, LIST.indexOf(firstLive) + 1));
    expect(r.ok).toBe(true);
    if (r.ok) expect(r.plan.endpoint).toBe(firstLive);
  });

  test("an answer from every endpoint refused says that a key every node refuses reads the same", async () => {
    const { env } = tryList(LIST);
    const r = await discoverCluster(env, several, {});
    expect(r.ok).toBe(false);
    if (!r.ok) expect(r.why).toContain("the same answer as for an endpoint that does not answer");
  });

  // The sentence is about answers that read alike, so it is said only when at least two tries got the unreachable answer.
  test("the sentence about a key every node refuses is not said for entries that were not tried, or for one unreachable endpoint", async () => {
    const tail = "the same answer as for an endpoint that does not answer";
    const none = tryList([]);
    const allBad = await discoverCluster(none.env, named("bad/one, bad/two"), {});
    expect(allBad.ok).toBe(false);
    if (!allBad.ok) expect(allBad.why).not.toContain(tail);
    const one = tryList(["10.0.0.1"]);
    const oneDead = await discoverCluster(one.env, named("10.0.0.1, bad/entry"), {});
    expect(oneDead.ok).toBe(false);
    if (!oneDead.ok) expect(oneDead.why).not.toContain(tail);
  });

  test("one endpoint that fails keeps its one answer, with nothing about a list", async () => {
    const { env } = tryList(["10.0.0.1"]);
    const r = await discoverCluster(env, named("10.0.0.1"), {});
    expect(r.ok).toBe(false);
    if (!r.ok) expect(r.why).not.toContain("the same answer");
  });

  test("a typed endpoint is the only one tried, whatever the file lists", async () => {
    const { env, asked } = tryList(["10.9.9.9", ...LIST]);
    const r = await discoverCluster(env, several, { endpoint: "10.9.9.9" });
    expect(r.ok).toBe(false);
    expect(asked).toEqual(["10.9.9.9"]);
  });

  test.each([
    ["an endpoint that is no control plane", refused(422, "validation-failed", { rule: "first-key-endpoint-no-control-plane" })],
    ["an endpoint that does not answer", unavailable()],
  ])("%s moves on to the next endpoint", async (_what, o) => {
    const { env, asked } = tryList([], (e) => (e === "10.0.0.1" ? o : undefined));
    const r = await discoverCluster(env, several, {});
    expect(asked).toEqual(["10.0.0.1", "10.0.0.2"]);
    expect(r.ok).toBe(true);
  });

  // What every endpoint would answer the same way, or what is no statement about an endpoint, ends the loop at the first.
  test.each([
    ["a certificate that lacks the role", refused(422, "validation-failed", { rule: "first-key-role-insufficient" })],
    ["a first key the server cannot use", refused(422, "validation-failed", { rule: "first-key-unusable" })],
    ["a cluster with too many members", refused(422, "validation-failed", { rule: "too-many-members" })],
    ["a malformed request", refused(400, "invalid-request")],
    ["a certificate lifetime the deployment cannot cover", refused(503, "dependency-unavailable")],
    ["a sign-in that is gone", refused(401, "unauthenticated")],
    ["a defect of the server", refused(500, "internal-error")],
    ["an outcome that is unknown", { kind: "unknown", why: "the connection was lost", problem: null } as Outcome],
    ["a send that did not go", { kind: "not-done", why: "the page was left", problem: null } as Outcome],
  ])("%s stops at the first endpoint", async (_what, o) => {
    const { env, asked } = tryList([], () => o);
    const r = await discoverCluster(env, several, {});
    expect(r.ok).toBe(false);
    expect(asked).toEqual(["10.0.0.1"]);
  });

  test("a listed entry that is no endpoint is named and not sent", async () => {
    const { env, asked } = tryList(["10.0.0.1", "10.0.0.3"]);
    const r = await discoverCluster(env, named("10.0.0.1, bad/entry, 10.0.0.3"), {});
    expect(asked).toEqual(["10.0.0.1", "10.0.0.3"]);
    expect(r.ok).toBe(false);
    if (!r.ok) expect(r.why).toMatch(/bad\/entry.*not tried/);
  });

  test("a single listed entry that is no endpoint is named too, and nothing is sent", async () => {
    const { env, asked } = tryList([]);
    const r = await discoverCluster(env, named("bad/entry"), {});
    expect(asked).toEqual([]);
    expect(r.ok).toBe(false);
    if (!r.ok) expect(r.why).toMatch(/bad\/entry.*not tried/);
  });

  // What the page says where a file or a try gives nothing to act on (ginsys/bronzeward#1674).
  const FORM = "Give one IP address or DNS name, for example 10.55.0.2 (an IPv6 address in square brackets), with no https:// and no list.";
  const FIX_LIST = `${FORM} Type one in Talos endpoint, or correct the talosconfig.`;
  const CAUSE = "One possible cause is a closed network: the Bronzeward server must reach the machines on TCP port 50000, and also on the endpoint's port where it names another.";
  // The server's own refusal of an endpoint (internal/api/discover.go).
  const NOT_AN_ENDPOINT = refused(400, "invalid-request", { detail: "endpoint must be an IP literal (an IPv6 literal in brackets) or a DNS name, with an optional port from 1 to 65535" });
  const tried = async (text: string, endpoint: string, dead: string[] = [], answer?: (endpoint: string) => Outcome | undefined) => {
    const { env, asked } = tryList(dead, answer);
    const r = await discoverCluster(env, text, { endpoint });
    return { why: r.ok ? "" : r.why, asked, reference: r.ok ? undefined : r.reference };
  };

  test("a typed value the page holds back is named, with the form an endpoint takes", async () => {
    const r = await tried(several, "https://10.55.0.2");
    expect(r.why).toBe(`The endpoint you typed, https://10.55.0.2, cannot be an endpoint, so it was not tried. ${FORM}`);
    expect(r.asked).toEqual([]);
  });

  test("a value the server refuses is named, with the form, and keeps its reference", async () => {
    const r = await tried(several, "10.55.0.2,10.55.0.3", [], () => NOT_AN_ENDPOINT);
    expect(r.why).toBe(`The server refused the endpoint you typed, 10.55.0.2,10.55.0.3. ${FORM}`);
    expect(r.reference?.status).toBe(400);
  });

  test("a listed value is named as the talosconfig's, refused by the server or held back", async () => {
    const refusedOne = await tried(named("10.0.0.1:0, 10.0.0.2"), "", [], (e) => (e === "10.0.0.1:0" ? NOT_AN_ENDPOINT : undefined));
    expect(refusedOne.why).toBe(`No endpoint gave the cluster. 10.0.0.1:0: the talosconfig lists it, and the server refused it as an endpoint. ${FIX_LIST}`);
    const held = await tried(named("bad/entry"), "");
    expect(held.why).toBe(`No endpoint gave the cluster. bad/entry: the talosconfig lists it, but it cannot be an endpoint, so it was not tried. ${FIX_LIST}`);
  });

  // A person can paste a URL that holds a password: nothing before an at sign is printed.
  test("a refused value is printed without what stands before an at sign", async () => {
    for (const [text, typed] of [[several, "https://admin:s3cret@10.55.0.2"], [several, "admin@s3cret@10.55.0.2"], [named("admin:s3cret@10.55.0.2"), ""]] as const) {
      const r = await tried(text, typed);
      expect(r.why).toContain("…@10.55.0.2");
      expect(r.why).not.toMatch(/s3cret|admin/);
    }
    expect(endpointNote(talosconfig(), "", "https://admin:s3cret@10.55.0.2")).toBe(`…@10.55.0.2 cannot be an endpoint, so the page will not try it. ${FORM}`);
  });

  // A query or a fragment can hold a password too, and a password can hold either mark.
  test("a refused value is printed without its query or fragment", async () => {
    for (const [typed, shown] of [
      ["https://10.55.0.2/?password=s3cret", "https://10.55.0.2/?…"],
      ["https://10.55.0.2#s3cret", "https://10.55.0.2#…"],
      ["https://admin:s3?cret@10.55.0.2", "…"],
      ["https://10.55.0.2/?password=a@s3cret", "…"],
    ] as const) {
      const r = await tried(several, typed);
      expect(r.why).toBe(`The endpoint you typed, ${shown}, cannot be an endpoint, so it was not tried. ${FORM}`);
      expect(endpointNote(talosconfig(), "", typed)).toBe(`${shown} cannot be an endpoint, so the page will not try it. ${FORM}`);
    }
  });

  test("one endpoint that does not answer names a closed network as one possible cause, and the other cause", async () => {
    const r = await tried(several, "10.55.0.2", ["10.55.0.2"]);
    expect(r.why.endsWith(` ${CAUSE} The server cannot tell that apart from a machine that refuses the key.`)).toBe(true);
  });

  test("a list that does not answer names the possible cause once, after the sentence about a refused key", async () => {
    const r = await tried(several, "", LIST);
    expect(r.why.endsWith(`so read each answer above. ${CAUSE}`)).toBe(true);
    expect(r.why.split(CAUSE)).toHaveLength(2);
  });

  test("an endpoint that is no control plane names no network cause", async () => {
    const r = await tried(several, "", [], () => refused(422, "validation-failed", { rule: "first-key-endpoint-no-control-plane" }));
    expect(r.why).not.toContain("closed network");
  });

  test("the page names each endpoint as it tries it, with its place in the list", async () => {
    const { env } = tryList(LIST);
    const seen: [string, number, number][] = [];
    await discoverCluster(env, several, { onTry: (endpoint, n, of) => seen.push([endpoint, n, of]) });
    expect(seen).toEqual([["10.0.0.1", 1, 3], ["10.0.0.2", 2, 3], ["10.0.0.3", 3, 3]]);
  });

  test("a stop during a try sends nothing further, and says so", async () => {
    const { env, asked } = tryList(LIST);
    let stop = false;
    const r = await discoverCluster(env, several, { onTry: () => { stop = true; }, stopped: () => stop });
    expect(asked).toEqual(["10.0.0.1"]);
    expect(r.ok).toBe(false);
    if (!r.ok) expect(r.why.startsWith("Stopped before trying the other endpoints.")).toBe(true);
  });
});

// The list through the real write layer, which repeats a 503 talos-access-unavailable and ends it `not-done`, never `refused`.
describe("a list of endpoints through the real write layer", () => {
  const LIST = ["10.0.0.1", "10.0.0.2", "10.0.0.3"];
  const NAME = "lb.example.test";
  // A client whose discovery of each endpoint in `dead` is answered 503 talos-access-unavailable at every attempt, and which
  // answers the others with the cluster; `attempts` counts what was sent to each endpoint.
  const layer = (dead: string[]) => {
    const writes = new Writes(() => "p", async () => {});
    const attempts: Record<string, number> = {};
    writes.client = {
      currentEpoch: "e1",
      attempt: async (m: string, _path: string, _h: unknown, body: string) => {
        const headers = new Headers({ "Bronzeward-Epoch": "e1" });
        // The read a repeat makes to confirm the epoch.
        if (m === "GET") return { status: 200, headers, data: {} };
        const endpoint = (JSON.parse(body) as { endpoint: string }).endpoint;
        attempts[endpoint] = (attempts[endpoint] ?? 0) + 1;
        if (dead.includes(endpoint)) return { status: 503, headers, data: problem(503, "talos-access-unavailable", { title: "Talos is unavailable", detail: `the endpoint ${endpoint} did not answer` }) };
        return { status: 201, headers, data: DISCOVERY };
      },
    } as unknown as Client;
    return { env: { send: sender(writes, () => true) } as unknown as Env, attempts };
  };

  test("the first endpoint dead and the second live: the second is tried, and the dead one is sent once", async () => {
    const { env, attempts } = layer([LIST[0]!]);
    const r = await discoverCluster(env, named(LIST.join(", ")), {});
    expect(r.ok).toBe(true);
    if (r.ok) expect(r.plan.endpoint).toBe(LIST[1]);
    expect(attempts).toEqual({ [LIST[0]!]: 1, [LIST[1]!]: 1 });
  });

  test("every endpoint of the list dead: each is sent once and named with its own answer", async () => {
    const { env, attempts } = layer(LIST);
    const r = await discoverCluster(env, named(LIST.join(", ")), {});
    expect(r.ok).toBe(false);
    expect(attempts).toEqual({ [LIST[0]!]: 1, [LIST[1]!]: 1, [LIST[2]!]: 1 });
    if (!r.ok) {
      for (const e of LIST) expect(r.why).toContain(`the endpoint ${e} did not answer`);
      expect(r.why).toContain("the same answer as for an endpoint that does not answer");
      expect(r.why).not.toContain("every attempt");
    }
  });

  test("a typed endpoint, or a list of one, keeps the write layer's four attempts, and a name gets its hint", async () => {
    for (const run of [(env: Env) => discoverCluster(env, named(LIST.join(", ")), { endpoint: NAME }), (env: Env) => discoverCluster(env, named(NAME), {})]) {
      const { env, attempts } = layer([NAME]);
      const r = await run(env);
      expect(r.ok).toBe(false);
      expect(attempts).toEqual({ [NAME]: 4 });
      if (!r.ok) {
        expect(r.why.startsWith("The server could not work with Talos for this machine or cluster.")).toBe(true);
        expect(r.why).toContain(` The endpoint ${NAME} is a name: the nodes' certificates may not list it.`);
        expect(r.why).not.toContain("every attempt");
      }
    }
  });
});

// A discovery whose answer was lost is held and repeated as the same write; a repeat that changes between a list try and a typed
// endpoint takes the retry policy of the repeat, not of the first send.
describe("the page's send keeps the retry policy of each send of a held discovery", () => {
  const discovery = (once: boolean): WriteSpec => ({ method: "POST", path: "/discoveries", resource: "/clusters", body: { kind: "talosconfig", endpoint: "10.0.0.1" }, released: () => {}, ...(once && { once: true as const }) });
  // One shared write layer whose every discovery send is lost; `posts` counts the sends.
  const lost = () => {
    const writes = new Writes(() => "p", async () => {});
    const counted = { posts: 0 };
    writes.client = {
      currentEpoch: "e1",
      attempt: async (m: string) => {
        if (m === "GET") return { status: 200, headers: new Headers({ "Bronzeward-Epoch": "e1" }), data: {} };
        counted.posts++;
        return undefined;
      },
    } as unknown as Client;
    return { send: sender(writes, () => true), counted };
  };

  test("a list try that was lost, then the same endpoint typed: the typed send makes its four attempts", async () => {
    const { send, counted } = lost();
    expect((await send(discovery(true))).kind).toBe("unknown");
    expect(counted.posts).toBe(1);
    expect((await send(discovery(false))).kind).toBe("unknown");
    expect(counted.posts).toBe(1 + 4);
  });

  test("a typed endpoint that was lost, then the same endpoint as a list try: the list send makes one attempt", async () => {
    const { send, counted } = lost();
    expect((await send(discovery(false))).kind).toBe("unknown");
    expect(counted.posts).toBe(4);
    expect((await send(discovery(true))).kind).toBe("unknown");
    expect(counted.posts).toBe(4 + 1);
  });
});

// A 401 on a list try renews the sign-in, and the same endpoint is sent once more; the list then goes on as after a first send.
describe("a list try answered 401 through the real write layer", () => {
  const LIST = ["10.0.0.1", "10.0.0.2"];
  // A client whose discovery of the first endpoint is answered by `first` in turn (a number is a status), the second always with the cluster.
  const layer = (first: (200 | 401)[]) => {
    const waits: number[] = [];
    const writes = new Writes(() => "p", async (ms) => void waits.push(ms));
    const attempts: Record<string, number> = {};
    let renewals = 0;
    let ended = 0;
    writes.client = {
      currentEpoch: "e1",
      renew: async () => (renewals++, true),
      endWrites: () => void ended++,
      attempt: async (m: string, _path: string, _h: unknown, body: string) => {
        const headers = new Headers({ "Bronzeward-Epoch": "e1" });
        if (m === "GET") return { status: 200, headers, data: {} };
        const endpoint = (JSON.parse(body) as { endpoint: string }).endpoint;
        attempts[endpoint] = (attempts[endpoint] ?? 0) + 1;
        if (endpoint === LIST[0] && first.shift() === 401) return { status: 401, headers: new Headers(), data: problem(401, "unauthenticated") };
        return { status: 201, headers, data: { ...DISCOVERY, endpoint } };
      },
    } as unknown as Client;
    return { env: { send: sender(writes, () => true) } as unknown as Env, attempts, waits, renewals: () => renewals, ended: () => ended };
  };

  test("the first endpoint answered 401 once is sent twice, gives the cluster, and the second is not sent; the 1 s wait is the only wait", async () => {
    const { env, attempts, waits, renewals } = layer([401, 200]);
    const r = await discoverCluster(env, named(LIST.join(", ")), {});
    expect(r.ok).toBe(true);
    if (r.ok) expect(r.plan.endpoint).toBe(LIST[0]);
    expect(attempts).toEqual({ [LIST[0]!]: 2 });
    expect(renewals()).toBe(1);
    expect(waits).toEqual([1000]);
  });

  test("the first endpoint answered 401 again after the renewal ends the list as a lost sign-in, and the second is not sent", async () => {
    const { env, attempts, ended } = layer([401, 401]);
    const r = await discoverCluster(env, named(LIST.join(", ")), {});
    expect(r.ok).toBe(false);
    expect(attempts).toEqual({ [LIST[0]!]: 2 });
    expect(ended()).toBe(1);
    if (!r.ok) expect(r.reference?.status).toBe(401);
  });
});

// A member whose own address the discovery could not tell from one the members share (ginsys/bronzeward#1356): the
// page asks for the address, and a press records the machine, and tries the first key, at the one chosen.
describe("a member whose own address is not told apart", () => {
  const VIP = "10.0.0.7";
  const uncertain = () => ({
    ...DISCOVERY,
    members: [
      { ...MEMBERS[0]!, address: VIP, addressUncertain: true, addresses: [{ address: VIP, answered: true }, { address: "10.0.0.1", answered: true }] },
      MEMBERS[1]!,
    ],
  });

  test("nothing is sent while the member has no chosen address, and the line names it", async () => {
    const s = new Server();
    s.discovery = uncertain();
    const p = await planOf(s);
    const before = s.requests.length;
    const { ok, lines } = await run(s, p);
    expect(ok).toBe(false);
    expect(s.requests.length).toBe(before);
    expect(lines.map((l) => [l.key, l.state])).toEqual([["machine-address", "failed"]]);
    expect(lines[0]!.detail).toContain("cp-1");
    expect(p.unsent).toContain("Cluster");
  });

  test("the chosen address is the machine's endpoint and the first key's, never the suggestion", async () => {
    const s = new Server();
    s.discovery = uncertain();
    const p = await planOf(s);
    p.chosen["n1"] = "10.0.0.1";
    const { ok } = await run(s, p);
    expect(ok).toBe(true);
    const bodies = (route: string) => s.sends.filter((x) => x.route === route).map((x) => x.body as { talosEndpoint?: string; endpoint?: string });
    expect(bodies("POST /machines").map((b) => b.talosEndpoint)).toEqual(["10.0.0.1", "10.0.0.2"]);
    expect(bodies(`POST /clusters/${p.cluster!}/first-keys`).map((b) => b.endpoint)).toEqual(["10.0.0.1"]);
  });

  test("a member that is told apart carries the first key before one that gives only a suggestion", async () => {
    const s = new Server();
    const found = uncertain();
    s.discovery = { ...found, members: [...found.members, { ...MEMBERS[0]!, nodeId: "n4", hostname: "cp-4", address: "10.0.0.4", smbiosUuid: "" }] };
    const p = await planOf(s);
    p.chosen["n1"] = "10.0.0.1";
    expect((await run(s, p)).ok).toBe(true);
    expect(s.sends.filter((x) => x.route.endsWith("/first-keys")).map((x) => (x.body as { endpoint: string }).endpoint)).toEqual(["10.0.0.4"]);
  });

  test("a machine recorded at another address is said to differ, and nothing is written to it", async () => {
    const s = new Server();
    expect((await run(s, await planOf(s))).ok).toBe(true);
    const machine = [...s.machines.values()].find((m) => m.key === MEMBERS[0]!.smbiosUuid)!;
    expect(machine.talosEndpoint).toBe("10.0.0.1");
    s.discovery = { ...DISCOVERY, members: [{ ...MEMBERS[0]!, address: VIP }, MEMBERS[1]!] };
    const writes = s.sends.length;
    const { ok, lines } = await run(s, await planOf(s));
    expect(ok).toBe(true);
    expect(lines.find((l) => l.key === "machine:n1")).toMatchObject({ state: "existing", detail: `recorded at 10.0.0.1; this run read ${VIP} as its own address. Nothing was changed.` });
    expect(lines.find((l) => l.key === "machine:n2")!.detail).toBeUndefined();
    expect(s.sends.slice(writes).filter((x) => x.route.startsWith("PUT /machines"))).toEqual([]);
    expect(machine.talosEndpoint).toBe("10.0.0.1");
  });

  // The server stores an endpoint as host:port with the default port 50000, so an unchanged machine is read back
  // as "10.0.0.1:50000" or "[fd00::1]:50000" and the address the discovery reads is the bare one (red when the forms
  // are compared as written).
  // An IPv4-mapped IPv6 host is the same address as its IPv4 form, in either direction (ginsys/bronzeward#1382).
  test.each([["10.0.0.1", "10.0.0.1:50000"], ["fd00::1", "[fd00::1]:50000"], ["10.0.0.1", "[::ffff:10.0.0.1]:50000"], ["::ffff:10.0.0.1", "10.0.0.1:50000"]])("a machine stored as host:port is no difference from the address %s", async (address, stored) => {
    const s = new Server();
    s.discovery = { ...DISCOVERY, members: [{ ...MEMBERS[0]!, address }, MEMBERS[1]!] };
    expect((await run(s, await planOf(s))).ok).toBe(true);
    const machine = [...s.machines.values()].find((m) => m.key === MEMBERS[0]!.smbiosUuid)!;
    machine.talosEndpoint = stored;
    const { ok, lines } = await run(s, await planOf(s));
    expect(ok).toBe(true);
    expect(lines.find((l) => l.key === "machine:n1")).toMatchObject({ state: "existing" });
    expect(lines.find((l) => l.key === "machine:n1")!.detail).toBeUndefined();
  });

  test("another port is a difference", async () => {
    const s = new Server();
    expect((await run(s, await planOf(s))).ok).toBe(true);
    [...s.machines.values()].find((m) => m.key === MEMBERS[0]!.smbiosUuid)!.talosEndpoint = "10.0.0.1:50001";
    const { lines } = await run(s, await planOf(s));
    expect(lines.find((l) => l.key === "machine:n1")!.detail).toContain("recorded at 10.0.0.1:50001");
  });

  test("a mapped form of another address is a difference", async () => {
    const s = new Server();
    expect((await run(s, await planOf(s))).ok).toBe(true);
    [...s.machines.values()].find((m) => m.key === MEMBERS[0]!.smbiosUuid)!.talosEndpoint = "[::ffff:10.0.0.7]:50000";
    const { lines } = await run(s, await planOf(s));
    expect(lines.find((l) => l.key === "machine:n1")!.detail).toContain("recorded at [::ffff:10.0.0.7]:50000");
  });
});
