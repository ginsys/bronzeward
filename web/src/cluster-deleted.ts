// What the clusters' list says once about the cluster just deleted (persistence and API §3.6, ginsys/bronzeward#1418). The
// delete panel hands it over with the deletion's 201, and the list takes it when it opens: the list cannot read the record
// again, because the reads of past deletions are ginsys/bronzeward#1419. A reload loses it, as the one answer is gone with it.

export interface DeletedNotice { name: string; records: number; left: readonly string[] }

// The notice of a deletion's record, or of the preview the person pressed on where the answer could not be read: both name the
// cluster, count the records and list the places left.
export const noticeOf = (x: { name: string; records: readonly { count: number }[]; left: readonly string[] }): DeletedNotice =>
  ({ name: x.name, records: x.records.reduce((n, r) => n + r.count, 0), left: x.left });

let pending: DeletedNotice | undefined;

export function handOverDeleted(d: DeletedNotice): void {
  pending = d;
}

export function takeDeleted(): DeletedNotice | undefined {
  const d = pending;
  pending = undefined;
  return d;
}
