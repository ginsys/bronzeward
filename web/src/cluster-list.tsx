// The clusters' list (docs/design/console-pages.md §5.1, ginsys/bronzeward#1408): name, the state of the
// cluster (the worst of its machines), the machine count, the next step and the Kubernetes endpoint. What the
// state and the step say is cluster-state.ts's, drawn here from the same facts the cluster page reads, so the
// list and the page never disagree. That costs one position read per machine (§4 "Reads"): each row reads its
// own machines' positions, so a row fills as its machines answer and a read that fails holds no other row.

import { useState } from "react";
import type { components } from "./api/v1";
import { type DeletedNotice, takeDeleted } from "./cluster-deleted.ts";
import { StateBadge, usePositions } from "./cluster-page.tsx";
import { clusterBar, type Facts, failedRead, lacking, type Lacking, listsNotRead, titleBadge } from "./cluster-state.ts";
import { EmptyList, Head, More, Ref, Scroll, useList, usePending } from "./list.tsx";
import { firstSentence, Note, PageHead, Panel } from "./layout.tsx";
import { AddClusterAction } from "./forms.tsx";
import { OnboardClusterAction } from "./onboard.tsx";
import { type Cluster, type Machine } from "./machines.tsx";
import { safeSentence, safeWord } from "./safe.ts";
import { CLUSTER_NO_MACHINE, CLUSTER_NO_MACHINE_STEP, CLUSTERS_EMPTY, CLUSTERS_NOTE, DELETE_LEFT, DELETE_SIGNING_KEY, deletedNotice, LOADING_MACHINE_STATES, NOTHING_TO_DO } from "./words.ts";

type Draft = components["schemas"]["DraftBody"];
type Release = components["schemas"]["ReleaseBody"];

// A list that failed to read is empty here, and `lack` names it: the row's state, count and endpoint need neither list, its step both.
interface Rest { drafts: readonly Draft[]; releases: readonly Release[]; lack: Lacking | undefined }

function ClusterRow({ cluster, machines, drafts, releases, lack }: { cluster: Cluster; machines: readonly Machine[] } & Rest) {
  const positions = usePositions(machines.map((m) => m.id));
  const facts: Facts | undefined = positions === undefined ? undefined : { cluster: cluster.id, machines, positions, drafts, releases };
  const bar = facts && (lack === undefined ? clusterBar(facts) : listsNotRead(lack));
  const state = facts && titleBadge(facts);
  // A cluster with no machine has no state to name, and its own step is the page's.
  const empty = machines.length === 0;
  return (
    <tr>
      <th scope="row"><Ref to={`/clusters/${cluster.id}`}>{cluster.name}</Ref></th>
      <td data-testid="cluster-state">
        {facts === undefined ? LOADING_MACHINE_STATES : empty ? <StateBadge of={{ word: CLUSTER_NO_MACHINE, tone: "grey" }} /> : state && <StateBadge of={state} />}
      </td>
      <td>{machines.length}</td>
      <td>{facts === undefined ? "" : empty && lack === undefined ? CLUSTER_NO_MACHINE_STEP : bar === undefined ? "" : bar.label === "Next step" ? firstSentence(bar.text) : NOTHING_TO_DO}</td>
      <td>{cluster.endpoint}</td>
    </tr>
  );
}

// The cluster just deleted, said once when the delete panel leaves for this list: what was removed and the places left in the
// secret store, which the operator removes (persistence and API §3.6).
function Deleted({ of }: { of: DeletedNotice }) {
  return (
    <Panel title="Cluster deleted" label="Cluster deleted" testid="cluster-deleted">
      <p>{deletedNotice(safeWord(of.name), of.records)}</p>
      <p>{DELETE_LEFT}</p>
      <ul>{of.left.map((path) => <li key={path}><code>{safeSentence(path)}</code></li>)}</ul>
      <p>{DELETE_SIGNING_KEY}</p>
    </Panel>
  );
}

export function Clusters() {
  const [deleted] = useState(takeDeleted);
  const [list, more, busy] = useList<Cluster>("/clusters", "", false);
  // A machine's cluster is in its body, and the server lists every machine, so one read gives every count. Drafts and releases have
  // no cluster filter either, so the next step reads every page of both, as the cluster page does.
  const [machines] = useList<Machine>("/machines", "", true);
  const [drafts] = useList<Draft>("/drafts", "", true);
  const [releases] = useList<Release>("/releases", "", true);
  const listPending = usePending(list, "clusters");
  const machinesPending = usePending(machines, "machines");
  const draftsPending = usePending(drafts, "drafts");
  const releasesPending = usePending(releases, "releases");
  let body = listPending;
  if (list.kind === "ok") {
    // A drafts or releases read that failed holds no row: each keeps its state, count and endpoint, and its step says which read failed.
    const lack = lacking(drafts.kind, releases.kind);
    const wait = machinesPending ?? (failedRead(drafts.kind) ? undefined : draftsPending) ?? (failedRead(releases.kind) ? undefined : releasesPending);
    if (list.data.items.length === 0) body = <EmptyList list={list.data} text={CLUSTERS_EMPTY} />;
    else if (wait !== undefined) body = wait;
    else if (machines.kind === "ok" && (drafts.kind === "ok" || failedRead(drafts.kind)) && (releases.kind === "ok" || failedRead(releases.kind))) {
      const rest: Rest = { drafts: drafts.kind === "ok" ? drafts.data.items : [], releases: releases.kind === "ok" ? releases.data.items : [], lack };
      body = (
        <>
          {failedRead(drafts.kind) && draftsPending}
          {failedRead(releases.kind) && releasesPending}
          <Scroll label="Clusters">
            <Head cols={["Cluster", "State", "Machines", "Next step", "Kubernetes endpoint"]} />
            <tbody>
              {list.data.items.map((c) => (
                <ClusterRow key={c.id} cluster={c} machines={machines.data.items.filter((m) => m.cluster === c.id)} {...rest} />
              ))}
            </tbody>
          </Scroll>
          <More list={list.data} shown={list.data.items.length} more={more} busy={busy} secondary />
        </>
      );
    }
  }
  return (
    <>
      <PageHead heading="Clusters" actions={<><AddClusterAction variant="secondary" /><OnboardClusterAction /></>} />
      {deleted !== undefined && <Deleted of={deleted} />}
      <Note line={firstSentence(CLUSTERS_NOTE)} parts={[CLUSTERS_NOTE]} />
      <Panel title="Clusters" label="The cluster list">{body}</Panel>
    </>
  );
}
