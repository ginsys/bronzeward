// The cluster page as drawn (docs/design/console-pages.md §4 and §6, ginsys/bronzeward#1352): its reads
// and their count, that it shows no identifier, the strip, and the filters.

// @vitest-environment happy-dom
import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { ClusterItem } from "./cluster-page.tsx";
import { ReadsProvider, type Reads } from "./list.tsx";
import { view } from "./resources.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { StatusPage } from "./states.tsx";

const ID = /\b(cl|mch|drf|rel|pln|op|ing|ibr|asg|asr)_[a-z0-9]+/;
const CL = "cl_aaaa";
const names = ["ash", "birch", "cedar", "elm", "fir", "hazel", "larch", "maple", "oak", "rowan"];

const machine = (n: number) => ({
  id: `mch_${n}x`, cluster: CL, name: names[n] ?? `m${n}`, role: "worker", hardware: { talosNodeId: `node${n}`, smbiosUuid: null }, platform: "metal",
  talosEndpoint: `192.0.2.${11 + n}:50000`, desired: "rel_one", applied: { release: "rel_one", source: "adoption", importBase: "ibr_one" },
  pendingConvergence: false, formOnly: false, observed: null, frozen: false, scopeState: "normal", openDrift: null,
});
const position = (n: number) => ({ machine: machine(n), ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: "no-step" });
const draft = (id: string, title: string, state: string) => ({ id, cluster: CL, title, state, revision: 2, entries: [{ kind: "import-base", machine: "mch_0x", revision: "ibr_one" }] });
const release = (id: string, draftId: string, kinds: string[]) => ({ id, cluster: CL, draft: draftId, publishedAt: "2026-11-28T11:00:00Z", sources: kinds.map((kind) => ({ kind })) });

let served: Record<string, unknown>;
let asked: string[];
const serve = (count: number) => {
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "orchard", endpoint: "https://192.0.2.10:6443", contract: "v1.14", talosClusterId: "tcid" },
    [`/clusters/${CL}/talos-access`]: { present: true, version: 1, createdTime: "2026-11-28T10:00:00Z" },
    "/machines": { items: Array.from({ length: count }, (_, n) => machine(n)) },
    "/drafts": { items: [draft("drf_one", "Onboard orchard", "published"), draft("drf_two", "bad\nname", "open")] },
    "/releases": { items: [release("rel_one", "drf_one", ["assignment"])] },
  };
  for (let n = 0; n < count; n++) served[`/machines/mch_${n}x/position`] = position(n);
};
const reads: Reads = {
  client: {
    read: <T,>(path: string) => {
      asked.push(path);
      const at = path.split("?")[0]!;
      const data = served[at];
      return Promise.resolve((data === undefined ? { kind: "refused", status: 404, problem: null } : { kind: "ok", data }) as never) as Promise<T> as never;
    },
  },
  // As the shell settles (shell.tsx): a discarded answer is never handed on.
  settle: (res, set, live) => ((res as { kind: string }).kind !== "discarded" && live() && set(res), false), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => "failed",
};

let box: HTMLElement;
let root: Root;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  asked = [];
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(() => {
  act(() => root.unmount());
  box.remove();
});
const mount = async (e: ReactNode, roles: Role[] = ["author", "publisher", "warden"]) => {
  await act(async () => void root.render(h(ReadsProvider, { value: reads }, h(ShellContext, { value: { roles, offline: false } as never }, e))));
  for (let i = 0; i < 4; i++) await act(async () => await Promise.resolve());
};
// Everything a person can read or hear: text, hover text and labels.
const shown = () => [box.textContent ?? "", ...[...box.querySelectorAll("[title], [aria-label]")].flatMap((e) => [e.getAttribute("title") ?? "", e.getAttribute("aria-label") ?? ""])].join("\n");

