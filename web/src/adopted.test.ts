// After an adoption no page says "not applied yet" or draws Apply as the filled step, and a draft offers Adopt only for
// machines nothing is applied on (ginsys/bronzeward#1683; docs/design/console-pages.md §5.9 and §5.11).

// @vitest-environment happy-dom
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { LINES, rowOf, showApply } from "./apply.ts";
import { badgeOf, machineBar, rowStep } from "./cluster-state.ts";
import { UNREAD_ADOPTION_REASON } from "./draft-page.tsx";
import { WritesProvider } from "./forms.tsx";
import { ReadsProvider, type Reads } from "./list.tsx";
import { ADOPTED, sentences } from "./machine.tsx";
import { facts } from "./machines.tsx";
import { view } from "./resources.tsx";
import { releaseNote } from "./review.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { noSources } from "./words.ts";
import { Writes } from "./write.ts";

const CL = "cl_aaaa";
const at = "2026-11-28T11:00:00Z";
const NAMES = ["ash", "birch", "cedar", "dogwood", "elder", "fir", "gorse", "hazel", "ivy", "juniper"];
const ADOPTED_BAR = "Adopted. Adopting sent nothing. The next step is on the cluster's page.";
const SAME = "Same settings; the first apply replaces the node's own text.";
const MAY_DIFFER = "Adopting sent nothing. The release's configuration may differ from what was read from the machine.";
const words = (formOnly: boolean) => (formOnly ? SAME : MAY_DIFFER);

const ids = NAMES.map((_, i) => `mch_${i}x`);
const machine = (i: number, over: object = {}) => ({
  id: ids[i]!, cluster: CL, name: NAMES[i]!, role: "worker", hardware: { talosNodeId: `node${i}`, smbiosUuid: null }, platform: "metal",
  talosEndpoint: `192.0.2.${11 + i}:50000`, desired: "rel_two", applied: { release: "rel_two", source: "adoption", importBase: "ibr_one" },
  pendingConvergence: true, formOnly: false, contentEqual: false, observed: null, frozen: false, scopeState: "normal", openDrift: null, ...over,
});
type M = ReturnType<typeof machine>;
const position = (m: M) => ({ machine: m, ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: m.pendingConvergence ? "needs-plan" : "no-step" });
// Applied is an earlier release than the one selected: a release was published after the adoption and is not applied. A split of an
// adopted cluster that is published and not applied is such a release, and reads so.
const later = { applied: { release: "rel_one", source: "adoption", importBase: "ibr_one" } };
const appliedOk = { applied: { release: "rel_two", source: "operation", importBase: null }, pendingConvergence: false };
const imports = (which: readonly number[]) => which.map((i) => ({ kind: "import-base", machine: ids[i]!, revision: `ibr_${i}` }));
const all = NAMES.map((_, i) => i);
const fragment = { kind: "fragment", name: "ntp", layer: "role", revision: "frv_a", head: null, base: null };
const draft = (id: string, title: string, state: string, entries: unknown[]) => ({ id, cluster: CL, title, state, revision: 7, entries });
const release = (id: string, draftId: string) => ({
  id, cluster: CL, draft: draftId, draftRevision: 7, operation: "op_pub", publishedBy: { principal: "idn_x", role: "publisher" }, publishedAt: at,
  renderer: { contract: "v1.14", machineryVersion: "v1.14.7", machineryChecksum: "h1:x", kubernetesVersion: "v1.34.2" },
  sources: [], machines: ids.map((m, i) => ({ machine: m, mode: "auto", review: "shown", publicationObservation: "obs_1", hostname: { source: "machine-name", name: `${NAMES[i]}-node` } })),
});

let served: Record<string, unknown>;
let asked: string[];
let held: Set<string>;
let waiting: (() => void)[];
let box: HTMLElement;
let root: Root;
const reads = (): Reads => ({
  client: {
    read: (async (path: string) => {
      const key = path.split("?")[0]!;
      asked.push(key);
      if (held.has(key)) await new Promise<void>((r) => waiting.push(r));
      return key in served ? { kind: "ok", data: served[key], etag: '"7"' } : { kind: "refused", status: 404, problem: null };
    }) as never,
  },
  settle: (res, set, live) => ((res as { kind: string }).kind !== "discarded" && live() && set(res), false), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => "failed",
});

