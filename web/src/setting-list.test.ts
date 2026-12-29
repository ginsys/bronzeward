import { readFileSync } from "node:fs";
import { describe, expect, test } from "vitest";
import { parse } from "yaml";
import { fieldFor, typed } from "./change-value.ts";
import { takesAt } from "./config-tree.ts";
import { CARD_KINDS, type Findable, findable, search, targetOf } from "./setting-list.ts";
import { contractsWithForm, type FormSchema, schemaFor } from "./talos-schema.ts";
import { type SecretFields, secretFieldsFor } from "./talos-secret-fields.ts";

async function load(contract: string) {
  const schema = (await schemaFor(contract)) as FormSchema;
  const secrets = (await secretFieldsFor(contract)) as SecretFields;
  return { schema, secrets, all: findable(schema, secrets) };
}

const word = (s: Findable) => `${s.kind || "v1alpha1"} /${s.path.join("/")}`;

describe.each(contractsWithForm())("the settings of Talos %s that can be added", (contract) => {
  test("each offered one names one path, and none is a password or key", async () => {
    const { secrets, all } = await load(contract);
    const offered = all.filter((s) => s.not === undefined);
    const targets = offered.map((s) => targetOf(s, "one", "key"));
    expect(new Set(targets.map((t) => `${t.document} ${t.pointer}`)).size).toBe(offered.length);
    expect(targets.every((t) => t.pointer.startsWith("/") && !t.pointer.includes("*"))).toBe(true);
    expect(offered.filter((s) => secrets.secretAt(s.def, s.path) !== null).map(word)).toEqual([]);
  });
});

