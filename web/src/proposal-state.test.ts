import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { acceptBody, confirmation, forWhom, leftOutWords, nameProblems, nothingToPropose, refusedWords, settingCount, settingsWords, whyNotOffered, type Proposal } from "./proposal-state.ts";

const cases = JSON.parse(readFileSync(new URL("./setting-count-cases.json", import.meta.url), "utf8")) as { cases: { name: string; doc: string; want: number }[] };

describe("settingCount", () => {
  // The cases bronzewardctl is tested on too: the two clients count alike.
  for (const c of cases.cases) it(c.name, () => expect(settingCount(c.doc)).toBe(c.want));
  it("counts a text that is not YAML as none", () => expect(settingCount("a: [1, 2\n")).toBe(0));
});

describe("words", () => {
  it("counts in the singular", () => {
    expect(settingsWords(1)).toBe("1 setting");
    expect(settingsWords(0)).toBe("0 settings");
    expect(settingsWords(14)).toBe("14 settings");
  });
  it("says whom a proposal is for", () => {
    expect(forWhom("cluster", null)).toBe("All machines");
    expect(forWhom("role", "controlplane")).toBe("Control plane machines");
    expect(forWhom("role", "worker")).toBe("Workers");
  });
  it("says each reason a machine is left out, as the table of the specification does", () => {
    const reasons = ["not-readable", "release-waits", "assignment-full", "no-applied", "recovery-mode-active", "not-composed", "unsupported-reference", "key-differs"] as const;
    const said = new Set(reasons.map((reason) => leftOutWords({ machine: "m", reason }, [])));
    // unsupported-reference and key-differs share one sentence; every other reason has its own.
    expect(said.size).toBe(reasons.length - 1);
    for (const s of said) expect(s).not.toMatch(/does not know it/);
  });
  it("says the places of a machine that would get different settings", () => {
    expect(leftOutWords({ machine: "m", verdict: "not-same" }, ["machine config, machine.sysctls", "second"])).toBe("This machine would get different settings: machine config, machine.sysctls; second.");
  });
  it("says a reason it does not know, never a guess", () => {
    expect(leftOutWords({ machine: "m", reason: "new-reason" as never }, [])).toBe("Left out, reason new-reason (this console does not know it).");
  });
  it("says why a group offers no proposal", () => {
    expect(whyNotOffered("one-machine")).toBe("Only one machine");
    expect(whyNotOffered("nothing-common")).toBe("No setting is shared");
    expect(whyNotOffered("too-large")).toBe("Too large for one fragment");
    expect(whyNotOffered("none-covered")).toBe("Fewer than two machines could be compared as the same");
  });
  it("says that no setting repeats only when every group is nothing-common or one-machine", () => {
    const g = (why: "one-machine" | "nothing-common" | "too-large") => ({ name: "n", layer: "cluster" as const, role: null, why, leftOut: [] });
    expect(nothingToPropose([g("nothing-common"), g("one-machine")])).toBe("No setting repeats on enough machines.");
    expect(nothingToPropose([g("nothing-common"), g("too-large")])).toBe("Nothing can be proposed now.");
    expect(nothingToPropose([])).toBe("Nothing can be proposed now.");
  });
});

describe("names", () => {
  const p = (proposal: string, name: string) => ({ proposal, name });
  it("accepts a valid name", () => expect(nameProblems([p("a", "shared-settings"), p("b", "w1")]).size).toBe(0));
  it("refuses a name that is not valid", () => {
    for (const bad of ["", "-a", "a-", "A", "a_b", "a.b", "a".repeat(64)]) expect(nameProblems([p("a", bad)]).get("a"), bad).toMatch(/1 to 63/);
    expect(nameProblems([p("a", "a".repeat(63))]).size).toBe(0);
  });
  it("refuses a name another ticked proposal has, on both", () => {
    const m = nameProblems([p("a", "same"), p("b", "same"), p("c", "other")]);
    expect([...m.keys()].sort()).toEqual(["a", "b"]);
  });
});

describe("the acceptance", () => {
  const proposal = (name: string, machines: string[]): Proposal => ({ name, layer: "cluster", role: null, document: "a: 1\n", covers: machines.map((machine) => ({ machine, verdict: "same" as const })), leftOut: [] });
  it("sends the fingerprint and, for each ticked proposal, its name, the fragment's name and the machines it covered", () => {
    expect(acceptBody("f".repeat(64), [{ proposal: proposal("shared-settings", ["m1", "m2"]), name: "mine" }])).toEqual({ fingerprint: "f".repeat(64), accept: [{ proposal: "shared-settings", name: "mine", machines: ["m1", "m2"] }] });
  });
  it("words the confirmation as the specification does, with nothing typed back", () => {
    expect(confirmation({ names: ["shared-settings", "worker-settings"], where: "a new draft of lab-a", machines: ["cp-1", "cp-2", "worker-1", "worker-2"] })).toBe(
      "This puts the 2 ticked fragments, shared-settings and worker-settings, into a new draft of lab-a, takes the same settings out of the imported configuration of cp-1, cp-2, worker-1 and worker-2, and adds the fragments to each machine's assignment. "
      + "Nothing is published and nothing reaches a machine until you publish the draft and a plan is approved. The settings become readable to everyone who can read fragments. "
      + "Bronzeward projected that each of the 4 machines gets the same configuration; that compares texts only.");
  });
  it("words a refusal by its code and rule, and leaves any other to the words of every write", () => {
    const words = (code: string, rule?: string) => refusedWords(code, rule, "lab-a");
    expect(words("stale-input")).toBe("These machines changed since you read the proposals, so nothing was written. The proposals are read again below.");
    expect(words("conflict", "draft-not-clean")).toMatch(/already holds changes/);
    expect(words("conflict", "name-taken")).toBe("A fragment with that name exists in lab-a. Choose another name.");
    expect(words("validation-failed", "proposal")).toMatch(/once/);
    expect(words("validation-failed", "machines")).toMatch(/at least two/);
    expect(words("validation-failed", "name")).toMatch(/used twice/);
    expect(words("dependency-unavailable", "deadline")).toMatch(/Try again/);
    expect(words("recovery-mode-active")).toMatch(/recovery/);
    expect(words("forbidden")).toBeUndefined();
  });
});