describe("the reads of the cluster page", () => {
  test.each([[1, 6], [10, 15]])("%i machines: %i requests, one position each", async (count, requests) => {
    serve(count);
    await mount(h(ClusterItem, { id: CL }));
    expect(asked).toHaveLength(requests);
    expect(asked.filter((p) => p.endsWith("/position"))).toHaveLength(count);
  });
  test("a second page of releases is one more request, and a viewer asks nothing about Talos access", async () => {
    serve(10);
    const pages = [{ items: [], next: "c1" }, served["/releases"]];
    const read = reads.client.read;
    reads.client.read = ((path: string) => {
      if (path.startsWith("/releases")) served["/releases"] = pages.shift();
      return read(path);
    }) as typeof read;
    await mount(h(ClusterItem, { id: CL }), ["viewer"]);
    reads.client.read = read;
    expect(asked).toHaveLength(15);
    expect(asked.filter((p) => p.startsWith("/releases"))).toEqual(["/releases", "/releases?cursor=c1"]);
    expect(asked.some((p) => p.includes("talos-access"))).toBe(false);
  });
});

// ginsys/bronzeward#1212: the machines that leave a Kubernetes image to the default of their Talos.
describe("the machines that leave an image unnamed", () => {
  const PATH = `/clusters/${CL}/unnamed-images`;
  const draw = async (body: unknown, revision = 76, without?: string) => {
    serve(3);
    if (body !== undefined) served[PATH] = body;
    if (without !== undefined) delete served[without];
    // A client of its own: the page keeps a body it has read for as long as the client lives.
    const own = { ...reads, client: { read: reads.client.read } };
    await mount(h(ReadsProvider, { value: own }, h(ShellContext, { value: { roles: ["viewer"], offline: false, revision } as never }, h(ClusterItem, { id: CL }))), ["viewer"]);
    return box.querySelector('[data-testid="unnamed-images"]')?.textContent;
  };
  const one = (n: number, images: string[]) => ({ id: `mch_${n}x`, name: names[n], images });

  test("machines with the same images share a line, and the note says what to do before an upgrade", async () => {
    const text = await draw({ unnamed: [one(2, ["kubelet", "proxy"]), one(0, ["kubelet", "proxy"]), one(1, ["scheduler"])], unreadable: [] });
    expect([...box.querySelectorAll('[data-testid="unnamed-images"] li')].map((e) => e.textContent)).toEqual(["ash and cedar: kubelet and proxy", "birch: scheduler"]);
    expect(text).toContain("to the default of their Talos");
    expect(text).toContain("Before you upgrade");
    expect(text).toContain("adopt a machine that was only imported first");
    expect(text).not.toContain("cannot read");
    expect(shown()).not.toMatch(ID);
  });
  test("machines whose configuration cannot be read are said apart, in one sentence", async () => {
    const text = await draw({ unnamed: [], unreadable: [{ id: "mch_1x", name: "birch" }, { id: "mch_0x", name: "ash" }] });
    expect(text).toBe("Bronzeward cannot tell which Kubernetes images the configuration of ash and birch names. Check on each machine that its configuration names them before you upgrade its Talos.");
  });
  test("no such machine, no note", async () => {
    expect(await draw({ unnamed: [], unreadable: [] })).toBeUndefined();
    expect(asked).toContain(PATH);
  });
  const hidden = () => box.querySelector('section[aria-label="Machines"]')!.closest("[hidden]") !== null;
  test("a read that fails is said, and the panels show", async () => {
    expect(await draw(undefined)).toContain("could not be read");
    expect(box.querySelectorAll("tbody .state")).not.toHaveLength(0);
    expect(hidden()).toBe(false);
  });
  test("an answer without its two lists is a read that failed", async () => {
    expect(await draw({})).toContain("could not be read");
    expect(await draw({ unnamed: [] })).toContain("could not be read");
  });
  test("an answer with an entry that names no machine is a read that failed", async () => {
    for (const body of [{ unnamed: [null], unreadable: [] }, { unnamed: [{ id: "mch_1x", name: "birch" }], unreadable: [] }, { unnamed: [], unreadable: [null] },
      { unnamed: [], unreadable: [{ id: "", name: null }] }, { unnamed: [{ id: "mch_1x", name: "birch", images: [null] }], unreadable: [] },
      { unnamed: [{ id: "mch_1x", name: "birch", images: [""] }], unreadable: [] }, { unnamed: [{ id: "mch_1x", name: "birch", images: [] }], unreadable: [] },
      { unnamed: [{ id: "", name: "birch", images: ["proxy"] }], unreadable: [] }]) {
      expect(await draw(body), JSON.stringify(body)).toContain("could not be read");
    }
  });
  test("a list of machines that could not be read does not hide the note", async () => {
    const text = await draw({ unnamed: [one(1, ["scheduler"])], unreadable: [] }, 76, "/machines");
    expect(text).toContain("birch: scheduler");
  });
  test("an earlier server is not asked", async () => {
    expect(await draw(undefined, 75)).toBeUndefined();
    expect(asked).not.toContain(PATH);
    expect(hidden()).toBe(false);
  });
  // The note stands above controls, so they are not offered before it is read (ginsys/bronzeward#1773).
  test("the panels wait for the answer, and a line says what is read", async () => {
    const read = reads.client.read;
    reads.client.read = ((path: string) => (path === PATH ? new Promise(() => {}) : read(path))) as typeof read;
    await draw(undefined);
    reads.client.read = read;
    expect(hidden()).toBe(true);
    expect([...box.querySelectorAll("p")].some((p) => !p.closest("[hidden]") && p.textContent === "Loading which images each machine names")).toBe(true);
  });
  test("a later read keeps the panels and the note as they stand while it is out", async () => {
    serve(3);
    served[PATH] = { unnamed: [one(1, ["scheduler"])], unreadable: [] };
    let held = false;
    const client = { read: ((path: string) => (held && path === PATH ? new Promise(() => {}) : reads.client.read(path))) as typeof reads.client.read };
    const page = (again: number) => h(ReadsProvider, { value: { ...reads, client, again } }, h(ShellContext, { value: { roles: ["viewer"], offline: false, revision: 76 } as never }, h(ClusterItem, { id: CL })));
    await mount(page(0), ["viewer"]);
    held = true;
    await mount(page(1), ["viewer"]);
    expect(hidden()).toBe(false);
    expect(box.querySelector('[data-testid="unnamed-images"]')?.textContent).toContain("birch: scheduler");
  });
});

