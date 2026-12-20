// What the Write a rule page offers from a release (ginsys/bronzeward#1318, operator experience §5.10 "How a client
// reads what a release composes"): matched as the server matches a rule (internal/api/matching.go, composedSQL) and as
// `bronzewardctl rule create` reads it (cmd/bronzewardctl/rule_create.go, compose).

import { describe, expect, test } from "vitest";
import { composition, coverageLine, listed, releasesOf, ruleSentence, utcMinute } from "./rule-compose.ts";

type Rel = Parameters<typeof composition>[0];

const M1 = "mch_one", M2 = "mch_two", M3 = "mch_three";
const source = (kind: string, revision: string | null, more: Record<string, unknown> = {}) =>
  ({ kind, scope: "cluster", head: `${kind}-head`, revision, headRevision: 1, previous: null, adoptionRevision: null, ...more });
const release = (sources: unknown[], machines = [M1, M2]) => ({ id: "rel_a", cluster: "cl_a", sources, machines: machines.map((machine) => ({ machine })) }) as unknown as Rel;

const frag = (name: string, layer: string, cluster: string | null = "cl_a") => ({ name, layer, cluster, author: "idn_a", createdAt: "2026-11-20T09:00:00Z" });
const prof = (name: string, fragments: string[], cluster: string | null = null) => ({ name, fragments, cluster, author: "idn_a", createdAt: "2026-11-20T09:00:00Z" });
const asg = (machine: string, profiles: string[], fragments: Record<string, string[]> = {}) => ({ machine, profiles, fragments });

// The store the page reads through: undefined while a path is not answered, null when its read failed.
const store = (served: Record<string, unknown>) => (path: string) => served[path];
const served: Record<string, unknown> = {
  "/assignment-revisions/asr_1": asg(M1, ["base"]),
  "/assignment-revisions/asr_2": asg(M2, ["base"], { override: ["labels"], role: ["sysctls"] }),
  "/profile-revisions/prv_base": prof("base", ["frv_pin"]),
  "/fragment-revisions/frv_pin": frag("ntp", "role", null),
  "/fragment-revisions/frv_labels": frag("labels", "override"),
  "/fragment-revisions/frv_sys": frag("sysctls", "role"),
};
const sources = [
  source("assignment", "asr_1"), source("assignment", "asr_2"),
  source("profile", "prv_base", { scope: "library", adoptionRevision: 1, headRevision: null }),
  source("fragment", "frv_labels"), source("fragment", "frv_sys"),
  source("fragment", "frv_pin", { scope: "library", headRevision: null }),
  source("fragment", null),
];

