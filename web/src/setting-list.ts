// The settings that the page Configuration can add (ginsys/bronzeward#1731): every setting of every kind of document that
// the schema of the cluster's Talos version describes, and for one that is not offered, why. The secret-field list is asked
// for every path, so no field is offered at or below a password or key.

import { firstLine, helpOf, resolve, type Sch, schemaText, valuesOf } from "./config-tree.ts";
import { escapePointer } from "./mark-follow.ts";
import { type FormSchema, legacyDef } from "./talos-schema.ts";
import type { SecretFields } from "./talos-secret-fields.ts";

export type Why = "secret" | "secret-list" | "card" | "role" | "naming" | "block" | "unlisted";

export type Findable = {
  readonly def: string;
  // "" is the whole configuration in its old form.
  readonly kind: string;
  // Whether the document takes a name of its own.
  readonly named: boolean;
  // Names from the document's root; "*" stands where the person types a name.
  readonly path: readonly string[];
  readonly help: string | undefined;
  // The other settings that this kind of document requires.
  readonly needs: readonly string[];
  readonly not?: Why;
};

// The documents that configure a network card, whose values wait for the address rules (internal/api/changes.go, which a test
// reads to hold the two lists alike).
export const CARD_KINDS = ["LinkConfig", "BondConfig", "BridgeConfig", "DummyLinkConfig", "MacVLANConfig", "VLANConfig",
  "VRFConfig", "VXLANConfig", "VethConfig", "WireguardConfig", "DHCPv4Config", "DHCPv6Config", "Layer2VIPConfig",
  "HCloudVIPConfig", "EthernetConfig", "LinkAliasConfig"];

const PLAIN = ["string", "integer", "boolean"];
const MAX_DEPTH = 16;

const obj = (v: unknown): Sch => (typeof v === "object" && v !== null && !Array.isArray(v) ? (v as Sch) : {});
const firstEnum = (s: unknown): string | undefined => {
  const e = obj(s)["enum"];
  return Array.isArray(e) && typeof e[0] === "string" ? e[0] : undefined;
};