describe("a position read again", () => {
  test("a read again that finds no answer withdraws what was shown, so no claim of done outlives it", async () => {
    serve(1);
    const read = reads.client.read;
    const draw = (again: number) => h(ReadsProvider, {
      value: { ...reads, again, settle: (res, set, live, held) => {
        // As the shell settles a read without answer: what `held` says is shown stays.
        if (!live()) return false;
        if ((res as { kind: string }).kind === "transport" && held()) return true;
        set(res);
        return false;
      } } as Reads,
    }, h(ShellContext, { value: { roles: ["warden"], offline: false } as never }, h(ClusterItem, { id: CL })));
    const settled = async (e: ReactNode) => {
      await act(async () => void root.render(e));
      for (let i = 0; i < 4; i++) await act(async () => await Promise.resolve());
    };
    await settled(draw(0));
    expect(box.querySelector("tbody .state")?.textContent).toContain("Up to date");
    reads.client.read = ((path: string) => (path.endsWith("/position") ? Promise.resolve({ kind: "transport" }) : read(path))) as typeof read;
    await settled(draw(1));
    reads.client.read = read;
    expect(box.querySelector("tbody .state")?.textContent).toContain("State not read");
    expect(box.textContent).not.toContain("Nothing is left to do");
  });

  // Two machines read again, the first one's answer taken by `answer`, the second one now frozen.
  const again = async (answer: () => Promise<unknown>) => {
    serve(2);
    const read = reads.client.read;
    const draw = (n: number) => h(ReadsProvider, { value: { ...reads, again: n } }, h(ShellContext, { value: { roles: ["warden"], offline: false } as never }, h(ClusterItem, { id: CL })));
    const settled = async (e: ReactNode) => {
      await act(async () => void root.render(e));
      for (let i = 0; i < 6; i++) await act(async () => await Promise.resolve());
    };
    await settled(draw(0));
    // A new object: the old round still holds the one it was answered with.
    served["/machines/mch_1x/position"] = { ...position(1), machine: { ...machine(1), frozen: true } };
    reads.client.read = ((path: string) => (path.startsWith("/machines/mch_0x/position") ? answer() : read(path))) as typeof read;
    await settled(draw(1));
    reads.client.read = read;
    return { settled, states: () => [...box.querySelectorAll("tbody .state")].map((s) => s.textContent!.replace(/^\S+ /, "")) };
  };
  test("the last complete round stays until every machine of the new one has answered", async () => {
    let release = () => {};
    const { states } = await again(() => new Promise((r) => (release = () => r({ kind: "ok", data: position(0) }))));
    expect(states()).toEqual(["Up to date", "Up to date"]);
    await act(async () => release());
    expect(states()).toEqual(["Up to date", "Frozen"]);
  });
  test("a read that fails counts as answered, so it does not hold the page on the old round", async () => {
    const { states } = await again(() => Promise.resolve({ kind: "refused", status: 500, problem: null }));
    expect(states()).toEqual(["State not read", "Frozen"]);
  });
  test("a discarded answer counts as answered too, though the shell never hands it on", async () => {
    const { states } = await again(() => Promise.resolve({ kind: "discarded" }));
    expect(states()).toEqual(["State not read", "Frozen"]);
  });
});

