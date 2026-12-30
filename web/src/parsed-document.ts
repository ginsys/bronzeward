// The parsed view of an opened imported configuration (docs/spec/configuration-editing.md §5, ginsys/bronzeward#1270): the
// contract of the machine's cluster, read through the page's own reads of the machine and its cluster (no route and no
// field of the API is new), then the schema of that contract, then the text read as fields.
//
// The view holds the stored values, so it is derived from the text and from nothing else: a memo keyed on the text, which
// is undefined as soon as the text is (Close, pagehide, sign-out, another import). The schema is all that stays loaded,
// and it holds no value of any document. Until the text is open nothing is read and the schema chunk is not fetched.

import { useEffect, useMemo, useRef, useState } from "react";
import type { components } from "./api/v1";
import { buildConfigView, documentKinds, noFieldsWords, noParseWords, type ConfigView, type DocView, type KindChoice, type NoFieldsReason } from "./config-tree.ts";
import { markLines } from "./marks.tsx";
import { schemaFor, type FormSchema, type NoForm } from "./talos-schema.ts";
import { secretFieldsFor, type SecretFields } from "./talos-secret-fields.ts";
import { useBody } from "./titles.tsx";

type S = components["schemas"];
const enc = encodeURIComponent;

/**
 * Reading the fields; the text shown with one sentence that says why there are no fields; or the fields, with `listed` (the
 * form's) saying whether the secret list names the node a mark path addresses, and `place` what shows a place a refusal names.
 */
export type Parsed =
  | { readonly state: "reading" }
  | { readonly state: "none"; readonly sentence: string }
  | { readonly state: "fields"; readonly docs: readonly DocView[]; readonly listed?: (mark: string) => boolean; readonly covered?: (mark: string) => boolean; readonly place?: Extract<ConfigView, { ok: true }>["place"]; readonly contract?: string; readonly kinds?: (shared: boolean) => KindChoice[] };

/** The sentence of the editor where the contract has a schema and no secret list: no field shows, so no value box does. */
export const NO_SECRET_LIST = "The list of secret fields for this cluster's contract could not be loaded, so there are no fields. The text is shown.";

/**
 * The contract of the machine's cluster, as the cluster records it: undefined while a read is pending, null where the
 * machine or its cluster gave no body. With `wanted` false nothing is read.
 */
export function useContract(machine: string | null | undefined, wanted: boolean): string | null | undefined {
  const m = useBody<S["MachineBody"]>(wanted && machine != null ? `/machines/${enc(machine)}` : undefined);
  const c = useBody<S["ClusterBody"]>(typeof m?.cluster === "string" ? `/clusters/${enc(m.cluster)}` : undefined);
  if (machine == null) return null;
  if (m === undefined || m === null) return m;
  return c === undefined || c === null ? c : c.contract;
}

/**
 * The contract of a cluster, as the cluster records it: undefined while its first read is pending, null where the cluster gave no
 * body or none is named. A draft names its cluster itself, so the fragment editor reads it without a machine (ginsys/bronzeward#1271).
 */
export function useClusterContract(cluster: string | null | undefined): string | null | undefined {
  const c = useBody<S["ClusterBody"]>(cluster != null ? `/clusters/${enc(cluster)}` : undefined);
  // A read again holds nothing until it answers, and a form drawn from nothing would drop what is typed in it, so the last
  // answer for the same cluster stands meanwhile, and after a read again that failed (ginsys/bronzeward#1801).
  const last = useRef<{ cluster: string; contract: string | null }>(undefined);
  if (cluster == null) return null;
  if (c != null) {
    last.current = { cluster, contract: c.contract };
    return c.contract;
  }
  return last.current?.cluster === cluster ? last.current.contract : c;
}

type Schema = FormSchema | NoForm | { readonly form: false; readonly reason: NoFieldsReason };
// What was loaded, and for which contract and view: an answer for another one is never used. `secrets` is the form's only.
type Found = { readonly contract: string | null; readonly edits: boolean; readonly schema: Schema; readonly secrets?: SecretFields | null };

/** The parsed view of `text` for the cluster of `machine`; undefined while there is no text. */
export function useParsedDocument(text: string | undefined, machine: string | null | undefined): Parsed | undefined {
  return useParsed(text, useContract(machine, text !== undefined), false);
}

/**
 * The parsed view of `text` read with the schema of `contract` (`useContract`'s or `useClusterContract`'s answer). `edits` builds the
 * view the form edits: each single field that can be replaced in place carries its edit. That view waits for the secret list of
 * the contract too, and without one there is no field at all; `marks` is the marks text typed beside it.
 */
export function useParsed(text: string | undefined, contract: string | null | undefined, edits: boolean, marks = ""): Parsed | undefined {
  const open = text !== undefined;
  const [found, setFound] = useState<Found>();
  useEffect(() => {
    setFound(undefined);
    if (!open || contract === undefined) return;
    if (contract === null) return setFound({ contract, edits, schema: { form: false, reason: "contract-unread" } });
    let live = true;
    void Promise.all([schemaFor(contract), edits ? secretFieldsFor(contract) : undefined]).then(
      ([schema, list]) => live && setFound({ contract, edits, schema, ...(list !== undefined && { secrets: list.list ? list : null }) }),
    );
    return () => {
      live = false;
    };
  }, [open, contract, edits]);
  return useMemo((): Parsed | undefined => {
    if (text === undefined) return undefined;
    if (found === undefined || found.contract !== contract || found.edits !== edits) return { state: "reading" };
    const { schema, secrets } = found;
    if (!schema.form) return { state: "none", sentence: noFieldsWords(schema.reason) };
    if (edits && (secrets === undefined || secrets === null)) return { state: "none", sentence: NO_SECRET_LIST };
    const v = buildConfigView(text, schema, edits ? { edits: { secrets: secrets!, marks: markLines(marks) } } : {});
    // The kinds a new document can be (ginsys/bronzeward#1359), where the form edits: read from the schema and the list on asking.
    return v.ok ? { state: "fields", docs: v.docs, ...(v.listed !== undefined && { listed: v.listed, covered: v.covered!, place: v.place!, contract: schema.contract, kinds: (shared: boolean) => documentKinds(schema, secrets!, shared) }) } : { state: "none", sentence: noParseWords(v) };
  }, [text, contract, found, edits, marks]);
}
