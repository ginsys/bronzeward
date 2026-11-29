import { readdirSync, readFileSync } from "node:fs";
import { describe, expect, test } from "vitest";
import { contractsWithSecretList, secretFieldsFor, type SecretFields } from "./talos-secret-fields.ts";

const dir = new URL("./talos-secret-fields/", import.meta.url);

const list = async (contract: string): Promise<SecretFields> => {
  const r = await secretFieldsFor(contract);
  if (!r.list) throw new Error(`no list for ${contract}: ${r.reason}`);
  return r;
};

const split = (path: string): string[] => path.split("/").filter((t) => t !== "");

describe("the secret-field list of v1.14, as built", () => {
  test("a field the machinery redacts is talos, wherever it sits", async () => {
    const f = await list("v1.14");
    expect(f.contract).toBe("v1.14");
    expect(f.secretAt("v1alpha1.Config", split("machine/token"))).toBe("talos");
    expect(f.secretAt("v1alpha1.Config", split("machine/ca/key"))).toBe("talos");
    expect(f.secretAt("network.WireguardConfigV1Alpha1", ["privateKey"])).toBe("talos");
  });

  test("a list row is one token: every index matches, and a longer or shorter path does not", async () => {
    const f = await list("v1.14");
    for (const i of ["0", "1", "12"]) {
      expect(f.secretAt("network.WireguardConfigV1Alpha1", ["peers", i, "presharedKey"])).toBe("talos");
      expect(f.secretAt("v1alpha1.Config", split(`machine/network/interfaces/${i}/wireguard/privateKey`))).toBe("talos");
    }
    expect(f.secretAt("network.WireguardConfigV1Alpha1", ["peers", "presharedKey"])).toBeNull();
    expect(f.secretAt("network.WireguardConfigV1Alpha1", ["peers", "0", "publicKey"])).toBeNull();
  });

  test("a map key is one token: any key matches, and the match is by shape and not by name", async () => {
    const f = await list("v1.14");
    // an annotation value is on the hand-kept table: the key under it is any key
    for (const key of ["a", "example.com/token", "*", "0"]) {
      expect(f.secretAt("k8s.KubeNodeConfigV1Alpha1", ["annotations", key])).toBe("gap");
    }
    expect(f.secretAt("k8s.KubeNodeConfigV1Alpha1", ["annotations"])).toBeNull();
    expect(f.secretAt("k8s.KubeNodeConfigV1Alpha1", ["labels", "a"])).toBeNull();
  });

  test("every path below a listed path is secret, and no path above or beside it", async () => {
    const f = await list("v1.14");
    // Talos redacts every key named secret inside this free-form object, so the addendum names the whole object.
    const etcd = "k8s.KubeEtcdEncryptionConfigV1Alpha1";
    expect(f.secretAt(etcd, ["config"])).toBe("gap");
    expect(f.secretAt(etcd, ["config", "resources", "0", "providers"])).toBe("gap");
    expect(f.secretAt(etcd, split("config/resources/0/providers/0/aescbc/keys/0/secret"))).toBe("gap");
    expect(f.secretAt(etcd, [])).toBeNull();
    expect(f.secretAt(etcd, ["configuration", "x"])).toBeNull();
    // below a path the machinery lists, too: a match that is too wide only shows a reference control
    expect(f.secretAt("network.WireguardConfigV1Alpha1", ["peers", "0", "presharedKey", "x"])).toBe("talos");
    expect(f.secretAt("network.WireguardConfigV1Alpha1", ["peers", "0"])).toBeNull();
  });

  test("a path not in either list is null, and null claims no more than that", async () => {
    const f = await list("v1.14");
    expect(f.secretAt("network.HostnameConfigV1Alpha1", ["hostname"])).toBeNull();
    expect(f.secretAt("v1alpha1.Config", split("machine/network/hostname"))).toBeNull();
    expect(f.secretAt("v1alpha1.Config", [])).toBeNull();
    // a definition with no entry at all
    expect(f.secretAt("no.Such", ["a"])).toBeNull();
    for (const name of ["constructor", "__proto__", "toString"]) expect(f.secretAt(name, ["a"])).toBeNull();
  });

  test("the addendum names what Talos does not mark, and the list says which of the two named a field", async () => {
    const f = await list("v1.14");
    expect(f.secretAt("runtime.EtcFileConfigV1Alpha1", ["contents"])).toBe("gap");
    expect(f.secretAt("extensions.ServiceConfigV1Alpha1", ["configFiles", "0", "content"])).toBe("gap");
    expect(f.secretAt("k8s.KubeInlineManifestConfigV1Alpha1", ["manifest"])).toBe("gap");
    expect(f.secretAt("cri.RegistryAuthConfigV1Alpha1", ["username"])).toBe("gap");
    expect(f.secretAt("cri.RegistryAuthConfigV1Alpha1", ["password"])).toBe("talos");
  });

  test("coverage says how far the generated list reached, never that every secret was found", async () => {
    const f = await list("v1.14");
    expect(f.coverage("network.HostnameConfigV1Alpha1")).toBe("complete");
    expect(f.coverage("k8s.KubeletConfigV1Alpha1")).toBe("partial");
    expect(f.coverage("network.KubespanEndpointsConfigV1Alpha1")).toBe("unfilled");
    expect(f.coverage("no.Such")).toBe("unknown");
    expect(f.coverage("constructor")).toBe("unknown");
  });

  test("the contracts that have a list are the files of talos-secret-fields/, and each has both files", () => {
    const names = readdirSync(dir);
    const lists = names.filter((n) => !n.endsWith(".addendum.json")).map((n) => n.slice(0, -".json".length));
    const addenda = names.filter((n) => n.endsWith(".addendum.json")).map((n) => n.slice(0, -".addendum.json".length));
    expect(names.every((n) => n.endsWith(".json"))).toBe(true);
    expect(contractsWithSecretList().sort()).toEqual(lists.sort());
    expect(addenda.sort()).toEqual(lists.sort());
    expect(lists.length).toBeGreaterThan(0);
  });

  test("the build's ?raw import is the file's own text", async () => {
    const raw = await import("./talos-secret-fields/v1.14.json?raw");
    expect(raw.default).toBe(readFileSync(new URL("v1.14.json", dir), "utf8"));
  });
});

