import { describe, expect, test } from "vitest";
import { placeRows, sheets, type Answer, type Setting, type Side, widerRows } from "./configuration-rows.ts";
import { schemaFor } from "./talos-schema.ts";

const side = (over: Partial<Side> = {}): Side => ({ place: "all", own: false, fragment: "base", revision: "frv_1", document: "", pointer: "/machine/kubelet/extraArgs", ...over });
const line = (over: { [K in keyof Setting]?: Setting[K] | undefined } = {}): Setting => ({
  document: "", pointer: "/machine/kubelet/extraArgs", value: "110", decidedBy: "place", from: side(), machines: ["mch_1", "mch_2"], overriddenBy: [], ...over,
}) as Setting;
const answer = (place: Answer["place"], settings: Setting[], machines = ["mch_1", "mch_2"]): Answer => ({
  place, machines: machines.map((id) => ({ id, name: id.replace("mch_", "m"), role: "worker" })), withoutRole: [], ownTextNotRead: true, readable: true, reason: null, notRead: [], compared: false, settings, refused: [], profiles: [], attached: [],
});

describe("the rows of a place", () => {
  test("a value, the fragment that gives it and what it beats", () => {
    const [row] = placeRows(answer("worker", [line({ value: "200", from: side({ place: "role", fragment: "big" }), beats: [side({ value: "110" })] })]));
    expect(row!.outcome).toEqual({ kind: "value", text: "200" });
    expect(row!.from).toMatchObject({ fragment: "big", place: "role", revision: "frv_1" });
    expect(row!.beats).toMatchObject([{ fragment: "base", place: "all", outcome: { kind: "value", text: "110" } }]);
    expect(row!.some).toBe(false);
  });
  test("a line about some of the place's machines says so", () => {
    const [row] = placeRows(answer("all", [line({ machines: ["mch_2"] })]));
    expect(row!.some).toBe(true);
    expect(row!.machines).toEqual(["mch_2"]);
  });
  test("a secret shows no value, a removed setting is left out, an undecided one shows every side", () => {
    const rows = placeRows(answer("all", [
      line({ pointer: "/a", value: undefined, secret: true }),
      line({ pointer: "/b", value: undefined, deleted: true }),
      line({ pointer: "/c", value: undefined, decidedBy: "undecided", from: undefined, sides: [side({ value: "1" }), side({ fragment: "other", value: "2" })] }),
    ]));
    expect(rows.map((r) => r.outcome.kind)).toEqual(["secret", "left-out", "undecided"]);
    expect(rows[2]!.sides.map((s) => [s.fragment, s.outcome])).toEqual([["base", { kind: "value", text: "1" }], ["other", { kind: "value", text: "2" }]]);
  });
  test("what narrower places say keeps its machines and its own setting", () => {
    const [row] = placeRows(answer("all", [line({ overriddenBy: [{ ...side({ place: "role", value: "200" }), own: false, place: "role", machines: ["mch_2"] }] })]));
    expect(row!.otherwise).toMatchObject([{ machines: ["mch_2"], outcome: { kind: "value", text: "200" }, place: "role" }]);
  });
});

