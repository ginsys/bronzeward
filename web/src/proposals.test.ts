// @vitest-environment happy-dom
// The page "Settings your machines share" (ginsys/bronzeward#1385, operator experience §5.11): what it says before anything is
// ticked, when Accept is off and why, what one press sends, what each refusal says, and that the text is dropped on leaving.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { proposalsId, proposalsPath } from "./proposal-paths.ts";
import { ProposalsPage } from "./proposals.tsx";
import { Client } from "./request.ts";
import { view } from "./resources.tsx";
import { ShellContext, type Role } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const id = (prefix: string, c: string) => `${prefix}_${c.repeat(25)}a`;
const CL = id("cl", "c");
const [CP1, CP2, W1, W2, W3] = ["a", "b", "d", "e", "f"].map((c) => id("mch", c)) as [string, string, string, string, string];
const DRF = id("drf", "k"), OLD = id("drf", "l");

const machine = (mid: string, name: string, role: string) => ({ id: mid, cluster: CL, name, role, talosEndpoint: "192.0.2.9:50000", hardware: { talosNodeId: name, smbiosUuid: null }, platform: "metal", applied: null });
const DOC = 'machine:\n  sysctls:\n    vm.max_map_count: "262144"\n    net.core.somaxconn: "1024"\n';
const proposal = (name: string, layer: string, role: string | null, machines: string[], more: Record<string, unknown> = {}) =>
  ({ name, layer, role, document: DOC, covers: machines.map((m) => ({ machine: m, verdict: "same" })), leftOut: [], ...more });
const FINGERPRINT = "f".repeat(64);
const answer = () => ({
  cluster: CL, fingerprint: FINGERPRINT,
  proposals: [
    proposal("shared-settings", "cluster", null, [CP1, CP2, W1, W2], { leftOut: [{ machine: W3, verdict: "not-same", differences: [{ kind: "", name: "", path: "/machine/sysctls" }] }] }),
    proposal("worker-settings", "role", "worker", [W1, W2]),
  ],
  leftOut: [{ machine: W3, reason: "no-applied" }],
  notOffered: [{ name: "controlplane-settings", layer: "role", role: "controlplane", why: "nothing-common", leftOut: [] }],
});

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
let etags: Record<string, string>;
let sent: { method: string; path: string; body: unknown; headers: Record<string, string> }[];
let answers: Response[];
let writes: Writes;
let reads: Reads;
let reread: number;
let draftsRead: number;
// While set, a read of the draft list waits for it.
let draftsGate: Promise<void> | undefined;
// Whether Accept was off on the page as each read of the draft list began: undefined before the button is there.
let offAtDraftsRead: (boolean | undefined)[];

const read = async (path: string) => {
  if (path === `/clusters/${CL}/proposals`) reread++;
  if (path === "/drafts" || path.startsWith("/drafts?")) {
    draftsRead++;
    offAtDraftsRead.push([...box.querySelectorAll("button")].find((b) => b.textContent === "Accept")?.disabled);
    await draftsGate;
  }
  return path in served ? { kind: "ok", data: served[path], ...(path in etags ? { etag: etags[path] } : {}) } : { kind: "refused", status: 404, problem: null };
};
const pageReads = () => ({ client: { read }, settle: (res: unknown, set: (r: unknown) => void) => (set(res), false), undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED" }) as unknown as Reads;
const settle = async () => {
  for (let i = 0; i < 8; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 5))));
};
const WARDEN: Role[] = ["viewer", "author", "publisher", "warden"];
const mount = async (roles: Role[] = WARDEN) => {
  await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, mode: "normal" } }, h(ReadsProvider, { value: reads }, h(ProposalsPage, { id: CL }))))));
  await settle();
};

