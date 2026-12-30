// The kinds of document a new fragment can start with (docs/spec/configuration-editing.md §4 item 11; ginsys/bronzeward#1359):
// every document kind of the pinned schema's top-level choice, by name and one line, and what each takes before it can be written.
// Every value is synthetic.

import { describe, expect, test } from "vitest";
import { buildConfigView, documentKinds, firstLine, KIND_GROUPS, kindGroup, type Node, OTHER_KINDS, schemaText, type KindChoice } from "./config-tree.ts";
import { schemaFor, type FormSchema } from "./talos-schema.ts";

import { secretFieldsFor, type SecretFields } from "./talos-secret-fields.ts";

const loaded = async (): Promise<{ schema: FormSchema; secrets: SecretFields }> => {
  const schema = await schemaFor("v1.14");
  const secrets = await secretFieldsFor("v1.14");
  if (!schema.form || !secrets.list) throw new Error("no schema or no secret list");
  return { schema, secrets };
};
const kinds = async (shared = false): Promise<KindChoice[]> => {
  const { schema, secrets } = await loaded();
  return documentKinds(schema, secrets, shared);
};
const named = (list: readonly KindChoice[], def: string): KindChoice => {
  const k = list.find((x) => x.def === def);
  if (k === undefined) throw new Error(`no kind ${def}`);
  return k;
};

describe("the text of the schema's descriptions", () => {
  test("the two characters backslash and n become a real line break, and real breaks stay", () => {
    expect(schemaText("One.\\nTwo.\\n\\nThree.")).toBe("One.\nTwo.\n\nThree.");
    expect(schemaText("  One.\nTwo.  ")).toBe("One.\nTwo.");
    expect(firstLine("One.\nTwo.")).toBe("One.");
    expect(firstLine("  \nOne.")).toBe("One.");
  });

  test("a real description of v1.14 that holds the two characters has none left, and its first line is its first sentence", async () => {
    const { schema } = await loaded();
    const raw = (schema.schema.$defs["block.RawVolumeConfigV1Alpha1"] as { description: string }).description;
    expect(raw).toContain("\\n");
    expect(schemaText(raw)).not.toContain("\\n");
    expect(firstLine(schemaText(raw))).toBe("RawVolumeConfig is a raw volume configuration document.");
  });
});

