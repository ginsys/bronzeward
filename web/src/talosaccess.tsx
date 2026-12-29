// The Talos access sign on the cluster page (ginsys/bronzeward#856): whether Bronzeward holds the
// cluster's Talos CA key, from GET /clusters/{id}/talos-access, for a warden only. It says "held"
// and never "working": a held key is one a node accepted when it was supplied, and a later CA
// replacement can make it stale. The words are for a person: no status token, no path, no policy.

import { type ReactNode, useEffect } from "react";
import type { components } from "./api/v1";
import { type Load, Ref, useItem } from "./list.tsx";
import { useRoles } from "./shell.tsx";
import { when } from "./states.tsx";
import { CONNECT_A_CLUSTER } from "./words.ts";

export type TalosAccess = components["schemas"]["TalosAccessBody"];

// The page where an operator supplies a key, named in words and linked.
const ONBOARD = `${CONNECT_A_CLUSTER} page`;
export const ONBOARD_PATH = "/clusters/onboard";

export const CHECKING = "Checking whether the Talos access key is held.";
export const HELD_MEANS = "Held means stored: a node accepted it when it was supplied.";
export const NOT_SUPPLIED = `Talos access key not supplied yet. Supply one on the ${ONBOARD}.`;
export const DELETED = `Talos access key was deleted in the secret store. Supply one again on the ${ONBOARD}.`;
export const CANNOT_TELL = "Cannot tell whether the Talos access key is held: the secret store did not give a usable answer. Open the page again to retry.";

// The parts of a cluster's Talos secrets set, in words, by the code the server names them with.
const SET_PARTS: Record<NonNullable<TalosAccess["secretsMissing"]>[number], string> = {
  "cluster-id": "the cluster ID",
  "cluster-secret": "the cluster secret",
  "bootstrap-token": "the bootstrap token",
  "trustd-token": "the trustd token",
  "etcd-encryption-key": "the etcd encryption key",
  "etcd-ca": "the etcd certificate authority",
  "kubernetes-ca": "the Kubernetes certificate authority",
  "kubernetes-aggregator-ca": "the Kubernetes aggregator certificate authority",
  "kubernetes-service-account-key": "the Kubernetes service account key",
};

// What the stored set lacks, as the clause of a sentence; nothing when it lacks none or none is named.
export function secretsLacked(missing: TalosAccess["secretsMissing"]): string | undefined {
  if (missing === undefined || missing.length === 0) return undefined;
  return `the stored secrets set lacks ${missing.map((p) => SET_PARTS[p] ?? p).join(", ")}`;
}

// What the sign says for a read's result, one paragraph each; null for a read that was discarded. Any
// result that is not a usable answer is the one "cannot tell" text: an unreachable or sealed store
// never reads as "not supplied".
export function talosAccessWords(load: Load<TalosAccess>): string[] | null {
  if (load.kind === "loading") return [CHECKING];
  if (load.kind === "discarded") return null;
  if (load.kind !== "ok") return [CANNOT_TELL];
  const d = load.data;
  // The stored set outlives its CA key's deletion, so what it lacks is said whether or not the key is held.
  const lacked = secretsLacked(d.secretsMissing);
  const set = lacked === undefined ? [] : [`T${lacked.slice(1)}.`];
  if (d.present === true) {
    if (typeof d.version !== "number" || typeof d.createdTime !== "string") return [CANNOT_TELL];
    return [`Talos access key held: supplied ${when(d.createdTime)} (version ${d.version}).`, HELD_MEANS, ...set];
  }
  if (d.reason === "never-written-or-removed") return [NOT_SUPPLIED, ...set];
  if (d.reason === "latest-version-deleted") return [DELETED, ...set];
  return [CANNOT_TELL];
}

// A paragraph with the page's name made a link to it.
function Words({ text }: { text: string }): ReactNode {
  const [head, tail] = text.split(ONBOARD);
  if (tail === undefined) return text;
  return <>{head}<Ref to={ONBOARD_PATH}>{ONBOARD}</Ref>{tail}</>;
}

export function TalosAccessView({ load }: { load: Load<TalosAccess> }) {
  const words = talosAccessWords(load);
  if (words === null) return null;
  return <div data-testid="talos-access">{words.map((w) => <p key={w}><Words text={w} /></p>)}</div>;
}

// The read runs only where this component is mounted, and it is mounted only for a warden: a hook
// cannot be conditional, so the gate is the parent's.
function TalosAccessRead({ cluster, onEnd }: { cluster: string; onEnd?: ((cluster: string) => void) | undefined }) {
  const load = useItem<TalosAccess>(`/clusters/${encodeURIComponent(cluster)}/talos-access`);
  // Told when the read has ended, a failed one included: what stands under this line waits for that.
  const ended = load.kind !== "loading";
  useEffect(() => { if (ended) onEnd?.(cluster); }, [ended, cluster, onEnd]);
  return <TalosAccessView load={load} />;
}

// The sign for a cluster: nothing, and no request, unless the roles hold warden, a person's floor for the read. The
// server's refusal stays authoritative; this only keeps the page from asking what it will be refused.
export function TalosAccessSign({ cluster, onEnd }: { cluster: string; onEnd?: (cluster: string) => void }) {
  // Keyed, so that another cluster's answer never ends this one's wait.
  return useRoles().includes("warden") ? <TalosAccessRead key={cluster} cluster={cluster} onEnd={onEnd} /> : null;
}
