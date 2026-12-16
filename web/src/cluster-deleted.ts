// What the clusters' list says once about the cluster just deleted (persistence and API §3.6, ginsys/bronzeward#1418). The
// delete panel hands it over with the deletion's 201, and the list takes it when it opens: the list cannot read the record
// again, because the reads of past deletions are ginsys/bronzeward#1419. A reload loses it, as the one answer is gone with it.

import type { components } from "./api/v1";

export interface DeletedNotice { name: string; records: number; left: readonly string[] }

let pending: DeletedNotice | undefined;

export function handOverDeleted(d: components["schemas"]["ClusterDeletionBody"]): void {
  pending = { name: d.name, records: d.records.reduce((n, r) => n + r.count, 0), left: d.left };
}

export function takeDeleted(): DeletedNotice | undefined {
  const d = pending;
  pending = undefined;
  return d;
}