describe("what a release composes for the chosen machines", () => {
  test("a machine's profiles, their pinned fragments and its own fragments, each by the release's source of that name", () => {
    const c = composition(release(sources), [M1, M2], store(served));
    expect(c.pending).toBe(false);
    expect(c.of.get(M1)).toEqual({ covered: true, composed: ["prv_base", "frv_pin"], failed: [] });
    expect(c.of.get(M2)).toEqual({ covered: true, composed: ["prv_base", "frv_pin", "frv_sys", "frv_labels"], failed: [] });
  });

  test("a fragment that is in the release only because a shared profile pins it never stands for a selected name", () => {
    const only = { ...served, "/assignment-revisions/asr_2": asg(M2, [], { role: ["ntp"] }) };
    const c = composition(release(sources), [M2], store(only));
    expect(c.of.get(M2)!.composed).toEqual([]);
    expect(c.of.get(M2)!.failed).toEqual(["the release names no source of the fragment ntp"]);
  });

  test("an adopted shared fragment stands for its name, and a name stands only in the layer it is selected in", () => {
    const more = {
      ...served,
      "/assignment-revisions/asr_2": asg(M2, [], { global: ["ntp"] }),
      "/fragment-revisions/frv_global": frag("ntp", "global", null),
      "/fragment-revisions/frv_role": frag("ntp", "role"),
    };
    const rel = release([...sources, source("fragment", "frv_global", { scope: "library", adoptionRevision: 2, headRevision: null }), source("fragment", "frv_role")]);
    expect(composition(rel, [M2], store(more)).of.get(M2)!.composed).toEqual(["frv_global"]);
  });

  test("a machine the release does not cover composes nothing", () => {
    const c = composition(release(sources), [M3], store(served));
    expect(c.of.get(M3)).toEqual({ covered: false, composed: [], failed: [] });
  });

  test("a read not yet answered keeps the composition pending, and asks for it", () => {
    const { "/fragment-revisions/frv_pin": _, ...rest } = served;
    const c = composition(release(sources), [M1], store(rest));
    expect(c.pending).toBe(true);
    expect(c.paths).toContain("/fragment-revisions/frv_pin");
  });

  test("a pinned fragment is offered only once its read has answered", () => {
    const { "/fragment-revisions/frv_pin": _, ...rest } = served;
    const c = composition(release(sources), [M1], store(rest));
    expect(c.of.get(M1)!.composed).toEqual(["prv_base"]);
    expect(listed(c, [M1], store(rest)).map((r) => r.id)).toEqual(["prv_base"]);
  });

  test("a failed read is named, and no content of the machine that needs it is offered", () => {
    const c = composition(release(sources), [M1, M2], store({ ...served, "/fragment-revisions/frv_sys": null }));
    expect(c.of.get(M2)).toEqual({ covered: true, composed: [], failed: ["/fragment-revisions/frv_sys was not read"] });
    expect(c.of.get(M1)!.composed).toEqual(["prv_base", "frv_pin"]);
  });

  test("a failed pin read and a failed assignment read take the machine's content away", () => {
    expect(composition(release(sources), [M1], store({ ...served, "/fragment-revisions/frv_pin": null })).of.get(M1)!.composed).toEqual([]);
    const lost = composition(release(sources), [M1, M2], store({ ...served, "/assignment-revisions/asr_1": null }));
    expect(lost.of.get(M1)).toEqual({ covered: true, composed: [], failed: ["/assignment-revisions/asr_1 was not read"] });
    expect(lost.of.get(M2)!.failed).toEqual([]);
  });

  test("with no machine chosen nothing is read", () => {
    expect(composition(release(sources), [], store({})).paths).toEqual([]);
  });

  test("the list shows each revision once, a profile's pins under it, with the chosen machines that compose it", () => {
    const c = composition(release(sources), [M1, M2], store(served));
    expect(listed(c, [M1, M2], store(served))).toEqual([
      { id: "prv_base", pinnedBy: undefined, machines: [M1, M2] },
      { id: "frv_pin", pinnedBy: "prv_base", machines: [M1, M2] },
      { id: "frv_sys", pinnedBy: undefined, machines: [M2] },
      { id: "frv_labels", pinnedBy: undefined, machines: [M2] },
    ]);
  });
});

describe("the line under the list for one chosen machine", () => {
  const named = (id: string) => `${id} (saved then)`;
  test("only ticked revisions, the unticked ones named, no content, or not covered", () => {
    expect(coverageLine("worker-1", { covered: true, composed: ["a", "b"], failed: [] }, new Set(["a", "b", "c"]), named)).toBe("worker-1: this release composes only ticked revisions.");
    expect(coverageLine("worker-1", { covered: true, composed: ["a", "b"], failed: [] }, new Set(["a"]), named)).toBe("worker-1: not ticked: b (saved then).");
    expect(coverageLine("worker-1", { covered: true, composed: [], failed: [] }, new Set(), named)).toBe("worker-1: this release composes no profile or fragment revision for it.");
    expect(coverageLine("worker-1", { covered: false, composed: [], failed: [] }, new Set(), named)).toBe("worker-1: this release does not cover it.");
    expect(coverageLine("worker-1", { covered: true, composed: [], failed: ["/x was not read"] }, new Set(), named)).toBe("worker-1: no content offered: /x was not read.");
  });
});

describe("the releases offered", () => {
  test("the cluster's releases, newest by publication time first, a tie by identifier", () => {
    const r = (id: string, cluster: string, publishedAt: string) => ({ id, cluster, publishedAt }) as never;
    const all = [r("rel_a", "cl_a", "2026-11-20T00:00:00Z"), r("rel_x", "cl_b", "2026-11-30T00:00:00Z"), r("rel_c", "cl_a", "2026-11-29T14:02:00Z"), r("rel_b", "cl_a", "2026-11-29T14:02:00Z")];
    expect(releasesOf(all, "cl_a").map((x) => x.id)).toEqual(["rel_c", "rel_b", "rel_a"]);
  });
});