// Every machine as `over` makes it, in the list, one by one, and in its position.
const machines = (over: (i: number) => object = () => ({})) => {
  const list = ids.map((_, i) => machine(i, over(i)));
  served["/machines"] = { items: list };
  list.forEach((m) => {
    served[`/machines/${m.id}`] = m;
    served[`/machines/${m.id}/position`] = position(m);
  });
};

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  held = new Set();
  asked = [];
  waiting = [];
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "orchard" },
    "/clusters": { items: [{ id: CL, name: "orchard" }] },
    "/drafts": { items: [draft("drf_two", "Onboard orchard", "published", imports(all))] },
    "/releases": { items: [release("rel_two", "drf_two")] },
    "/releases/rel_two": release("rel_two", "drf_two"),
    "/drafts/drf_two": draft("drf_two", "Onboard orchard", "published", imports(all)),
  };
  machines();
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 40))));
};
// The paths the page's writes were sent to; nothing is answered.
let sent: string[] = [];
const mount = async (path: string, roles: Role[] = ["viewer", "author", "publisher", "warden"]) => {
  sent = [];
  const writes = new Writes(() => "p");
  writes.submit = (async (w: { spec: { path: string } }) => void sent.push(w.spec.path)) as never;
  await act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false } as never }, h(ReadsProvider, { value: reads() }, view(path, "", () => {}))))));
  await settle();
};
const bar = () => box.querySelector('[data-testid="next-step-bar"] p')?.textContent;
const barLink = () => box.querySelector('[data-testid="next-step-bar"] a');
const barAction = () => [barLink()?.textContent, barLink()?.getAttribute("href")];
const text = () => box.textContent!;
const steps = () => [...box.querySelectorAll('[data-testid="draft-steps"] li')].map((l) => `${l.textContent}${l.getAttribute("aria-current") === "step" ? " (current)" : ""}`);
const links = () => [...box.querySelectorAll("a")].map((a) => [a.textContent, a.getAttribute("href")]);
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
const panel = () => box.querySelector('section[aria-label="Adopt these machines"]');
const noApplyOffered = () => {
  expect(text().toLowerCase()).not.toContain("not applied yet");
  // An outline link to Apply may stay; a filled one or a row's may not.
  for (const a of box.querySelectorAll('a[href$="/apply"]')) expect(a.className, a.textContent!).toContain("outline");
};