const json = (status: number, body: unknown, headers: Record<string, string> = {}, type = "application/json") =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": "e1", ...headers } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, {}, "application/problem+json");
const made = () => json(201, { id: DRF, cluster: CL, title: "Share settings of lab-a", state: "open", entries: [] }, { ETag: '"d1"' });
const accepted = () => json(200, { draft: DRF, entries: [] }, { ETag: '"d2"' });

const box1 = (name: string) => box.querySelector<HTMLInputElement>(`input[name="${name}"]`)!;
const tick = (name: string) => box.querySelector<HTMLInputElement>(`input[type="checkbox"][value="${name}"]`)!;
const click = async (el: HTMLElement) => {
  await act(async () => el.click());
  await settle();
};
const type = async (el: HTMLInputElement, value: string) => {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await settle();
};
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label)!;
const text = (testid: string) => box.querySelector(`[data-testid="${testid}"]`)?.textContent;
const writesSent = () => sent.filter((s) => s.method !== "GET");

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  [sent, answers, etags, reread, draftsRead] = [[], [], {}, 0, 0];
  [draftsGate, offAtDraftsRead] = [undefined, []];
  reads = pageReads();
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "lab-a", endpoint: "https://10.5.0.1:6443", contract: "v1.14" },
    [`/machines?cluster=${CL}`]: { items: [machine(CP1, "cp-1", "controlplane"), machine(CP2, "cp-2", "controlplane"), machine(W1, "worker-1", "worker"), machine(W2, "worker-2", "worker"), machine(W3, "worker-3", "worker")] },
    "/drafts": { items: [{ id: OLD, cluster: CL, title: "kept", state: "open", entries: [{ kind: "fragment" }] }] },
    [`/clusters/${CL}/proposals`]: answer(),
  };
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).replace("/api/v1", "");
    if (path === "/identity") return json(200, { mode: "normal" });
    sent.push({ method: init?.method ?? "GET", path, body: init?.body === undefined ? undefined : JSON.parse(String(init.body)), headers: Object.fromEntries(Object.entries((init?.headers ?? {}) as Record<string, string>).map(([k, v]) => [k.toLowerCase(), v])) });
    return answers.shift()!;
  });
  writes = new Writes(() => "p", async () => {});
  writes.client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the page as it opens", () => {
  test("says what was compared and that nothing changes until accept, publish and apply", async () => {
    await mount();
    expect(text("proposals-intro")).toBe("Bronzeward compared the imported configuration of 5 machines of lab-a and found settings that repeat. Each proposal below moves them into a fragment and takes them out of those machines' imported configuration. Nothing changes until you accept, publish and apply.");
  });
  test("names each proposal, whom it is for, how many settings, the machines it covers and the two notes beside them", async () => {
    await mount();
    const panels = [...box.querySelectorAll('[data-testid="proposal"]')];
    expect(panels).toHaveLength(2);
    expect(panels[0]!.querySelector("h3")!.textContent).toBe("Common to all machines");
    expect(box1("name-shared-settings").value).toBe("shared-settings");
    expect(panels[0]!.textContent).toContain("2 settings.");
    expect(panels[1]!.querySelector("h3")!.textContent).toBe("Common to workers");
    expect(panels[1]!.textContent).toContain("2 settings.");
    expect(panels[0]!.querySelector('[data-testid="proposal-covers"]')!.textContent).toBe(["cp-1", "cp-2", "worker-1", "worker-2"].map((n) => `${n}: Projected: the same configuration as the release applied to it.`).join(""));
    expect(panels[0]!.querySelector('[data-testid="shared-note"]')!.textContent).toMatch(/^Accepting makes these settings a fragment, which everyone who can read fragments can read\./);
    expect(panels[0]!.querySelector('[data-testid="projected-note"]')!.textContent).toMatch(/^Projected means Bronzeward compared the texts as the proposal would leave them/);
  });
  test("ticks nothing, and Accept is off with its reason", async () => {
    await mount();
    expect([...box.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')].filter((c) => c.checked)).toHaveLength(0);
    expect(button("Accept").disabled).toBe(true);
    expect(text("accept-off")).toBe("To accept: tick at least one proposal.");
  });
  test("says why a machine is left out, and the places a not-same machine differs at", async () => {
    await mount();
    const left = box.querySelector('[data-testid="proposal-left-out"]')!.textContent!;
    expect(left).toBe("worker-3: This machine would get different settings: the machine configuration document, machine › sysctls.");
    expect(text("group-not-offered")).toContain("No setting is shared");
    expect(text("proposals-stays")).toContain("This machine has no applied configuration yet.");
  });
  // ginsys/bronzeward#1541: four blocks, in the owner's words and order, each with the machines it covers.
  test("shows four blocks in order: common to all machines, to control planes, to workers, and what stays on each machine", async () => {
    await mount();
    const blocks = [...box.querySelectorAll('[data-testid="proposal"], [data-testid="group-not-offered"], [data-testid="proposals-stays"]')];
    expect(blocks.map((b) => b.querySelector("h3")!.textContent)).toEqual(["Common to all machines", "Common to control planes", "Common to workers", "What stays on each machine"]);
    // The group with no proposal says why and covers no machine; the others name the machines they cover.
    expect(blocks[1]!.textContent).toContain("No setting is shared");
    expect(blocks[0]!.querySelector('[data-testid="proposal-covers"]')!.textContent).toContain("cp-1");
    expect(blocks[2]!.querySelector('[data-testid="proposal-covers"]')!.textContent).toMatch(/^worker-1: .*worker-2: /);
  });
  test("a proposal and a not-offered group of two groups this console does not know are both shown, and a machine only the answer names has its row", async () => {
    const a = answer() as { proposals: unknown[]; notOffered: unknown[]; leftOut: unknown[] };
    a.proposals.push(proposal("odd-settings", "role", "gpu", [W1, W2]));
    a.notOffered.push({ name: "other-settings", layer: "role", role: "storage", why: "one-machine", leftOut: [] });
    a.leftOut.push({ machine: id("mch", "z"), reason: "no-applied" });
    served[`/clusters/${CL}/proposals`] = a;
    await mount();
    expect(text("group-not-offered")).toContain("No setting is shared");
    expect([...box.querySelectorAll('[data-testid="group-not-offered"]')].map((e) => e.textContent).join("")).toContain("Only one machine");
    expect(box.querySelectorAll('[data-testid="proposal"]')).toHaveLength(3);
    expect(box.querySelectorAll('[data-testid="proposals-stays"] tbody tr')).toHaveLength(6);
  });
  test("what stays on each machine is read only, one row for each machine of the cluster, from what the server served", async () => {
    await mount();
    const stays = box.querySelector('[data-testid="proposals-stays"]')!;
    expect(stays.querySelector("input, button, textarea")).toBeNull();
    const rows = [...stays.querySelectorAll("tbody tr")].map((r) => [...r.children].map((c) => c.textContent));
    expect(rows.map((r) => r[0])).toEqual(["cp-1", "cp-2", "worker-1", "worker-2", "worker-3"]);
    expect(rows[0]![1]).toBe("Common to all machines");
    expect(rows[2]![1]).toBe("Common to all machines, Common to workers");
    expect(rows[2]![2]).toBe("Everything else in its imported configuration stays on the machine.");
    expect(rows[4]![1]).toBe("none");
    expect(rows[4]![2]).toContain("This machine has no applied configuration yet.");
    expect(rows[4]![2]).toContain("All of its imported configuration stays on the machine.");
  });
  test("with the machine names unread the fourth block still says what stays, and names no machine", async () => {
    delete served[`/machines?cluster=${CL}`];
    await mount();
    const stays = box.querySelector('[data-testid="proposals-stays"]')!;
    expect(stays.querySelectorAll("tbody tr").length).toBeGreaterThan(0);
    expect(stays.textContent).not.toMatch(/\b(mch|cl|drf)_[a-z0-9]{20,}/);
    expect(stays.textContent).toContain("a machine");
  });
  test("shows no identifier of a machine, a cluster or a draft", async () => {
    await mount();
    expect(box.textContent).not.toMatch(/\b(mch|cl|drf)_[a-z0-9]{20,}/);
  });
  test("with the machine names unread it shows each proposal with the count of machines it covers and leaves out, and no identifier, and says why Accept is off", async () => {
    delete served[`/machines?cluster=${CL}`];
    await mount();
    const panels = [...box.querySelectorAll('[data-testid="proposal"]')];
    expect(panels).toHaveLength(2);
    expect(panels[0]!.querySelector('[data-testid="proposal-covers-count"]')!.textContent).toBe("It covers 4 machines and leaves out 1 machine.");
    expect(panels[1]!.querySelector('[data-testid="proposal-covers-count"]')!.textContent).toBe("It covers 2 machines.");
    expect(panels[0]!.querySelector('[data-testid="proposal-covers"]')).toBeNull();
    expect(box.textContent).not.toMatch(/\b(mch|cl|drf)_[a-z0-9]{20,}/);
    expect(text("machines-unread")).toBe("The machine names could not be read, so no machine is named below.");
    expect(text("proposals-intro")).toMatch(/^Bronzeward compared the imported configuration of the machines of lab-a and found settings that repeat\./);
    await click(tick("shared-settings"));
    expect(button("Accept").disabled).toBe(true);
    expect(text("accept-off")).toBe("To accept: the machine names could not be read; read them again.");
  });
  test("reading the machine names again, once they can be read, names the machines and turns the sentence off", async () => {
    delete served[`/machines?cluster=${CL}`];
    await mount();
    served[`/machines?cluster=${CL}`] = { items: [machine(CP1, "cp-1", "controlplane"), machine(CP2, "cp-2", "controlplane"), machine(W1, "worker-1", "worker"), machine(W2, "worker-2", "worker"), machine(W3, "worker-3", "worker")] };
    await click(button("Read the machine names again"));
    expect(text("machines-unread")).toBeUndefined();
    expect(box.querySelector('[data-testid="proposal-covers"]')!.textContent).toContain("cp-1");
    await click(tick("shared-settings"));
    expect(button("Accept").disabled).toBe(false);
  });
  test("with the draft list unread it shows the proposals with their machines, turns only the draft choice off with its reason, and Accept off", async () => {
    delete served["/drafts"];
    await mount();
    expect(box.querySelectorAll('[data-testid="proposal"]')).toHaveLength(2);
    expect(box.querySelector('[data-testid="proposal-covers"]')!.textContent).toContain("cp-1");
    expect(text("draft-choice-off")).toBe("The draft choice is off: the drafts could not be read.");
    await click(tick("shared-settings"));
    expect(button("Accept").disabled).toBe(true);
    expect(text("accept-off")).toBe("To accept: the drafts could not be read; read them again.");
    served["/drafts"] = { items: [] };
    await click(button("Read the drafts again"));
    expect(text("draft-choice-off")).toBeUndefined();
    expect(button("Accept").disabled).toBe(false);
  });
  test("keeps the text of a proposal off the page until asked, and drops it when the page ends", async () => {
    await mount();
    expect(box.querySelector('[data-testid="proposal-text"]')).toBeNull();
    // Drawn once the text is parsed, which can take longer than settle waits.
    await click(await vi.waitFor(() => button("Show raw text") ?? expect.fail("the text is not parsed yet"), 5000));
    expect(box.querySelector<HTMLTextAreaElement>('[data-testid="proposal-text"]')!.readOnly).toBe(true);
    await act(async () => void window.dispatchEvent(new Event("pagehide")));
    expect(box.textContent).not.toContain("vm.max_map_count");
  });
  test("says that nothing can be proposed, or that no setting repeats", async () => {
    served[`/clusters/${CL}/proposals`] = { cluster: CL, fingerprint: FINGERPRINT, proposals: [], leftOut: [], notOffered: [{ name: "n", layer: "cluster", role: null, why: "nothing-common", leftOut: [] }] };
    await mount();
    expect(text("proposals-none")).toBe("No setting repeats on enough machines.");
    served[`/clusters/${CL}/proposals`] = { cluster: CL, fingerprint: FINGERPRINT, proposals: [], leftOut: [], notOffered: [{ name: "n", layer: "cluster", role: null, why: "too-large", leftOut: [] }] };
    await act(async () => root.unmount());
    root = createRoot(box);
    await mount();
    expect(text("proposals-none")).toBe("Nothing can be proposed now.");
  });
});