// The closed section "From All machines" of a role's page: place=all, less what the role's machines take from their role.
describe("what a wider place gives at a role's place", () => {
  const over = (machines: string[], o: Partial<Side> = {}) => ({ ...side(o), own: false as const, place: (o.place ?? "role") as "role" | "machine", machines });
  test("a role fragment on one of two workers leaves the other", () => {
    const all = answer("all", [line({ overriddenBy: [over(["mch_1"], { value: "200" })] })]);
    const role = answer("worker", [line({ value: "200", machines: ["mch_1"], from: side({ place: "role" }) })]);
    expect(widerRows(all, role)).toMatchObject([{ machines: ["mch_2"], some: true, otherwise: [] }]);
  });
  test("a removed branch takes the machines off the settings below it", () => {
    const all = answer("all", [line({ pointer: "/machine/nodeLabels/tier", overriddenBy: [over(["mch_1", "mch_2"], { pointer: "/machine/nodeLabels", deleted: true })] })]);
    const role = answer("worker", [line({ pointer: "/machine/nodeLabels", value: undefined, deleted: true })]);
    expect(widerRows(all, role)).toEqual([]);
  });
  test("a removed setting inside a block that the role removes takes the role's machines off", () => {
    const all = answer("all", [line({ pointer: "/machine/nodeLabels/gone", value: undefined, deleted: true })]);
    const role = answer("worker", [line({ pointer: "/machine/nodeLabels", value: undefined, deleted: true, machines: ["mch_1"] })]);
    expect(widerRows(all, role)).toMatchObject([{ machines: ["mch_2"] }]);
  });
  test("a role that sets one setting inside a left-out block leaves the line, with the role's setting named on it", () => {
    const all = answer("all", [line({ pointer: "/machine/nodeLabels", value: undefined, deleted: true, overriddenBy: [over(["mch_1", "mch_2"], { pointer: "/machine/nodeLabels/rack", value: "r1" })] })]);
    const role = answer("worker", [line({ pointer: "/machine/nodeLabels/rack", value: "r1", from: side({ place: "role" }) })]);
    expect(widerRows(all, role)).toMatchObject([{ pointer: "/machine/nodeLabels", outcome: { kind: "left-out" }, machines: ["mch_1", "mch_2"], otherwise: [{ at: "v1alpha1 /machine/nodeLabels/rack" }] }]);
  });
  test("a role that takes out a key inside an empty block leaves the block's line", () => {
    const all = answer("all", [line({ pointer: "/machine/nodeLabels", value: "{}", overriddenBy: [over(["mch_1", "mch_2"], { pointer: "/machine/nodeLabels/rack", deleted: true })] })]);
    const role = answer("worker", [line({ pointer: "/machine/nodeLabels/rack", value: undefined, deleted: true })]);
    expect(widerRows(all, role)).toMatchObject([{ pointer: "/machine/nodeLabels", outcome: { kind: "value", text: "{}" }, machines: ["mch_1", "mch_2"] }]);
  });
  test("a role that says the same takes its machines off", () => {
    const all = answer("all", [line()]);
    const role = answer("worker", [line({ machines: ["mch_1", "mch_2"] })]);
    expect(widerRows(all, role)).toEqual([]);
  });
  test("a machine of another role is not counted, and a machine's own fragment stays named", () => {
    const all = answer("all", [line({ machines: ["mch_0", "mch_1", "mch_2"], overriddenBy: [over(["mch_2"], { place: "machine", value: "300" }), over(["mch_0"], { place: "machine", value: "9" })] })], ["mch_0", "mch_1", "mch_2"]);
    expect(widerRows(all, answer("worker", []))).toMatchObject([{ machines: ["mch_1", "mch_2"], some: false, otherwise: [{ machines: ["mch_2"] }] }]);
  });
});

describe("sheets", () => {
  const rowsOf = (...at: [string, string][]) => placeRows(answer("all", at.map(([document, pointer]) => line({ document, pointer, from: side({ document, pointer }) }))));
  test("one sheet per document, the old form one per block, in the schema's groups and with its help", async () => {
    const schema = await schemaFor("v1.14");
    if (!schema.form) throw new Error("no schema");
    const got = sheets(rowsOf(["", "/machine/features/diskQuotaSupport"], ["", "/machine/kubelet/nodeIP/validSubnets"], ["", "/machine/type"], ["VolumeConfig/EPHEMERAL", "/provisioning/maxSize"]), schema);
    expect(got.map((g) => g.group)).toEqual(["Disks and volumes", "The whole configuration, old form"]);
    expect(got[0]!.sheets.map((s) => [s.title, s.rows.map((r) => r.name)])).toEqual([["VolumeConfig EPHEMERAL", ["provisioning.maxSize"]]]);
    expect(got[1]!.sheets.map((s) => [s.title, s.rows.map((r) => r.name)])).toEqual([["machine.features", ["diskQuotaSupport"]], ["machine.kubelet", ["nodeIP.validSubnets"]], ["machine", ["type"]]]);
    expect(got[1]!.sheets[0]!.rows[0]!.help).toMatch(/project quota/);
    expect(got[0]!.sheets[0]!.rows[0]!.help).toBeDefined();
    // A field that the pinned schema no longer describes has no help, and is listed all the same.
    expect(got[1]!.sheets[1]!.rows[0]!.help).toBeUndefined();
  });
  test("a document's name is read as it stands, since only its kind is escaped", () => {
    const got = sheets(rowsOf(["ExtensionServiceConfig/rack~1west", "/environment"], ["ExtensionServiceConfig/rack/west", "/environment"]), undefined);
    expect(got.flatMap((g) => g.sheets.map((s) => s.title))).toEqual(["ExtensionServiceConfig rack~1west", "ExtensionServiceConfig rack/west"]);
  });
  test("without a schema every setting is still listed, and a whole document and an escaped name read back", () => {
    const got = sheets(rowsOf(["Odd~1Kind", ""], ["", "/machine/nodeLabels/a~1b~0c"]), undefined);
    expect(got.flatMap((g) => g.sheets.flatMap((s) => s.rows.map((r) => [s.title, r.name])))).toEqual([["machine.nodeLabels", "a/b~c"], ["Odd/Kind", "the whole document"]]);
  });
});