describe.each([true, false])("ten adopted machines, formOnly %s", (formOnly) => {
  beforeEach(() => machines(() => ({ formOnly })));

  test("the draft says Adopted, links the cluster, and marks Approve and Applied not needed", async () => {
    await mount("/drafts/drf_two");
    expect(bar()).toMatch(new RegExp(`^Published [^.]+\\. ${ADOPTED_BAR.replaceAll(".", "\\.")}$`));
    expect(barAction()).toEqual(["Open the cluster", `/clusters/${CL}`]);
    expect(steps()).toEqual(["✓ Change", "✓ Publish", "3. Approve (not needed)", "4. Applied (not needed)"]);
    expect(text()).toContain("10 machines: 10 adopted.");
    expect(text()).toContain("This draft is closed: it is the list of changes that became the release below.");
    noApplyOffered();
  });

  test("the Publish step draws the same next step, and no nothing-left or Adopt beside it", async () => {
    await mount("/drafts/drf_two/publish");
    expect(bar()).toContain(ADOPTED_BAR);
    expect(text()).not.toContain("Nothing is left to do here.");
    expect(panel()).toBeNull();
    noApplyOffered();
  });

  test("the release says Adopted on every machine and keeps Apply as an outline button only", async () => {
    await mount("/releases/rel_two");
    expect(bar()).toBe(ADOPTED_BAR);
    expect(barAction()).toEqual(["Open the cluster", `/clusters/${CL}`]);
    expect(box.querySelector('[data-testid="release-state"]')?.textContent).toContain("10 adopted");
    expect(text()).toContain(`adopted. ${words(formOnly)}`);
    expect(text()).toContain("The full configuration of each machine, fixed when it was published. Publishing sent nothing.");
    expect(links()).toContainEqual(["Draft: Onboard orchard", "/drafts/drf_two"]);
    noApplyOffered();
  });

  test("the release list says Adopted and offers no Apply", async () => {
    await mount("/changes");
    const row = box.querySelector('[aria-label="Releases"] table tbody tr')!;
    expect(row.children[4]!.textContent).toContain("10 adopted");
    expect(row.children[5]!.textContent).toBe("—");
    noApplyOffered();
  });

  test("the cluster row, the machine page and the machines list say Adopted", () => {
    const m = machine(0, { formOnly });
    const seen = { position: position(m), recovery: false } as never;
    expect(rowStep(seen).text).toBe(words(formOnly));
    expect(machineBar(seen, "ash")).toMatchObject({ text: words(formOnly), action: { label: "Create the apply-config plan", filled: false } });
    const said = sentences(m as never, []);
    expect(said).toContain(`Adopted. ${words(formOnly)}`);
    expect(said.join(" ").toLowerCase()).not.toContain("not applied yet");
    expect(badgeOf(seen).word).toBe("Adopted");
    expect(facts(m as never)).not.toContain("Release not applied yet");
    expect(ADOPTED.toLowerCase()).not.toContain("not applied yet");
  });

  test("the adopt plan's Baseline check does not say not applied", async () => {
    served["/plans/pln_a"] = {
      id: "pln_a", state: "proposed", expiresAt: at, machine: ids[0], cluster: CL, route: "talos", operation: "adopt", mode: "no-reboot", release: "rel_two", desiredRelease: "rel_two", assignmentRevision: null, baselineRevision: null, driftRecord: null, epoch: "e0", createdAt: at, createdBy: { principal: "idn_x", role: "publisher" },
      evidence: { validation: { result: "ok", at, contract: "v1.14", machineryVersion: "1", kubernetesVersion: "1.34", platformMode: "metal" }, dryRun: { available: false, reason: "none" }, diff: null, baseline: { importBaseRevision: "ibr_one", pendingConvergence: true, formOnly } },
    };
    await mount("/plans/pln_a");
    const row = [...box.querySelectorAll("dt")].find((d) => d.textContent === "Baseline")?.nextElementSibling?.textContent;
    expect(row).toContain(formOnly ? "differs in form only" : "the release may differ from it");
    expect(row).not.toContain("not applied");
  });

  test("the rendered configuration does not put Plan apply forward", async () => {
    served[`/releases/rel_two/machines/${ids[0]}/review`] = { release: "rel_two", machine: ids[0], mode: "auto", hostname: { source: "machine-name", name: "ash-node" }, configuration: null, hidden: false, provenance: [] };
    await mount(`/releases/rel_two/machines/${ids[0]}`);
    expect(button("Plan apply")!.className).toContain("outline");
  });

  test("the apply page says the machines are adopted", async () => {
    const m = machine(0, { formOnly });
    expect(rowOf(position(m) as never, "rel_two")).toEqual({ state: "adopted", text: words(formOnly) });
    await mount("/releases/rel_two/apply");
    expect(text()).toContain("Every machine of this release is adopted, and adopting sent nothing to it. Apply only when you want this release on the machines.");
    expect(text()).not.toContain(LINES.notApplied);
    expect(text()).toContain(`: Adopted. ${words(formOnly)}`);
    expect(text()).not.toContain("Not applied");
  });

  test("Show apply still plans an adopted machine", async () => {
    const m = machine(0, { formOnly });
    const paths: string[] = [];
    await showApply("rel_two", [m.id], {
      read: async () => ({ kind: "ok", data: position(m), etag: "" }),
      send: async (s: { path: string }) => (paths.push(s.path), { outcome: undefined }),
      say: () => {}, live: () => true, canSend: () => true, handedOver: () => false,
    } as never);
    expect(paths).toEqual(["/plans"]);
  });

  test("the rendered configuration says adopted, not applied by Bronzeward", () => {
    expect(releaseNote("rel_two", machine(0, { formOnly }) as never)).toContain(formOnly ? "Differs in form only" : `Adopted. ${MAY_DIFFER} An apply-config plan sends this release to it.`);
  });
});