// The panels stand below content whose height the facts give, so they are not offered before (ginsys/bronzeward#1773).
describe("what stands below the next step", () => {
  const hidden = (label: string) => box.querySelector(`section[aria-label="${label}"]`)!.closest("[hidden]") !== null;
  const bar = () => box.querySelector('[data-testid="next-step-bar"]')?.textContent;
  const draw = (again: number) => h(ReadsProvider, { value: { ...reads, again } }, h(ShellContext, { value: { roles: ["warden"], offline: false } as never }, h(ClusterItem, { id: CL })));
  const settled = async (e: ReactNode) => {
    await act(async () => void root.render(e));
    for (let i = 0; i < 6; i++) await act(async () => await Promise.resolve());
  };
  const unanswered = (at: string) => {
    const read = reads.client.read;
    reads.client.read = ((path: string) => (path.split("?")[0] === at ? new Promise(() => {}) : read(path))) as typeof read;
    return () => void (reads.client.read = read);
  };

  test("it is shown once the positions are read, and the bar and a loading line say so until then", async () => {
    serve(2);
    const restore = unanswered("/machines/mch_1x/position");
    await settled(draw(0));
    restore();
    expect(hidden("Machines")).toBe(true);
    expect(bar()).toContain("Reading the next step.");
    expect(box.querySelector('[data-testid="path"]')).not.toBeNull();
    expect([...box.querySelectorAll("p")].some((p) => !p.closest("[hidden]") && p.textContent === "Loading each machine's state")).toBe(true);
    await settled(draw(1));
    expect(hidden("Machines")).toBe(false);
    expect(bar()).not.toContain("Reading the next step.");
  });
  test("once shown it stays through a later read, with what was typed", async () => {
    serve(2);
    await settled(draw(0));
    const hours = box.querySelector<HTMLInputElement>('input[name="hours"]')!;
    hours.value = "7";
    serve(3);
    const restore = unanswered("/machines/mch_2x/position");
    const restoreTalos = unanswered(`/clusters/${CL}/talos-access`);
    await settled(draw(1));
    restoreTalos();
    restore();
    expect(box.querySelector('input[name="hours"]')).toBe(hours);
    expect(hours.value).toBe("7");
    expect(hidden("Machines")).toBe(false);
    expect(hidden("Administrator access")).toBe(false);
  });
  test("for a warden, administrator access waits for the Talos access read, and a failed read ends the wait", async () => {
    serve(2);
    const restore = unanswered(`/clusters/${CL}/talos-access`);
    await settled(draw(0));
    restore();
    expect(hidden("Machines")).toBe(false);
    expect(hidden("Administrator access")).toBe(true);
    delete served[`/clusters/${CL}/talos-access`];
    await settled(draw(1));
    expect(hidden("Administrator access")).toBe(false);
  });
  test("the next step is announced once, when it is known", async () => {
    serve(2);
    const said = () => [...box.querySelectorAll('[data-testid="page-status"] p')].map((p) => p.textContent);
    const restore = unanswered("/machines/mch_1x/position");
    await settled(h(StatusPage, null, draw(0)));
    restore();
    expect(said().join()).not.toContain("Reading the next step.");
    await settled(h(StatusPage, null, draw(1)));
    const step = box.querySelector('[data-testid="next-step-bar"] p')!.textContent;
    expect(said().filter((s) => s === step)).toHaveLength(1);
  });
  test("a machines read that failed shows it, with no next step", async () => {
    serve(2);
    delete served["/machines"];
    await settled(draw(0));
    expect(hidden("Machines")).toBe(false);
    expect(bar()).toBeUndefined();
    expect(box.querySelector('[data-testid="path"]')).toBeNull();
  });
  test.each([["/releases", "/drafts"], ["/drafts", "/releases"], ["/machines", "/drafts"]])("a %s read that failed does not show it while the %s read is unanswered", async (failed, pending) => {
    serve(2);
    delete served[failed];
    const restore = unanswered(pending);
    await settled(draw(0));
    restore();
    expect(hidden("Machines")).toBe(true);
    await settled(draw(1));
    expect(hidden("Machines")).toBe(false);
  });
  // A list read again keeps what it showed, an earlier failure included, until it answers.
  test("an earlier failure of a list does not show it while that list is being read again", async () => {
    serve(2);
    delete served["/drafts"];
    let restore = unanswered("/releases");
    await settled(draw(0));
    restore();
    restore = unanswered("/drafts");
    await settled(draw(1));
    restore();
    expect(hidden("Machines")).toBe(true);
    await settled(draw(2));
    expect(hidden("Machines")).toBe(false);
  });
});