describe("the read", () => {
  test("is not sent again when the shell draws the page again with a new failure function, as it does on each of its renders", async () => {
    await mount();
    expect(reread).toBe(1);
    for (let i = 0; i < 3; i++) {
      reads = { ...reads, failure: () => "FAILED AGAIN" };
      await mount();
    }
    expect(reread).toBe(1);
    expect(text("proposals-intro")).toMatch(/^Bronzeward compared/);
  });
});

describe("who may accept", () => {
  test("an author sees Accept off, with the role it needs", async () => {
    await mount(["viewer", "author"]);
    await click(tick("shared-settings"));
    expect(button("Accept").disabled).toBe(true);
    expect(box.textContent).toMatch(/needs warden/i);
  });
});

describe("what accepting needs", () => {
  test("a name that is not valid, or that another ticked proposal has, turns Accept off", async () => {
    await mount();
    await click(tick("shared-settings"));
    await click(tick("worker-settings"));
    expect(button("Accept").disabled).toBe(false);
    await type(box1("name-shared-settings"), "Bad_Name");
    expect(button("Accept").disabled).toBe(true);
    expect(text("accept-off")).toMatch(/^To accept: the name of shared-settings is not valid or repeats\. A name is 1 to 63 lowercase letters/);
    await type(box1("name-shared-settings"), "worker-settings");
    expect(text("accept-off")).toMatch(/Another ticked proposal has this name/);
    await type(box1("name-shared-settings"), "mine");
    expect(button("Accept").disabled).toBe(false);
  });
  test("one sentence group says what accepting does, with nothing typed back", async () => {
    await mount();
    await click(tick("shared-settings"));
    await click(tick("worker-settings"));
    expect(text("accept-sentence")).toBe(
      "This puts the 2 ticked fragments, shared-settings and worker-settings, into a new draft of lab-a, takes the same settings out of the imported configuration of cp-1, cp-2, worker-1 and worker-2, and adds the fragments to each machine's assignment. "
      + "Nothing is published and nothing reaches a machine until you publish the draft and a plan is approved. The settings become readable to everyone who can read fragments. "
      + "Bronzeward projected that each of the 4 machines gets the same configuration; that compares texts only.");
    expect(box.querySelectorAll('input[type="text"], input:not([type])').length).toBe(2);
  });
});