describe("a release published after the adoption and not applied", () => {
  beforeEach(() => machines(() => later));

  test("the release says not applied yet and offers Apply filled, and its row in the list too", async () => {
    await mount("/releases/rel_two");
    expect(box.querySelector('[data-testid="release-state"]')?.textContent).toContain("10 not applied yet");
    expect(barAction()).toEqual(["Apply to machines", "/releases/rel_two/apply"]);
    expect(barLink()!.className).not.toContain("outline");
  });

  test("its draft links the release, where Apply is", async () => {
    await mount("/drafts/drf_two");
    expect(bar()).toMatch(/^Published [^.]+\. 10 machines are not applied yet\. Apply is on the release\.$/);
    expect(barAction()).toEqual(["Open the release", "/releases/rel_two"]);
    expect(links().filter(([, href]) => href?.endsWith("/apply"))).toEqual([]);
    expect(steps()).toEqual(["✓ Change", "✓ Publish", "3. Approve (current)", "4. Applied"]);
  });

  test("the Publish step says what its marked step says", async () => {
    await mount("/drafts/drf_two/publish");
    expect(bar()).toContain("10 machines are not applied yet.");
    expect(text()).not.toContain("Nothing is left to do here.");
  });
});

test("one applied and nine adopted: both are counted, and the bar links the cluster", async () => {
  machines((i) => (i === 0 ? appliedOk : {}));
  await mount("/releases/rel_two");
  expect(box.querySelector('[data-testid="release-state"]')?.textContent).toContain("1 applied, 9 adopted");
  expect(bar()).toBe("9 of 10 machines are adopted. The next step is on the cluster's page.");
  noApplyOffered();
});

test("nine adopted and one on another release: the bar still says so", async () => {
  machines((i) => (i === 0 ? { desired: "rel_three" } : {}));
  await mount("/releases/rel_two");
  expect(bar()).toBe("Another release is selected on 1 machine. 9 of 10 machines are adopted. The next step is on the cluster's page.");
});

