// The three choices of a reference's declaration (compilation §5.2): its kind, the exact version, and the encoding, which only a
// string takes. The references table and the form's reference control (ginsys/bronzeward#1271) show the same ones.

import type { components } from "./api/v1";

export type Declaration = components["schemas"]["FragmentDeclarations"]["references"][string];

export const KINDS = ["string", "integer", "boolean", "mapping"] as const;

/** A declaration the server refuses: a version below 1 (a Talos CA key takes none). The form, the table's Save and the reference control read the same rule. */
export const versionRefused = (d: Declaration): boolean => d.kind !== "talos-ca-key" && !((d.version ?? 0) >= 1);

type Props = { readonly value: Declaration; readonly set: (d: Declaration) => void; readonly disabled?: boolean; readonly id?: string; readonly label?: string };

// A change of kind keeps the version and drops the encoding.
export const KindSelect = ({ value, set, disabled, id, label }: Props) => (
  <select id={id} aria-label={label} value={value.kind} disabled={disabled} onChange={(e) => set({ kind: e.target.value as Declaration["kind"], version: value.version ?? 1 })}>
    {KINDS.map((k) => <option key={k}>{k}</option>)}
  </select>
);

export const VersionInput = ({ value, set, disabled, id, label }: Props) => (
  <input id={id} aria-label={label} aria-invalid={versionRefused(value) || undefined} type="number" min={1} value={value.version ?? 1} disabled={disabled} onChange={(e) => set({ ...value, version: Number(e.target.value) })} />
);

export const EncodingSelect = ({ value, set, disabled, id, label }: Props) => (
  <select id={id} aria-label={label} value={value.encoding ?? ""} disabled={disabled === true || value.kind !== "string"} onChange={(e) => {
    const { encoding: _, ...rest } = value;
    set(e.target.value === "base64" ? { ...rest, encoding: "base64" } : rest);
  }}>
    <option value="">none</option><option value="base64">base64</option>
  </select>
);