describe("one press", () => {
  test("makes a new draft where no empty one is open, then accepts into it under its ETag", async () => {
    answers.push(made(), accepted());
    await mount();
    await click(tick("shared-settings"));
    await type(box1("name-shared-settings"), "mine");
    await click(button("Accept"));
    expect(writesSent().map((s) => `${s.method} ${s.path}`)).toEqual(["POST /drafts", `POST /drafts/${DRF}/proposal-acceptances`]);
    expect(writesSent()[0]!.body).toEqual({ cluster: CL, title: "Share settings of lab-a" });
    const second = writesSent()[1]!;
    expect(second.body).toEqual({ fingerprint: FINGERPRINT, accept: [{ proposal: "shared-settings", name: "mine", machines: [CP1, CP2, W1, W2] }] });
    expect(second.headers["if-match"]).toBe('"d1"');
    expect(second.headers["idempotency-key"]).toMatch(/^[A-Za-z0-9_-]{16,128}$/);
    expect(text("proposals-accepted")).toContain("Accepted. Publish the draft to continue.");
    expect(box.querySelector<HTMLAnchorElement>(`a[href="/drafts/${DRF}"]`)).not.toBeNull();
  });
  test("uses the empty open draft, read for its ETag, and makes none", async () => {
    served["/drafts"] = { items: [{ id: OLD, cluster: CL, title: "empty one", state: "open", entries: [] }, { id: DRF, cluster: CL, title: "kept", state: "open", entries: [{ kind: "fragment" }] }] };
    served[`/drafts/${OLD}`] = { id: OLD, cluster: CL, title: "empty one", state: "open", entries: [] };
    etags[`/drafts/${OLD}`] = '"e9"';
    answers.push(accepted());
    await mount();
    await click(tick("worker-settings"));
    expect(text("accept-sentence")).toContain('into the empty draft "empty one" of lab-a');
    await click(button("Accept"));
    expect(writesSent().map((s) => `${s.method} ${s.path}`)).toEqual([`POST /drafts/${OLD}/proposal-acceptances`]);
    expect(writesSent()[0]!.headers["if-match"]).toBe('"e9"');
  });
  test("a chosen draft that cannot be read any more sends nothing, says so and reads the drafts again", async () => {
    served["/drafts"] = { items: [{ id: OLD, cluster: CL, title: "empty one", state: "open", entries: [] }] };
    await mount();
    const before = draftsRead;
    await click(tick("worker-settings"));
    await click(button("Accept"));
    expect(writesSent()).toEqual([]);
    expect(text("proposals-stale")).toBe("That draft cannot be used now, so nothing was written. The drafts are read again below.");
    expect(draftsRead).toBeGreaterThan(before);
  });
  test("a chosen draft that gained an entry is not used, its choice is dropped, and the alert goes with the next press", async () => {
    const empty = (d: string, entries: unknown[]) => ({ id: d, cluster: CL, title: `draft ${d.slice(4, 6)}`, state: "open", entries });
    served["/drafts"] = { items: [empty(OLD, []), empty(DRF, [])] };
    served[`/drafts/${OLD}`] = empty(OLD, [{ kind: "fragment" }]);
    // Served with an ETag, so that only the check of its entries stops the write: with none, the missing ETag would.
    etags[`/drafts/${OLD}`] = '"e0"';
    served[`/drafts/${DRF}`] = empty(DRF, []);
    etags[`/drafts/${DRF}`] = '"e1"';
    answers.push(accepted());
    await mount();
    await click(tick("worker-settings"));
    await click(box.querySelector<HTMLInputElement>(`input[type="radio"][value="${OLD}"]`)!);
    await click(button("Accept"));
    expect(writesSent()).toEqual([]);
    expect(text("proposals-stale")).toMatch(/^That draft cannot be used now, so nothing was written/);
    // It is empty again in the list: the old choice does not come back by itself.
    served[`/drafts/${OLD}`] = empty(OLD, []);
    expect(box.querySelector<HTMLInputElement>(`input[type="radio"][value="${OLD}"]`)!.checked).toBe(false);
    await click(box.querySelector<HTMLInputElement>(`input[type="radio"][value="${DRF}"]`)!);
    await click(button("Accept"));
    expect(writesSent().map((w) => w.path)).toEqual([`/drafts/${DRF}/proposal-acceptances`]);
    expect(text("proposals-stale")).toBeUndefined();
  });
  test("the intro does not say that settings were found where no proposal is offered", async () => {
    served[`/clusters/${CL}/proposals`] = { cluster: CL, fingerprint: FINGERPRINT, proposals: [], leftOut: [], notOffered: [{ name: "all", layer: "cluster", role: null, why: "nothing-common", leftOut: [] }] };
    await mount();
    expect(text("proposals-intro")).toBe("Bronzeward compared the imported configuration of 5 machines of lab-a. Nothing changes until you accept, publish and apply.");
    expect(text("proposals-none")).toBeTruthy();
  });
  test("sends the machines of the read, never a set the page worked out", async () => {
    answers.push(made(), accepted());
    await mount();
    await click(tick("worker-settings"));
    await click(button("Accept"));
    expect((writesSent()[1]!.body as { accept: { machines: string[] }[] }).accept[0]!.machines).toEqual([W1, W2]);
  });
});