describe("a contract with no list, or a file that is no list", () => {
  test.each([
    [undefined, "no-contract"],
    [null, "no-contract"],
    ["", "no-contract"],
    ["v1.15", "unsupported-contract"],
    ["v1.14.5", "unsupported-contract"],
    ["1.14", "unsupported-contract"],
    ["__proto__", "unsupported-contract"],
    ["toString", "unsupported-contract"],
  ])("%j has no list: %s", async (contract, reason) => {
    const r = await secretFieldsFor(contract);
    expect(r).toMatchObject({ list: false, reason });
  });

  const ok = JSON.stringify({ contract: "v9", kinds: { a: { status: "complete", secrets: ["/x/*"] } } });
  const addendum = JSON.stringify({ contract: "v9", rows: [{ kind: "a", path: "/y", reason: "r" }] });
  test("a well-formed pair reads", async () => {
    const r = await secretFieldsFor("v9", { v9: async () => ({ list: ok, addendum }) });
    if (!r.list) throw new Error("no list");
    expect(r.secretAt("a", ["x", "k"])).toBe("talos");
    expect(r.secretAt("a", ["y"])).toBe("gap");
  });

  test("each status with its own fields reads, and says how far the list reached", async () => {
    const kinds = {
      a: { status: "complete", secrets: ["/x/*"] },
      b: { status: "partial", secrets: [], notSet: [{ path: "/p/*", reason: "r" }] },
      c: { status: "unfilled", secrets: [], reason: "does not load" },
    };
    const r = await secretFieldsFor("v9", { v9: async () => ({ list: JSON.stringify({ contract: "v9", kinds }), addendum }) });
    if (!r.list) throw new Error("no list");
    expect([r.coverage("a"), r.coverage("b"), r.coverage("c")]).toEqual(["complete", "partial", "unfilled"]);
  });

  test.each([
    ["a list that is not JSON", "{", addendum],
    ["a list of another contract", ok.replace('"v9"', '"v8"'), addendum],
    ["an addendum of another contract", ok, addendum.replace('"v9"', '"v8"')],
    ["a status that is none of the three", ok.replace("complete", "done"), addendum],
    ["a secrets entry that is no path", ok.replace("/x/*", "x"), addendum],
    ["secrets that are not strings", ok.replace('["/x/*"]', "[1]"), addendum],
    ["an addendum row with no reason", ok, addendum.replace('"r"', '""')],
    ["an addendum row with no path", ok, addendum.replace("/y", "y")],
    ["an addendum that is no table", ok, '{"contract":"v9"}'],
    // a status carries its own fields: complete says nothing was left unset, partial names what was, unfilled says why
    ["complete with fields left unset", ok.replace('"secrets"', '"notSet":[{"path":"/p","reason":"r"}],"secrets"'), addendum],
    ["complete with a reason", ok.replace('"secrets"', '"reason":"r","secrets"'), addendum],
    ["partial with no field named", ok.replace("complete", "partial"), addendum],
    ["partial with an empty list of fields", ok.replace("complete", "partial").replace('"secrets"', '"notSet":[],"secrets"'), addendum],
    ["unfilled with no reason", ok.replace("complete", "unfilled").replace('["/x/*"]', "[]"), addendum],
    ["unfilled that names secrets", ok.replace("complete", "unfilled").replace('"secrets"', '"reason":"r","secrets"'), addendum],
    ["a notSet row with no path", ok.replace("complete", "partial").replace('"secrets"', '"notSet":[{"reason":"r"}],"secrets"'), addendum],
    ["a notSet that is no list", ok.replace("complete", "partial").replace('"secrets"', '"notSet":"x","secrets"'), addendum],
  ])("%s is asset-missing", async (_name, l, a) => {
    expect(await secretFieldsFor("v9", { v9: async () => ({ list: l, addendum: a }) })).toMatchObject({ list: false, reason: "asset-missing", contract: "v9" });
  });

  test("a loader that fails is asset-missing", async () => {
    const load = {
      v9: async () => {
        throw new Error("boom");
      },
    };
    expect(await secretFieldsFor("v9", load)).toMatchObject({ list: false, reason: "asset-missing" });
  });
});