export function findable(schema: FormSchema, secrets: SecretFields): Findable[] {
  const defs = schema.schema.$defs as unknown as Sch;
  return schema.schema.oneOf.flatMap(({ $ref }) => {
    const def = $ref.replace(/^#\/\$defs\//, "");
    const root = obj(defs[def]);
    const props = obj(root["properties"]);
    const legacy = def === legacyDef;
    const kind = legacy ? "" : firstEnum(props["kind"]) ?? "";
    if (!legacy && kind === "") return [];
    const named = !legacy && Object.hasOwn(props, "name");
    const naming = legacy ? ["apiVersion", "kind", "version"] : ["apiVersion", "kind", "name"];
    const required = (Array.isArray(root["required"]) ? (root["required"] as string[]) : []).filter((r) => !naming.includes(r) && r !== "version");
    const coverage = secrets.coverage(def);
    const whole: Why | undefined = coverage === "unfilled" || coverage === "unknown" ? "unlisted" : CARD_KINDS.includes(kind) ? "card" : undefined;
    const secret = (at: readonly string[]) => secrets.secretAt(def, at) !== null;
    const out: Findable[] = [];
    const walk = (node: unknown, path: readonly string[], help: string | undefined, depth: number): void => {
      const s = resolve(node, defs);
      if (s === undefined || depth > MAX_DEPTH) return;
      const own = helpOf(node, s) ?? help;
      const one = (not?: Why) => void out.push({
        def, kind, named, path, help: own, needs: required.filter((r) => r !== path[0]), ...((whole ?? not) !== undefined && { not: (whole ?? not)! }),
      });
      if (path.length === 1 && naming.includes(path[0]!)) return one("naming");
      if (secret(path)) return one("secret");
      if (kind === "" && path.join("/") === "machine/type") return one("role");
      // One text or a list of texts is typed as a text.
      if (Array.isArray(s["oneOf"])) return one(s["oneOf"].some((o) => obj(o)["type"] === "string") ? undefined : "block");
      // The schema shows a block here and the decoder reads a list of blocks, so nothing typed below it would be taken.
      if (kind === "" && path.join("/") === "machine/acceptedCAs") return one("block");
      const choices = s["enum"];
      if (s["type"] === "array") return one(secrets.listedBelow(def, path) ? "secret-list" : resolve(s["items"], defs) === undefined ? "block" : undefined);
      const props = obj(s["properties"]);
      if (Object.keys(props).length > 0) return Object.entries(props).forEach(([name, p]) => walk(p, [...path, name], own, depth + 1));
      if (s["type"] === "object") {
        const values = valuesOf(s);
        return values === undefined ? one("block") : walk(values, [...path, "*"], own, depth + 1);
      }
      one(PLAIN.includes(s["type"] as string) || Array.isArray(choices) ? undefined : "block");
    };
    for (const [name, p] of Object.entries(props)) walk(p, [name], undefined, 1);
    return out;
  });
}

/** The document and pointer that a write of `s` names: `name` is the document's own, `key` what stands for "*". */
export function targetOf(s: Findable, name: string, key: string): { document: string; pointer: string } {
  return {
    document: s.named ? `${s.kind}/${name}` : s.kind,
    pointer: s.path.map((p) => `/${escapePointer(p === "*" ? key : p)}`).join(""),
  };
}

/** Whether `document` and `pointer` name a setting that can be typed here. */
export function addable(all: readonly Findable[], document: string, pointer: string): boolean {
  const kind = document.split("/")[0]!;
  const at = pointer.split("/").slice(1);
  return all.some((s) => s.not === undefined && s.kind === kind && s.path.length === at.length && s.path.every((p, i) => p === "*" || p === at[i]));
}

// What the search reads of a setting: its kind, its dotted path and the first line of its help.
const names = (s: Findable) => `${s.kind || "v1alpha1"} ${s.path.join(".")}`.toLowerCase();

const wordsOf = (typed: string) => typed.toLowerCase().split(/\s+/).filter((w) => w !== "");
const read = (s: Findable) => `${names(s)} ${firstLine(schemaText(s.help ?? "")).toLowerCase()}`;

/** Whether every typed word stands in the name of `s` or in the first line of its help. */
export function has(s: Findable, typed: string): boolean {
  const text = read(s);
  return wordsOf(typed).every((w) => text.includes(w));
}

/**
 * The settings in which every typed word stands: those with all words in the name first, then those found by their help;
 * each group with the offered ones first and newer documents before the old form. What names a document is a hit only where
 * nothing else has the words. `keyed` are the settings under a name that the person types, which no search can find by that
 * name, offered whenever something is typed. `found`: a hit or a keyed setting has the words.
 */
export function search(all: readonly Findable[], typed: string): { hits: Findable[]; keyed: Findable[]; found: boolean } {
  const words = wordsOf(typed);
  if (words.length === 0) return { hits: [], keyed: [], found: false };
  const rank = (s: Findable): number | undefined => {
    if (!has(s, typed)) return undefined;
    const name = names(s);
    return (s.not === undefined ? 0 : 4) + (words.every((w) => name.includes(w)) ? 0 : 2) + (s.kind === "" ? 1 : 0);
  };
  const keyed = all.filter((s) => s.not === undefined && s.path.includes("*"));
  const ranked = all.filter((s) => !keyed.includes(s))
    .flatMap((s) => {
      const r = rank(s);
      return r === undefined ? [] : [{ s, r }];
    })
    .sort((a, b) => a.r - b.r)
    .map(({ s }) => s);
  const other = ranked.filter((s) => s.not !== "naming");
  const under = keyed.some((s) => rank(s) !== undefined);
  const hits = other.length > 0 || under ? other : ranked;
  return { hits, keyed: [...keyed].sort((a, b) => (rank(a) ?? 8) - (rank(b) ?? 8)), found: hits.length > 0 || under };
}