describe("publication times finer than a millisecond", () => {
  test("the newer of two releases of one millisecond is first, whatever its identifier", () => {
    const r = (id: string, publishedAt: string) => ({ id, cluster: "cl_a", publishedAt }) as never;
    const newest = (...all: never[]) => releasesOf(all, "cl_a").map((x) => x.id);
    expect(newest(r("rel_z", "2026-11-29T14:02:00.1231Z"), r("rel_a", "2026-11-29T14:02:00.123900Z"))).toEqual(["rel_a", "rel_z"]);
    // A trimmed fraction is the same instant, so the identifier decides; none is before any.
    expect(newest(r("rel_a", "2026-11-29T14:02:00.5Z"), r("rel_b", "2026-11-29T14:02:00.500000Z"))).toEqual(["rel_b", "rel_a"]);
    expect(newest(r("rel_z", "2026-11-29T14:02:00Z"), r("rel_a", "2026-11-29T14:02:00.000001Z"))).toEqual(["rel_a", "rel_z"]);
  });
});

describe("the confirmation sentence (§5.10 step 8)", () => {
  const until = new Date("2026-12-07T00:12:30Z");
  const base = { days: 7, until, operation: "apply-config" as const, machines: ["worker-1", "worker-2"], cluster: "lab-a", count: 3 };
  const spec = "This records a standing approval rule written by you. For 7 days from when it is recorded (until about 7 Dec 2026 00:12 UTC), a plan to apply without a reboot made for worker-1 or worker-2 of lab-a, by anyone who can make one, is approved as it is made, with no person looking at it, when its release composes at least one profile or fragment revision for that machine, every one it composes is among the 3 chosen here, and it keeps the machine's applied import. The controller then sends it when its gates allow. The imported configuration and the hostname filled from the machine's name are not part of the list, and a release that drops some of the chosen revisions, or reorders the machine's own fragments, still fits. No rule approves a plan that already exists, a revert, a reboot, a control plane machine's plan, or the plans of the apply page, \"Adopt these machines\" and bronzewardctl apply. The rule ends when it expires, when a warden revokes it, or when the server sees that you no longer hold warden or your access is revoked; after a recovery it approves nothing.";

  test("an apply rule for named workers reads as the specification's sentence", () => {
    expect(ruleSentence(base)).toBe(spec);
    expect(utcMinute(until)).toBe("7 Dec 2026 00:12 UTC");
  });

  test("every worker, one day, one revision and three machines", () => {
    expect(ruleSentence({ ...base, machines: null })).toContain("made for any worker of lab-a, one added later included, by anyone");
    expect(ruleSentence({ ...base, days: 1, count: 1 })).toContain("For 1 day from when");
    expect(ruleSentence({ ...base, count: 1 })).toContain("every one it composes is the revision chosen here,");
    expect(ruleSentence({ ...base, machines: ["a", "b", "c"] })).toContain("made for a, b or c of lab-a");
    expect(ruleSentence({ ...base, machines: ["a"] })).toContain("made for a of lab-a");
  });

  test("a window says when the controller commits, the end, and that it cannot be changed", () => {
    const s = ruleSentence({ ...base, window: { from: "22:00", until: "04:00", timeZone: "Europe/Brussels" } });
    expect(s).toContain("The controller commits such a plan only inside this window, every day from 22:00 until 04:00 Europe/Brussels time (ending the next day);");
    expect(s).toContain("is never sent when none opens before the plan or this rule expires.");
    expect(s).toContain("A send begun just before the end can finish after it. A window cannot be changed: revoke the rule and write another.");
    expect(ruleSentence(base)).not.toContain("window");
  });

  test("an adoption says what it fits, that nothing changes on the machine, and nothing of the applied import or a send", () => {
    const s = ruleSentence({ ...base, operation: "adopt" });
    expect(s).toContain("a plan to adopt a machine made for worker-1 or worker-2 of lab-a");
    expect(s).toContain("when every profile and fragment revision its release composes for that machine is among those chosen here, a machine for which it composes none included. The adoption changes nothing on the machine, and no rule approves the adoption of a drifted machine.");
    expect(s).not.toContain("applied import");
    expect(s).not.toContain("The controller then sends it");
  });
});