describe("the list of Talos v1.14", () => {
  test("offers 254 settings, 14 of them under a name that the person types", async () => {
    const { all } = await load("v1.14");
    const offered = all.filter((s) => s.not === undefined);
    expect(offered).toHaveLength(254);
    expect(offered.filter((s) => s.path.includes("*"))).toHaveLength(14);
  });

  // What is typed for a setting of another shape than the decoder's is refused by every press.
  test("every offered setting has the shape that Talos's decoder reads", async () => {
    type Read = { kind: string; fields?: Record<string, Read>; elem?: Read };
    const decoder = JSON.parse(readFileSync(new URL("../../internal/compile/decodeschema/v1.14.json", import.meta.url), "utf8")) as Record<string, Record<string, Read>>;
    const { schema, all } = await load("v1.14");
    const wrong = all.filter((s) => s.not === undefined).filter((s) => {
      let read: Read | undefined = s.kind === "" ? decoder["v1alpha1"]![""] : decoder[s.kind]!["v1alpha1"];
      for (const t of s.path) read = t === "*" ? read?.elem : read?.fields?.[t];
      const takes = takesAt(schema, s.kind, s.path);
      // A certificate is bytes to the decoder, typed as one text. Where no plain value is taken, the value is typed as YAML.
      return read === undefined || (takes !== undefined && takes !== "yaml" && s.path.at(-1) !== "crt" && (read.kind === "list") !== (takes.type === "list"));
    });
    expect(wrong.map(word)).toEqual([]);
  });

  test.each(["ExternalVolumeConfig /filesystemType", "VolumeConfig /encryption/provider", "RAIDArrayConfig /level"])("%s, for which the schema allows one value, is a setting", async (name) => {
    const { all } = await load("v1.14");
    const found = all.find((s) => word(s) === name)!;
    expect(found.not).toBeUndefined();
  });

  test("a list of port numbers and ranges is typed as YAML, so that a number stays a number", async () => {
    const { schema } = await load("v1.14");
    expect(takesAt(schema, "NetworkRuleConfig", ["portSelector", "ports"])).toBe("yaml");
  });

  // The schema decides it, not the values that stand there: a list of ranges only reads as a list of texts.
  test.each<[string, string]>([["ranges only", "- 100-200\n"], ["numbers only", "- 443\n- 80\n"], ["both", "- 80\n- 100-200\n"], ["no item", "[]\n"]])("a list of ports with %s is edited as YAML, as it was read", async (_, from) => {
    const { schema } = await load("v1.14");
    const field = fieldFor(takesAt(schema, "NetworkRuleConfig", ["portSelector", "ports"]), from);
    expect([field.kind, field.text]).toEqual(["yaml", from]);
  });

  test("a number typed into a list of ranges goes out as a number, and a range as a text", async () => {
    const { schema } = await load("v1.14");
    const field = fieldFor(takesAt(schema, "NetworkRuleConfig", ["portSelector", "ports"]), "- 100-200\n");
    const sent = typed(field, "- 1000-2000\n- 443\n") as { yaml: string };
    expect(parse(sent.yaml)).toEqual(["1000-2000", 443]);
  });

  test.each<[string, string]>([
    ["v1alpha1 /machine/token", "secret"],
    ["KubeNodeConfig /annotations/*", "secret"],
    ["VolumeConfig /encryption/keys", "secret-list"],
    ["BGPInstanceConfig /neighbors", "secret-list"],
    ["LinkConfig /mtu", "card"],
    ["v1alpha1 /machine/type", "role"],
    ["SysctlConfig /apiVersion", "naming"],
    ["VolumeConfig /name", "naming"],
    ["KubeletConfig /config", "block"],
    ["KubeSpanEndpoints /extraAnnouncedEndpoints", "unlisted"],
    ["SideroLinkConfig /apiUrl", "secret"],
    ["KubeExternalManifestConfig /headers/*", "secret"],
    // The schema shows a block; the decoder reads a list of blocks.
    ["v1alpha1 /machine/acceptedCAs", "block"],
  ])("%s is found and not offered: %s", async (name, why) => {
    const { all } = await load("v1.14");
    expect(all.find((s) => word(s) === name)?.not).toBe(why);
  });

  test("a key with / and ~ is escaped, and a document that takes a name carries it", async () => {
    const { all } = await load("v1.14");
    const one = (name: string) => all.find((s) => word(s) === name)!;
    expect(targetOf(one("KubeNodeConfig /labels/*"), "", "a/b~c")).toEqual({ document: "KubeNodeConfig", pointer: "/labels/a~1b~0c" });
    expect(targetOf(one("KubeExternalManifestConfig /headers/*"), "cni", "Accept")).toEqual({ document: "KubeExternalManifestConfig/cni", pointer: "/headers/Accept" });
    expect(targetOf(one("v1alpha1 /machine/certSANs"), "", "")).toEqual({ document: "", pointer: "/machine/certSANs" });
  });

  test("the network card documents are the ones the server refuses", () => {
    const go = readFileSync(new URL("../../internal/api/changes.go", import.meta.url), "utf8");
    const list = /var cardKinds = \[\]string\{([^}]*)\}/.exec(go)![1]!;
    expect(CARD_KINDS).toEqual([...list.matchAll(/"([^"]+)"/g)].map((m) => m[1]));
  });

  test("a setting that needs others says which its kind also needs", async () => {
    const { all } = await load("v1.14");
    expect(all.find((s) => word(s) === "KubeClusterConfig /endpoint")?.needs).toEqual(["clusterName"]);
  });

  test("a setting is found by part of its name, newer documents before the old form", async () => {
    const { all } = await load("v1.14");
    expect(search(all, "Kubelet ima").hits.map(word)[0]).toBe("KubeletConfig /image");
    expect(search(all, "certsans").hits.map(word)).toContain("v1alpha1 /machine/certSANs");
    const args = search(all, "extraargs").keyed.map(word);
    expect(args.indexOf("KubeletConfig /extraArgs/*")).toBeLessThan(args.indexOf("v1alpha1 /cluster/etcd/extraArgs/*"));
    expect(search(all, "  ").hits).toEqual([]);
    expect(search(all, "  ").keyed).toEqual([]);
  });

  test.each(["sysctl", "labels"])("searching %s lists no setting that names a document", async (typed) => {
    const { all } = await load("v1.14");
    expect(search(all, typed).hits.filter((s) => s.not === "naming").map(word)).toEqual([]);
  });

  test("a setting that names a document is listed where nothing else has the words", async () => {
    const { all } = await load("v1.14");
    expect(search(all, "kubeletconfig apiversion").hits.map(word)).toEqual(["KubeletConfig /apiVersion"]);
  });

  test("it says whether anything has the words, among the hits and the settings under a typed name", async () => {
    const { all } = await load("v1.14");
    expect(search(all, "sysctl").found).toBe(true);
    expect(search(all, "vm.max_map_count").found).toBe(false);
  });

  test("a name that stands in no schema finds the settings that take a name, and nothing else", async () => {
    const { all } = await load("v1.14");
    const found = search(all, "vm.max_map_count");
    expect(found.hits).toEqual([]);
    expect(found.keyed.map(word)).toContain("SysctlConfig /params/*");
    expect(found.keyed).toHaveLength(14);
  });

  test("a setting that takes one text or a list of texts takes a text", async () => {
    const { schema } = await load("v1.14");
    expect(takesAt(schema, "KubeletConfig", ["extraArgs", "max-pods"])).toEqual({ type: "string" });
  });
});