describe("an open draft", () => {
  const open = (entries: unknown[]) => {
    served["/drafts/drf_s"] = draft("drf_s", "Split orchard", "open", entries);
    served["/drafts"] = { items: [draft("drf_s", "Split orchard", "open", entries)] };
  };
  const badge = () => box.querySelector('[data-testid="draft-state"]')?.textContent;
  const listRow = () => [...box.querySelector('[aria-label="Drafts"] table tbody tr')!.children].map((c) => c.textContent);
  // An accepted split: a fragment beside the thinner copy of each adopted machine's import.
  const split = [fragment, ...imports(all)];

  test("of an accepted split offers Publish, not Adopt", async () => {
    open(split);
    await mount("/drafts/drf_s");
    expect(badge()).toContain("Open, not published");
    expect(barAction()).toEqual(["Publish this draft", "/drafts/drf_s/publish"]);
    expect(text()).not.toContain("Adopt these machines");
  });

  test("of an accepted split has no Adopt panel and a filled Publish on its Publish step", async () => {
    open(split);
    await mount("/drafts/drf_s/publish");
    expect(panel()).toBeNull();
    expect(button("Publish")!.className).not.toContain("outline");
  });

  test("of an accepted split reads Publish it in the list", async () => {
    open(split);
    await mount("/changes");
    expect(listRow()[2]).toContain("Open, not published");
    expect(listRow()[4]).toBe("Publish it");
  });

  test("claims no adoption and names no press while the machines are read", async () => {
    open(split);
    held.add("/machines");
    await mount("/drafts/drf_s");
    expect(badge()).toContain("Open, not published");
    expect(bar()).toBe("Reading whether the imported machines are adopted.");
    expect(barLink()).toBeNull();
  });

  test("draws neither Adopt nor Publish while the machines are read", async () => {
    open(split);
    held.add("/machines");
    await mount("/drafts/drf_s/publish");
    expect(panel()).toBeNull();
    expect(button("Publish")).toBeUndefined();
  });

  test("reads as Reading in the list while the machines are read", async () => {
    open(split);
    held.add("/machines");
    await mount("/changes");
    expect(listRow()[4]).toBe("Reading");
  });

  test("keeps Adopt beside Publish where the machines were not read, and says so", async () => {
    open(split);
    delete served["/machines"];
    await mount("/drafts/drf_s/publish");
    expect(panel()).not.toBeNull();
    expect(button("Publish")).toBeDefined();
    expect(text()).toContain(UNREAD_ADOPTION_REASON);
  });

  test("a failed machines read is said on the draft and in the list", async () => {
    open(split);
    delete served["/machines"];
    await mount("/drafts/drf_s");
    expect(bar()).toContain("Whether the imported machines are adopted was not read.");
    await mount("/changes");
    expect(listRow()[4]).toBe("Review and adopt (adoption not read)");
  });

  test("an imported machine the list does not hold is not read, not unadopted", async () => {
    open(split);
    served["/machines"] = { items: ids.slice(0, 9).map((_, i) => machine(i)) };
    await mount("/drafts/drf_s");
    expect(badge()).toContain("Open, not published");
    expect(bar()).toContain("Whether the imported machines are adopted was not read.");
  });

  test("with a new import beside thinner copies adopts only the new machine", async () => {
    machines((i) => (i === 9 ? { applied: null, desired: null, pendingConvergence: false } : {}));
    open(split);
    await mount("/drafts/drf_s");
    expect(badge()).toContain("Open, imports not adopted");
    expect(barAction()).toEqual(["Adopt these machines", "/drafts/drf_s/publish"]);
    served["/assignments"] = { items: [] };
    await mount("/drafts/drf_s/publish");
    await act(async () => void button("Adopt these machines")!.click());
    await settle();
    // The press begins with an assignment for each machine it adopts: the first is the new one's, not an adopted one's.
    expect(sent).toEqual(["/drafts/drf_s/assignments/mch_9x"]);
  });
});

// Which machines are adopted is read for an open draft that holds imports, and for nothing else.
describe("the machine list is not read", () => {
  test("by the drafts list where no open draft holds imports", async () => {
    served["/drafts"] = { items: [draft("drf_f", "Change NTP", "open", [fragment]), draft("drf_two", "Onboard orchard", "published", imports(all))] };
    await mount("/changes");
    expect(box.querySelector('[aria-label="Drafts"] table tbody tr')).not.toBeNull();
    expect(asked).toContain("/drafts");
    expect(asked).not.toContain("/machines");
  });

  test.each(["", "/publish"])("by an open draft without imports%s", async (step) => {
    served["/drafts/drf_f"] = draft("drf_f", "Change NTP", "open", [fragment]);
    served["/drafts"] = { items: [served["/drafts/drf_f"]] };
    await mount(`/drafts/drf_f${step}`);
    expect(asked).toContain("/drafts/drf_f");
    expect(asked).not.toContain("/machines");
  });
});

test("the empty fragment and profile lists say an open draft's one is not listed yet", () => {
  expect(noSources("fragment")).toContain("A fragment in an open draft is listed here only once that draft is published.");
  expect(noSources("profile")).toContain("A profile in an open draft is listed here only once that draft is published.");
});

test("an empty list of what belongs to one cluster speaks of the clusters the reader may see", () => {
  expect(noSources("fragment")).toMatch(/^No cluster you may see has a fragment of its own yet\./);
  expect(noSources("profile")).toMatch(/^No cluster you may see has a profile of its own yet\./);
});