// A first read of the drafts or of the releases that failed leaves the machines as read, and the bar says which read failed
// (ginsys/bronzeward#1352).
describe("a first read of the drafts or releases that failed", () => {
  const states = () => [...box.querySelectorAll("tbody .state")].map((s) => s.textContent!.replace(/^\S+ /, ""));
  const bar = () => box.querySelector('[data-testid="next-step-bar"]')?.textContent;
  test.each([
    ["/releases", "releases"],
    ["/drafts", "drafts"],
  ])("%s: the machines, their states and the cluster's state stay, and no step is named", async (path, what) => {
    serve(2);
    delete served[path];
    await mount(h(ClusterItem, { id: CL }));
    expect(states()).toEqual(["Up to date", "Up to date"]);
    expect(box.querySelector('[data-testid="cluster-state"]')?.textContent).toContain("Up to date");
    expect(bar()).toContain(`The ${what} of this cluster could not be read, so no step is named for the cluster.`);
    expect(box.querySelector('[data-testid="path"]')).toBeNull();
    // The notice sits in the machines' own panel, not only in another panel that reads the same list.
    expect(box.querySelector("tbody")?.closest("section")?.textContent).toContain("failed");
  });
  test("both: the bar names both reads, and a release is named as not read", async () => {
    serve(1);
    delete served["/releases"];
    delete served["/drafts"];
    await mount(h(ClusterItem, { id: CL }));
    expect(states()).toEqual(["Up to date"]);
    expect(bar()).toContain("The drafts and releases of this cluster could not be read, so no step is named for the cluster.");
    expect(box.querySelector("tbody")?.textContent).toContain("a release not read");
  });
  test("the machines read failing still holds the table", async () => {
    serve(1);
    delete served["/machines"];
    await mount(h(ClusterItem, { id: CL }));
    expect(box.querySelector("tbody .state")).toBeNull();
    expect(box.textContent).toContain("failed");
  });
  test("every read answering names no failure, as the control of the cases above", async () => {
    serve(1);
    await mount(h(ClusterItem, { id: CL }));
    expect(states()).toEqual(["Up to date"]);
    expect(bar()).not.toContain("could not be read");
  });
});

