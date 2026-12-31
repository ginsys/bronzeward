// The fragments that stand, read from the configuration answers (ginsys/bronzeward#1731).

import { describe, expect, test } from "vitest";
import { type Answer, type MachineAnswer } from "./configuration-rows.ts";
import { linesAt, standing } from "./standing.ts";

const side = (fragment: string, revision: string, place: string, over: object = {}) => ({ place, own: false, fragment, revision, layer: "cluster", document: "", pointer: "/a", ...over });
const place = (settings: object[], over: object = {}) => ({ place: "all", machines: [], withoutRole: [], readable: true, notRead: [], settings, ...over }) as unknown as Answer;

describe("the fragments that stand", () => {
  test("each revision once, with the machines of every line that names it, the beaten and the same ones too", () => {
    const got = standing([
      place([
        { from: side("time", "frv_t", "all"), beats: [side("old", "frv_o", "all")], same: [side("twin", "frv_w", "all")], machines: ["m1"], overriddenBy: [{ ...side("nic", "frv_n", "machine"), machines: ["m1"] }] },
        { from: side("time", "frv_t", "all"), sides: [{ place: "machine", own: true, document: "", pointer: "/a" }], machines: ["m2"], overriddenBy: [] },
      ]),
    ]);
    expect(got.map((s) => [s.name, s.revision, s.kind, [...s.machines].sort()])).toEqual([
      ["time", "frv_t", "all", ["m1", "m2"]], ["old", "frv_o", "all", ["m1"]], ["twin", "frv_w", "all", ["m1"]],
    ]);
  });

  test("a machine's answer speaks for that machine alone", () => {
    const got = standing([{ machine: { id: "m3" }, readable: true, settings: [{ from: side("nic", "frv_n", "machine") }] } as unknown as MachineAnswer]);
    expect(got.map((s) => [s.name, s.kind, [...s.machines]])).toEqual([["nic", "machine", ["m3"]]]);
  });

  test("a profile's copy is told from one that is attached by itself", () => {
    const [s] = standing([place([
      { from: side("time", "frv_t", "all", { profile: "os" }), machines: ["m1"], overriddenBy: [] },
      { from: side("time", "frv_t", "all"), machines: ["m2"], overriddenBy: [] },
    ])]);
    expect([[...s!.machines].sort(), [...s!.direct], [...s!.profiles].map(([p, at]) => [p, [...at]])]).toEqual([["m1", "m2"], ["m2"], [["os", ["m1"]]]]);
  });

  test("what an unreadable place names is listed, its place taken from its layer", () => {
    const got = standing([place([], { readable: false, notRead: [{ fragments: [{ fragment: "bad", layer: "role", revision: "frv_b" }], machines: ["m2"] }] })]);
    expect(got.map((s) => [s.name, s.kind, [...s.machines], [...s.direct]])).toEqual([["bad", "role", ["m2"], ["m2"]]]);
  });
});

describe("the lines of a page", () => {
  const stood = standing([place([
    { from: side("zeta", "frv_z", "all"), machines: ["m1", "m2", "m3"], overriddenBy: [] },
    { from: side("time", "frv_t", "role"), machines: ["m2"], overriddenBy: [] },
    { from: side("elsewhere", "frv_e", "role"), machines: ["m1"], overriddenBy: [] },
  ])]);

  test("the page's own place first, then the others, each with how many of the page's machines have it", () => {
    expect(linesAt(stood, "role", ["m2", "m3"]).map((l) => [l.stood.name, l.here, l.on])).toEqual([["time", true, 1], ["zeta", false, 2]]);
  });
});