describe("a refusal", () => {
  const pressed = async () => {
    await mount();
    await click(tick("shared-settings"));
    await click(tick("worker-settings"));
    await type(box1("name-worker-settings"), "mine");
    await click(button("Accept"));
  };
  test("stale input reads the proposals again, says so, and ticks nothing", async () => {
    answers.push(made(), refusal(409, "stale-input"));
    await pressed();
    expect(text("proposals-stale")).toMatch(/^These machines changed since you read the proposals, so nothing was written\./);
    expect(reread).toBe(2);
    expect([...box.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')].filter((c) => c.checked)).toHaveLength(0);
    expect(box1("name-worker-settings").value).toBe("worker-settings");
  });
  test("a deadline keeps what was ticked and the names, and reads nothing again", async () => {
    answers.push(made(), refusal(503, "dependency-unavailable", { rule: "deadline" }), refusal(503, "dependency-unavailable", { rule: "deadline" }), refusal(503, "dependency-unavailable", { rule: "deadline" }), refusal(503, "dependency-unavailable", { rule: "deadline" }));
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      await mount();
      await click(tick("shared-settings"));
      await type(box1("name-shared-settings"), "mine");
      await click(button("Accept"));
      await act(async () => void (await vi.advanceTimersByTimeAsync(8000)));
      await settle();
    } finally {
      vi.useRealTimers();
    }
    expect(text("accept-refused")).toBe("Bronzeward could not finish checking in time, so nothing was written. Try again.");
    expect(tick("shared-settings").checked).toBe(true);
    expect(box1("name-shared-settings").value).toBe("mine");
    expect(reread).toBe(1);
  });
  // The draft the first press made, as it is served when the second press reads it again: still open and empty.
  const madeDraft = (entries: unknown[] = []) => ({ id: DRF, cluster: CL, title: "Share settings of lab-a", state: "open", entries });
  test("a second press after a refusal reads the draft the first one made again, goes into it under the ETag of that read, and makes no second", async () => {
    answers.push(made(), refusal(409, "conflict", { rule: "name-taken" }), accepted());
    await mount();
    await click(tick("shared-settings"));
    await click(button("Accept"));
    expect(text("accept-refused")).toMatch(/Choose another name/);
    served[`/drafts/${DRF}`] = madeDraft();
    etags[`/drafts/${DRF}`] = '"d1b"';
    await type(box1("name-shared-settings"), "other");
    expect(text("accept-sentence")).toContain("into the draft just made for lab-a");
    await click(button("Accept"));
    expect(writesSent().map((s) => `${s.method} ${s.path}`)).toEqual(["POST /drafts", `POST /drafts/${DRF}/proposal-acceptances`, `POST /drafts/${DRF}/proposal-acceptances`]);
    expect(writesSent()[2]!.headers["if-match"]).toBe('"d1b"');
    expect(writesSent()[2]!.headers["idempotency-key"]).not.toBe(writesSent()[1]!.headers["idempotency-key"]);
    expect(text("proposals-accepted")).toContain("Accepted.");
  });
  test.each([
    ["gained an entry in another tab", () => { served[`/drafts/${DRF}`] = madeDraft([{ kind: "fragment" }]); etags[`/drafts/${DRF}`] = '"x"'; }],
    ["was removed in another tab", () => { delete served[`/drafts/${DRF}`]; }],
  ])("a draft the first press made that %s is not used: nothing is sent, the alert says so, and the next press makes a new one", async (_why, change) => {
    answers.push(made(), refusal(409, "conflict", { rule: "name-taken" }), made(), accepted());
    await mount();
    await click(tick("shared-settings"));
    await click(button("Accept"));
    change();
    await type(box1("name-shared-settings"), "other");
    await click(button("Accept"));
    expect(writesSent().map((s) => `${s.method} ${s.path}`)).toEqual(["POST /drafts", `POST /drafts/${DRF}/proposal-acceptances`]);
    expect(text("proposals-stale")).toMatch(/^That draft cannot be used now, so nothing was written/);
    expect(text("accept-sentence")).toContain("into a new draft of lab-a");
    await click(button("Accept"));
    expect(writesSent().map((s) => `${s.method} ${s.path}`)).toEqual(["POST /drafts", `POST /drafts/${DRF}/proposal-acceptances`, "POST /drafts", `POST /drafts/${DRF}/proposal-acceptances`]);
    expect(text("proposals-accepted")).toContain("Accepted.");
  });
  test("Accept is off while the drafts are read again, so no second draft is made beside one not yet seen", async () => {
    answers.push(made(), refusal(409, "conflict", { rule: "name-taken" }));
    await mount();
    await click(tick("shared-settings"));
    await click(button("Accept"));
    let open!: () => void;
    draftsGate = new Promise<void>((r) => { open = r; });
    await type(box1("name-shared-settings"), "other");
    await click(button("Accept"));
    // Off already on the render the read starts from, not only on the one after it.
    expect(offAtDraftsRead.at(-1)).toBe(true);
    expect(button("Accept").disabled).toBe(true);
    expect(text("accept-off")).toBe("To accept: the drafts are being read again.");
    await click(button("Accept"));
    expect(writesSent()).toHaveLength(2);
    served["/drafts"] = { items: [{ id: OLD, cluster: CL, title: "another", state: "open", entries: [] }] };
    await act(async () => open());
    await settle();
    expect(text("accept-sentence")).toContain('into the empty draft "another" of lab-a');
  });
  test("the same holds after the proposals were read again", async () => {
    served[`/drafts/${DRF}`] = madeDraft();
    etags[`/drafts/${DRF}`] = '"d1"';
    answers.push(made(), refusal(409, "stale-input"), accepted());
    await mount();
    await click(tick("shared-settings"));
    await click(button("Accept"));
    await click(tick("shared-settings"));
    await click(button("Accept"));
    expect(writesSent().filter((s) => s.path === "/drafts")).toHaveLength(1);
    expect(writesSent().filter((s) => s.path.endsWith("/proposal-acceptances"))).toHaveLength(2);
  });
  test.each([
    ["conflict", "draft-not-clean", "That draft already holds changes. Use an empty draft, or discard it."],
    ["conflict", "name-taken", "A fragment with that name exists in lab-a. Choose another name."],
    ["validation-failed", "name", "Not written: the name is not valid or is used twice."],
    ["validation-failed", "machines", "Not written: a proposal needs at least two of its own machines."],
  ])("%s, rule %s, says its words", async (code, rule, words) => {
    answers.push(made(), refusal(code === "conflict" ? 409 : 422, code, { rule }));
    await pressed();
    expect(text("accept-refused")).toBe(words);
    expect(tick("shared-settings").checked).toBe(true);
  });
});

describe("the path", () => {
  test("is the cluster's, and only that", () => {
    expect(proposalsPath(CL)).toBe(`/clusters/${CL}/proposals`);
    expect(proposalsId(`/clusters/${CL}/proposals`)).toBe(CL);
    expect(proposalsId(`/clusters/${CL}/proposals/`)).toBeUndefined();
    expect(proposalsId(`/clusters/${CL}/rules`)).toBeUndefined();
    expect(proposalsId("/clusters/not-an-id/proposals")).toBeUndefined();
    expect(view(`/clusters/${CL}/proposals`, "", () => {})).toBeDefined();
  });
});