// A move to another cluster must start over: the last one's machine list would otherwise draw one more round of
// position reads, which the page's request count does not hold.
describe("a move between two clusters", () => {
  test("each cluster's page is keyed by its address, so it keeps none of the last one's reads", () => {
    expect((view(`/clusters/${CL}`, "", () => {}) as { key: string }).key).toBe(CL);
  });
});

describe("the cluster page", () => {
  test("shows no identifier in its text, hover text or labels", async () => {
    serve(10);
    await mount(h(ClusterItem, { id: CL }));
    expect(box.querySelectorAll("tbody tr").length).toBeGreaterThanOrEqual(11);
    expect(shown()).not.toMatch(ID);
    // The control: the same reading finds an identifier that is there.
    box.querySelector("h2")!.setAttribute("title", CL);
    expect(shown()).toMatch(ID);
  });

  test("draws the strip, the next step, one badge per machine and the note last", async () => {
    serve(10);
    await mount(h(ClusterItem, { id: CL }));
    expect(box.querySelector('[data-testid="path"] [aria-current="step"]')?.textContent).toBe("3. Share settings");
    expect(box.querySelector('[data-testid="next-step-bar"]')?.textContent).toContain("Add a fragment");
    expect(box.querySelectorAll('[data-testid="cluster-state"] .state')).toHaveLength(1);
    expect(box.querySelectorAll("tbody .state")).toHaveLength(10);
    expect(box.textContent).toContain("Untitled draft, revision 2");
    const all = [...box.querySelectorAll("section.panel, details.about")];
    expect(all.at(-1)?.matches("details.about")).toBe(true);
    expect(box.querySelector('a.button[href="/drafts/drf_two"]')?.textContent).toBe("Open the draft");
  });

  test("machines stand in the order of their names, a number by its value", async () => {
    serve(3);
    (served["/machines"] as { items: { name: string }[] }).items.forEach((m, i) => (m.name = ["w-10", "w-2", "ash"][i]!));
    await mount(h(ClusterItem, { id: CL }));
    expect([...box.querySelectorAll('[aria-label="Machines of this cluster"] tbody th')].map((th) => th.textContent)).toEqual(["ash", "w-2", "w-10"]);
  });

  test("a count chip filters the table, and All shows every machine again", async () => {
    serve(2);
    (served["/machines/mch_1x/position"] as { machine: { frozen: boolean } }).machine.frozen = true;
    await mount(h(ClusterItem, { id: CL }));
    const chip = (text: string) => [...box.querySelectorAll<HTMLButtonElement>("button.chip")].find((b) => b.textContent?.includes(text))!;
    const rows = () => box.querySelectorAll('[aria-label="Machines of this cluster"] tbody tr').length;
    await act(async () => chip("1 frozen").click());
    expect([rows(), chip("1 frozen").getAttribute("aria-pressed")]).toEqual([1, "true"]);
    await act(async () => chip("All 2").click());
    expect(rows()).toBe(2);
  });

  test("a button the roles do not allow is off and names the role", async () => {
    serve(1);
    served["/machines/mch_0x/position"] = { ...position(0), step: "draft-to-publish", draft: { id: "drf_two", state: "open", revision: 2 }, machine: { ...machine(0), desired: null, applied: null } };
    await mount(h(ClusterItem, { id: CL }), ["author"]);
    const bar = box.querySelector('[data-testid="next-step-bar"]')!;
    expect(bar.querySelector("button")?.disabled).toBe(true);
    expect(bar.textContent).toContain("Review and adopt");
    expect(bar.textContent).toContain("Needs warden");
    expect(bar.querySelector("a")).toBeNull();
  });

  describe("the link that shares settings between machines (§5.11)", () => {
    const link = () => [...box.querySelectorAll("a, button")].find((e) => e.textContent === "Share settings between machines");
    test("is offered once two machines have a release applied, and opens the cluster's proposals", async () => {
      serve(2);
      await mount(h(ClusterItem, { id: CL }));
      expect(link()?.getAttribute("href")).toBe(`/clusters/${CL}/proposals`);
    });
    test("is not offered with one applied machine, nor to a cluster whose machines have no release applied", async () => {
      serve(2);
      served["/machines/mch_1x/position"] = { ...position(1), machine: { ...machine(1), applied: null, desired: null } };
      await mount(h(ClusterItem, { id: CL }));
      expect(link()).toBeUndefined();
    });
    test("is off with its reason for a person without author, and is no link", async () => {
      serve(2);
      await mount(h(ClusterItem, { id: CL }), ["viewer"]);
      expect(link()?.tagName).toBe("BUTTON");
      expect((link() as HTMLButtonElement).disabled).toBe(true);
      expect(box.textContent).toContain("needs author");
    });
  });

  // ginsys/bronzeward#1541: where the machines are adopted and no draft is open, the next step is the way to the share page.
  describe("after adopting, the next step leads to the settings the machines share", () => {
    const toProposals = () => [...box.querySelectorAll("a")].filter((a) => a.getAttribute("href") === `/clusters/${CL}/proposals`);
    const noOpenDraft = (count: number) => {
      serve(count);
      served["/drafts"] = { items: [draft("drf_one", "Onboard orchard", "published")] };
    };
    test("the bar's button opens the share page, the strip names the step, and the page's header offers no second link to it", async () => {
      noOpenDraft(2);
      await mount(h(ClusterItem, { id: CL }));
      expect(box.querySelector('[data-testid="path"] [aria-current="step"]')?.textContent).toBe("3. Share settings");
      const bar = box.querySelector('[data-testid="next-step-bar"]')!;
      expect(bar.querySelector("a")?.textContent).toBe("Split what you imported into shared parts");
      expect(bar.querySelector("a")?.getAttribute("href")).toBe(`/clusters/${CL}/proposals`);
      expect(bar.textContent).toContain("Or create a draft and add a fragment yourself.");
      expect(toProposals()).toHaveLength(1);
      // Create draft stays the second choice, in the page's own list of drafts.
      expect([...box.querySelectorAll("button")].some((b) => b.textContent === "Create draft")).toBe(true);
    });
    test("is off with its reason for a person without author", async () => {
      noOpenDraft(2);
      await mount(h(ClusterItem, { id: CL }), ["viewer"]);
      const bar = box.querySelector('[data-testid="next-step-bar"]')!;
      expect(bar.querySelector("a")).toBeNull();
      expect(bar.textContent).toContain("Split what you imported into shared parts");
      expect(bar.textContent).toContain("Needs author");
    });
    test("one machine has nothing to share with another: the bar says so and keeps Create draft", async () => {
      noOpenDraft(1);
      await mount(h(ClusterItem, { id: CL }));
      const bar = box.querySelector('[data-testid="next-step-bar"]')!;
      expect(bar.textContent).toContain("One machine has nothing to share with another.");
      expect(bar.querySelector("a")?.textContent).toBe("Create draft");
      expect(toProposals()).toHaveLength(0);
    });
  });

  test("a position the server did not give leaves that row unread and no cluster-wide claim", async () => {
    serve(2);
    delete served["/machines/mch_1x/position"];
    await mount(h(ClusterItem, { id: CL }));
    expect(box.textContent).toContain("State not read");
    expect(box.querySelector('[data-testid="next-step-bar"]')?.textContent).toContain("The state of 1 machine was not read");
  });
});