describe("the list of kinds a new document can be", () => {
  test("every top-level choice of the pinned schema is a kind, in the schema's order, and none else", async () => {
    const { schema } = await loaded();
    const want = schema.schema.oneOf.map((c) => c.$ref.replace(/^#\/\$defs\//, ""));
    expect(want).toHaveLength(89);
    expect((await kinds()).map((k) => k.def)).toEqual(want);
    expect((await kinds(true)).map((k) => k.def)).toEqual(want);
  });

  // ginsys/bronzeward#1212: the server takes no InlineDataVolumeConfig (compilation.md §2.3), so the chooser offers none.
  test("v1.15's list is every choice of its schema but InlineDataVolumeConfig, each in a named group", async () => {
    const schema = await schemaFor("v1.15");
    const secrets = await secretFieldsFor("v1.15");
    if (!schema.form || !secrets.list) throw new Error("no schema or no secret list");
    const all = schema.schema.oneOf.map((c) => c.$ref.replace(/^#\/\$defs\//, ""));
    const refused = all.filter((d) => d.includes("InlineDataVolumeConfig"));
    expect(refused).toHaveLength(1);
    for (const shared of [false, true]) expect(documentKinds(schema, secrets, shared).map((k) => k.def)).toEqual(all.filter((d) => d !== refused[0]));
    expect(all.filter((d) => kindGroup(d) === OTHER_KINDS)).toEqual([]);
  });

  // ginsys/bronzeward#1543, step 1: the chooser groups the kinds by the package the schema names each in.
  test("every kind of v1.14 stands in one named group and none in Other", async () => {
    const list = await kinds();
    const count = new Map<string, number>();
    for (const k of list) count.set(kindGroup(k.def), (count.get(kindGroup(k.def)) ?? 0) + 1);
    // etcd and virtual machines have documents of their own from v1.15 on.
    expect([...count.keys()].sort()).toEqual([...KIND_GROUPS].filter((g) => g !== OTHER_KINDS && g !== "etcd" && g !== "Virtual machines").sort());
    expect(count.has(OTHER_KINDS)).toBe(false);
    expect([...count.values()].reduce((a, b) => a + b, 0)).toBe(89);
    expect(kindGroup("network.BondConfigV1Alpha1")).toBe("Network");
    expect(kindGroup("block.RawVolumeConfigV1Alpha1")).toBe("Disks and volumes");
    expect(kindGroup("storage.RAIDArrayConfigV1Alpha1")).toBe("Disks and volumes");
    expect(kindGroup("v1alpha1.Config")).toBe("The whole configuration, old form");
    // A package a later Talos version adds is not lost: it stands under Other kinds.
    expect(kindGroup("brandnew.ThingConfigV1Alpha1")).toBe(OTHER_KINDS);
  });

  test("each kind has a name and one line of description with no line break and no backslash-n", async () => {
    for (const k of await kinds()) {
      expect(k.name, k.def).not.toBe("");
      expect(k.line, k.def).not.toBe("");
      expect(k.line, k.def).not.toMatch(/\n|\\n/);
    }
  });

  test("a kind is named as the document names itself: its kind, and the legacy document by what it is", async () => {
    const list = await kinds();
    expect(named(list, "network.DummyLinkConfigV1Alpha1").name).toBe("DummyLinkConfig");
    expect(named(list, "network.DummyLinkConfigV1Alpha1").head).toEqual({ apiVersion: "v1alpha1", kind: "DummyLinkConfig" });
    expect(named(list, "v1alpha1.Config").name).toBe("v1alpha1 configuration");
    expect(named(list, "v1alpha1.Config").head).toBeNull();
    expect(new Set(list.map((k) => k.name)).size).toBe(list.length);
  });

  test("a kind whose required fields the form can write takes them in the schema's order, never apiVersion or kind", async () => {
    const list = await kinds();
    const dummy = named(list, "network.DummyLinkConfigV1Alpha1");
    expect(dummy.route).toEqual({ form: true });
    expect(dummy.required.map((s) => [s.name, s.offer.kind])).toEqual([["name", "value"]]);
    const bond = named(list, "network.BondConfigV1Alpha1");
    expect(bond.route).toEqual({ form: true });
    expect(bond.required.map((s) => [s.name, s.offer.kind]).sort()).toEqual([["bondMode", "value"], ["links", "list"], ["name", "value"]]);
    expect(bond.required.find((s) => s.name === "bondMode")!.offer).toMatchObject({ kind: "value", type: "string" });
  });

  test("a required field the list names as secret is a reference, and a shared fragment, which holds none, is sent to the text editor", async () => {
    const wg = named(await kinds(), "network.WireguardConfigV1Alpha1");
    expect(wg.route).toEqual({ form: true });
    expect(wg.required.find((s) => s.name === "privateKey")!.offer.kind).toBe("secret");
    const shared = named(await kinds(true), "network.WireguardConfigV1Alpha1");
    expect(shared.route).toMatchObject({ form: false, why: "shared-secret", names: ["privateKey"] });
  });

  test("a required field with no way to add it (a free-form object) sends the kind to the text editor, naming the field", async () => {
    const pod = named(await kinds(), "k8s.KubeStaticPodConfigV1Alpha1");
    expect(pod.route).toMatchObject({ form: false, why: "free-form" });
    expect((pod.route as { names: readonly string[] }).names).toContain("pod");
  });

  test("a required object whose own settings are required is the text editor's, and a secret below a required field counts in a shared fragment", async () => {
    const list = await kinds();
    expect(named(list, "network.VethConfigV1Alpha1").route).toMatchObject({ form: false, why: "nested", names: ["peer"] });
    expect(named(list, "k8s.KubeServiceAccountConfigV1Alpha1").route).toMatchObject({ form: false, why: "nested", names: ["issuer"] });
    // The kinds of the legacy document and of one level of required values stay the form's.
    expect(named(list, "network.DummyLinkConfigV1Alpha1").route).toEqual({ form: true });
    const shared = await kinds(true);
    expect(named(shared, "network.WireguardConfigV1Alpha1").route).toMatchObject({ form: false, why: "shared-secret" });
  });

  test("a required map reaches a secret below its keys, and a required setting named version below a field counts as required", () => {
    const obj = (props: object, required: string[] = []) => ({ type: "object", properties: props, required });
    const doc = (kind: string, settings: unknown) => ({ description: `${kind}.`, properties: { apiVersion: { enum: ["v1"] }, kind: { enum: [kind] }, settings }, required: ["apiVersion", "kind", "settings"] });
    const schema = {
      form: true as const, contract: "v9",
      schema: {
        $id: "x", oneOf: [{ $ref: "#/$defs/x.A" }, { $ref: "#/$defs/x.B" }],
        $defs: {
          "x.A": doc("A", { type: "object", additionalProperties: obj({ password: { type: "string" }, label: { type: "string" } }) }),
          "x.B": doc("B", { type: "object", additionalProperties: obj({ version: { type: "string" }, label: { type: "string" } }, ["version"]) }),
        },
      },
    } as unknown as FormSchema;
    const secrets: SecretFields = { list: true, contract: "v9", coverage: () => "complete", listedBelow: () => false, secretAt: (_def, at) => (at.length === 3 && at[0] === "settings" && at[2] === "password" ? "talos" : null) };
    const own = documentKinds(schema, secrets, false);
    expect(own.map((k) => [k.name, k.route])).toEqual([["A", { form: true }], ["B", { form: false, why: "nested", names: ["settings"] }]]);
    expect(documentKinds(schema, secrets, true)[0]!.route).toMatchObject({ form: false, why: "shared-secret", names: ["settings"] });
  });

  test("a kind the secret list cannot read is sent to the text editor, and is still in the list", async () => {
    const k = named(await kinds(), "network.KubespanEndpointsConfigV1Alpha1");
    expect(k.route).toMatchObject({ form: false, why: "no-list" });
    expect(k.line).not.toBe("");
  });

  test("the legacy document requires nothing and offers one setting to start with", async () => {
    const legacy = named(await kinds(), "v1alpha1.Config");
    expect(legacy.route).toEqual({ form: true });
    expect(legacy.required).toEqual([]);
    expect(legacy.start?.settings.map((s) => s.name)).toEqual(expect.arrayContaining(["machine", "cluster"]));
    expect(legacy.start?.settings.map((s) => s.name)).not.toContain("version");
  });

  test("the help of a field is read through the same helper: no description of the pinned schema keeps the two characters", async () => {
    const { schema } = await loaded();
    const all = JSON.stringify(Object.values(schema.schema.$defs).map((d) => (d as { description?: string }).description ?? ""));
    expect(all).toContain("\\\\n");
    expect(schemaText(all)).not.toContain("\\n");
  });
});

// Two settings can carry a password or key that Talos's own list does not name, so the addendum names them (ginsys/bronzeward#1731).
describe("a join token in a URL and a credential in a header are references in the form", () => {
  const fieldsOf = async (text: string) => {
    const { schema, secrets } = await loaded();
    const v = buildConfigView(text, schema, { edits: { secrets } });
    if (!v.ok) throw new Error(v.code);
    return v.docs[0]!.fields;
  };

  test("the SideroLink API URL", async () => {
    const url = (await fieldsOf("apiVersion: v1alpha1\nkind: SideroLinkConfig\napiUrl: https://siderolink.example.test/?jointoken=synth\n")).find((f) => f.name === "apiUrl")!;
    expect(url.node.kind).toBe("secret");
  });

  test("a header of an external manifest", async () => {
    const headers = (await fieldsOf("apiVersion: v1alpha1\nkind: KubeExternalManifestConfig\nname: cni\nheaders:\n  Authorization: synth-value\n")).find((f) => f.name === "headers")!;
    expect((headers.node as Extract<Node, { kind: "map" }>).rows.map((r) => r.node.kind)).toEqual(["secret"]);
  });
});
