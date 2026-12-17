// The pins a draft's fragment proposals leave behind (ginsys/bronzeward#1444): which profiles the rule looks at, which of their pins
// are stale, and the one list a press sends. The rule mirrors the server's pin check for a cluster profile (internal/api/pipeline.go
// checkSelections): a pin is its fragment's revision after the draft, for each profile the draft names and each a machine selects.

import { describe, expect, test } from "vitest";
import { candidates, movedAll, proposals, selectedAssignments, staleOf } from "./stale-pins.ts";

const fragment = (name: string, revision: string | null, number: number | null = 4, scope?: "library") => ({ kind: "fragment", name, revision, number, ...(scope !== undefined && { scope }) });
const profile = (name: string, revision: string | null, scope?: "library") => ({ kind: "profile", name, revision, number: 2, ...(scope !== undefined && { scope }) });
const assignment = (machine: string, revision: string | null) => ({ kind: "assignment", machine, revision, number: 2 });
const profileHead = (name: string, revision: string | null, cluster: string | null = "cl_a") => ({ name, revision, cluster });
const assignmentHead = (machine: string, revision: string | null, cluster = "cl_a") => ({ machine, revision, cluster });

describe("proposals: what the draft saves of each cluster fragment", () => {
  test("a cluster fragment with a revision is a proposal, by name", () => {
    expect(proposals([fragment("s3-handover", "frv_4", 4)])).toEqual(new Map([["s3-handover", { revision: "frv_4", number: 4 }]]));
  });

  test("a removal, a shared fragment and a profile are no proposal", () => {
    expect(proposals([fragment("a", null, null), fragment("b", "frv_b", 1, "library"), profile("c", "prv_c")]).size).toBe(0);
  });
});

describe("selectedAssignments: the assignment revisions after the draft, one per machine", () => {
  test("the draft's own assignment entry replaces the head of that machine, and a removal selects nothing", () => {
    const heads = [assignmentHead("m1", "asr_1"), assignmentHead("m2", "asr_2"), assignmentHead("m3", "asr_3"), assignmentHead("m4", "asr_4", "cl_other")];
    expect(selectedAssignments([assignment("m1", "asr_new"), assignment("m2", null)], heads, "cl_a")).toEqual(["asr_new", "asr_3"]);
  });

  test("a machine the draft gives an assignment that has no head is selected too, and a head with no revision is not", () => {
    expect(selectedAssignments([assignment("m9", "asr_9")], [assignmentHead("m1", null)], "cl_a")).toEqual(["asr_9"]);
  });
});

describe("candidates: the profile revisions the rule reads, after the draft", () => {
  const heads = [profileHead("workers", "prv_w"), profileHead("edge", "prv_e"), profileHead("lib", "prv_l", null), profileHead("elsewhere", "prv_x", "cl_other"), profileHead("gone", null)];

  test("the draft's own profile entry is read, flagged as the draft's, in place of the head", () => {
    expect(candidates([profile("workers", "prv_new")], heads, "cl_a", new Set(["workers"]))).toEqual([{ profile: "workers", revision: "prv_new", drafted: true }]);
  });

  test("a head is read only when a machine selects it, and only a cluster's own head with a revision", () => {
    expect(candidates([], heads, "cl_a", new Set(["workers", "lib", "elsewhere", "gone", "unknown"]))).toEqual([{ profile: "workers", revision: "prv_w", drafted: false, base: "prv_w" }]);
  });

  test("a profile the draft removes or keeps shared is not read, and a profile the draft names that a machine selects is read once", () => {
    expect(candidates([profile("workers", null), profile("edge", "prv_s", "library")], heads, "cl_a", new Set(["workers", "edge"]))).toEqual([{ profile: "edge", revision: "prv_e", drafted: false, base: "prv_e" }]);
    expect(candidates([profile("workers", "prv_new")], heads, "cl_a", new Set(["workers"]))).toHaveLength(1);
  });

  test("a detached profile (a cluster copy beside the removal of its shared name) keeps its own refusal and is not read; control: the same entry with no removal is", () => {
    const detached = { kind: "adoption", of: "profile", name: "workers", revision: null };
    expect(candidates([profile("workers", "prv_copy"), detached], heads, "cl_a", new Set(["workers"]))).toEqual([]);
    expect(candidates([profile("workers", "prv_copy"), { ...detached, name: "other" }, { ...detached, of: "fragment" }], heads, "cl_a", new Set(["workers"]))).toEqual([{ profile: "workers", revision: "prv_copy", drafted: true }]);
  });
});

describe("staleOf: a pin that is not its fragment's revision after the draft", () => {
  const draftProposals = proposals([fragment("s3-handover", "frv_4", 4)]);
  const read = (id: string) => ({ frv_3: { name: "s3-handover", number: 3 }, frv_4: { name: "s3-handover", number: 4 }, frv_o: { name: "other", number: 1 } })[id as "frv_3"];
  const workers = { profile: "workers", revision: "prv_w", drafted: false, base: "prv_w" };

  test("an older revision of a proposed fragment is stale, with both numbers and the place of the pin", () => {
    expect(staleOf(workers, ["frv_o", "frv_3"], read, draftProposals)).toEqual({
      kind: "stale",
      entries: [{ profile: "workers", fragment: "s3-handover", pinned: 3, proposed: 4, proposedRevision: "frv_4", index: 1, drafted: false, base: "prv_w" }],
    });
  });

  test("control: a profile that already pins the proposal has no stale pin", () => {
    expect(staleOf(workers, ["frv_o", "frv_4"], read, draftProposals)).toEqual({ kind: "stale", entries: [] });
  });

  test("control: a pin of a fragment the draft does not propose is none", () => {
    expect(staleOf(workers, ["frv_o"], read, draftProposals)).toEqual({ kind: "stale", entries: [] });
  });

  test("a pin whose name is not read makes the profile unread, never clean", () => {
    expect(staleOf(workers, ["frv_o", "frv_unread"], read, draftProposals)).toEqual({ kind: "unread", profile: "workers" });
  });

  test("with no proposal nothing is stale, whatever the names", () => {
    expect(staleOf(workers, ["frv_3"], read, new Map())).toEqual({ kind: "stale", entries: [] });
  });
});

describe("movedAll: the list one press sends", () => {
  test("only the pin at that place is replaced, and the order stays", () => {
    expect(movedAll(["a", "b", "c"], [{ index: 1, revision: "z" }])).toEqual(["a", "z", "c"]);
  });

  test("every stale pin of the profile moves in the one list, because the server checks each pin of a cluster profile", () => {
    expect(movedAll(["a", "b", "c"], [{ index: 0, revision: "x" }, { index: 2, revision: "z" }])).toEqual(["x", "b", "z"]);
  });

  test("a revision the list already holds is not pinned twice: the stale pin is dropped", () => {
    expect(movedAll(["a", "b", "z"], [{ index: 1, revision: "z" }])).toEqual(["a", "z"]);
  });

  test("the list read is never changed", () => {
    const pins = ["a", "b"];
    movedAll(pins, [{ index: 0, revision: "z" }]);
    expect(pins).toEqual(["a", "b"]);
  });
});
