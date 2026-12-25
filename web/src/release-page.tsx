// The release page and the release list (docs/design/console-pages.md §5.7 and §5.11, ginsys/bronzeward#1352): each says
// where the release's machines stand, read as a published draft's steps are (draft-state.ts).

import type { components } from "./api/v1";
import { applyPath } from "./apply.ts";
import { NextBar, StateBadge } from "./cluster-page.tsx";
import { ReleaseCheck } from "./compare.tsx";
import { standingWords, useStandings } from "./draft-page.tsx";
import { draftPath } from "./draft-paths.ts";
import { releaseBar, releaseState, type Standing } from "./draft-state.ts";
import { firstSentence, Note, PageHead, Panel } from "./layout.tsx";
import { inCluster, inSection } from "./where.tsx";
import { EmptyList, More, Ref, Scroll, useItem, useList, usePending, useReads } from "./list.tsx";
import { BUILT, by, Rows } from "./resources.tsx";
import { reviewPath } from "./review.tsx";
import { safeText } from "./safe.ts";
import { Status, when } from "./states.tsx";
import { ClusterLink, MachineById, Named, ReleaseHeading, ReleaseRef, useBody, useMachineText } from "./titles.tsx";
import { draftName } from "./titles.ts";
import { RELEASE_LINE, RELEASE_NOTE } from "./words.ts";

type S = components["schemas"];
type Release = S["ReleaseBody"];
type Covered = S["ReleaseMachineBody"];
const enc = encodeURIComponent;

// Where the release says each machine's hostname comes from; a name is served for the machine's own name alone.
const HOSTNAME_SOURCE: Record<S["HostnameBody"]["source"], string> = {
  "machine-name": "none recorded", configuration: "set in the configuration", none: "left to the node",
  "legacy-stable": "legacy stable-hostname setting", unrecorded: "not recorded",
};
const hostnameWords = (h: S["HostnameBody"]) => safeText(h.name ?? "") || (HOSTNAME_SOURCE[h.source] ?? "not recorded");

// A machine of the release with where it stands, which is undefined while it is read.
interface Row { m: Covered; standing: Standing | undefined }

function ReadIt({ release, machine }: { release: string; machine: string }) {
  const name = useMachineText(machine) ?? "the machine";
  const to = reviewPath(release, machine);
  return to === undefined ? <>none</> : <Ref to={to} label={`Read it: rendered configuration of ${name}`}>Read it</Ref>;
}

function MachineRows({ release, label, rows, hostname = false }: { release: string; label: string; rows: readonly Row[]; hostname?: boolean }) {
  return (
    <Scroll label={label}>
      <thead><tr>{["Machine", "State", ...(hostname ? ["Hostname"] : []), "Configuration"].map((h) => <th key={h} scope="col">{h}</th>)}</tr></thead>
      <tbody>
        {rows.map(({ m, standing }) => (
          <tr key={m.machine}>
            <th scope="row"><MachineById id={m.machine} /></th>
            <td>{standing === undefined ? "reading" : standingWords(standing)}</td>
            {hostname && <td>{hostnameWords(m.hostname)}</td>}
            <td><ReadIt release={release} machine={m.machine} /></td>
          </tr>
        ))}
      </tbody>
    </Scroll>
  );
}

// The machines that still have something to do by name, the others grouped and closed (design §5.11).
const SETTLED = ["applied", "nothing", "adopted", "replaced"];
function ReleaseMachines({ r, standings }: { r: Release; standings: readonly Standing[] | undefined }) {
  if (r.machines.length === 0) return <Status>The release covers no machine.</Status>;
  const rows: Row[] = r.machines.map((m, i) => ({ m, standing: standings?.[i] }));
  const done = rows.filter((x) => x.standing !== undefined && SETTLED.includes(x.standing.reading));
  const rest = rows.filter((x) => !done.includes(x));
  return (
    <>
      {rest.length > 0 && <MachineRows release={r.id} label="Machines to act on" rows={rest} />}
      {done.length > 0 && (
        <details>
          <summary>{done.length === 1 ? "1 machine" : `${done.length} machines`} with nothing to do</summary>
          <MachineRows release={r.id} label="Machines with nothing to do" rows={done} hostname />
        </details>
      )}
    </>
  );
}

export function ReleaseItem({ id }: { id: string }) {
  const item = useItem<Release>(`/releases/${enc(id)}`);
  const pending = usePending(item, "the release");
  const r = item.kind === "ok" ? item.data : undefined;
  const { again, regained } = useReads();
  const { of } = useStandings(r === undefined ? undefined : [r], `${again} ${regained}`);
  const standings = r === undefined ? undefined : of(r);
  // The release's draft offers Adopt for the machines it imported (client contracts A11), so the bar links there only where
  // it holds every unadopted one; a later release's draft may hold none of them.
  const draft = useBody<S["DraftBody"]>(r === undefined ? undefined : `/drafts/${enc(r.draft)}`);
  const imported = new Set(draft?.entries?.flatMap((e) => (e.kind === "import-base" && "machine" in e ? [e.machine] : [])));
  const offered = standings?.every((s) => s.reading !== "unadopted" || imported.has(s.machine)) === true;
  const bar = r === undefined ? undefined : releaseBar(r, standings, "", draft === undefined ? "pending" : offered ? "draft" : "machine");
  // One filled button: where the bar carries Apply the header has none.
  const apply = r !== undefined && bar?.action?.to !== applyPath(r.id) ? <Ref to={applyPath(r.id)} button="outline">Apply to machines</Ref> : undefined;
  return (
    <>
      <PageHead heading={r === undefined ? "Release" : <ReleaseHeading r={r} />} where={r === undefined ? inSection("/changes") : inCluster(r.cluster, "/changes", ...(draft == null ? [] : [<Ref key="draft" to={draftPath(r.draft)}>{`Draft: ${draftName(draft)}`}</Ref>]))} actions={apply}>
        {r !== undefined && <p>{RELEASE_LINE}</p>}
        {standings !== undefined && <p data-testid="release-state"><StateBadge of={releaseState(standings)} /></p>}
      </PageHead>
      {bar !== undefined && <NextBar bar={bar} cluster={r?.cluster ?? ""} />}
      {r === undefined ? pending : (
        <>
          <Panel title={`Machines (${r.machines.length})`} label="The covered machine list">
            <ReleaseMachines r={r} standings={standings} />
          </Panel>
          <ReleaseCheck release={r.id} machines={r.machines.map((m) => m.machine)} cluster={r.cluster} name={(m) => <MachineById id={m} />} />
          <Panel title="Built from" label="The source list">
            <Rows label="Source revisions" cols={BUILT} items={r.sources} keyOf={(s) => `${s.kind}:${s.head}:${s.revision}`} />
          </Panel>
          <Panel title="Details">
            <dl>
              <dt>Cluster</dt><dd><ClusterLink id={r.cluster} /></dd>
              <dt>Published</dt><dd>{when(r.publishedAt)} by {by(r.publishedBy)}</dd>
              <dt>Draft</dt><dd><Named id={r.draft} />, built from its revision {r.draftRevision}</dd>
              <dt>Versions</dt><dd>contract {r.renderer.contract} · machinery {r.renderer.machineryVersion} · Kubernetes {r.renderer.kubernetesVersion}</dd>
            </dl>
          </Panel>
          <Note line={firstSentence(RELEASE_NOTE)} parts={[RELEASE_NOTE]} />
        </>
      )}
    </>
  );
}

function ReleaseRow({ r, standings }: { r: Release; standings: readonly Standing[] | undefined }) {
  return (
    <tr>
      <th scope="row"><ReleaseRef r={r} /></th>
      <td><ClusterLink id={r.cluster} /></td>
      <td>{by(r.publishedBy)}</td>
      <td>{r.machines.length}</td>
      <td>{standings === undefined ? "reading" : <StateBadge of={releaseState(standings)} />}</td>
      <td>{standings?.some((s) => s.reading === "not-applied") ? <Ref to={applyPath(r.id)}>Apply</Ref> : "—"}</td>
    </tr>
  );
}

// A page of releases at a time: the positions read are those of the releases shown.
export function ReleaseList() {
  const [releases, more, busy] = useList<Release>("/releases", "", false);
  const pending = usePending(releases, "releases");
  const items = releases.kind === "ok" ? releases.data.items : undefined;
  const { again, regained } = useReads();
  const { of } = useStandings(items, `${again} ${regained}`);
  if (releases.kind !== "ok" || items === undefined) return <>{pending}</>;
  if (items.length === 0 && more === undefined) return <EmptyList list={releases.data} text="No releases published yet." />;
  return (
    <>
      <Scroll label="Releases">
        <thead><tr>{["Release", "Cluster", "Published by", "Machines", "State on machines", "Apply"].map((h) => <th key={h} scope="col">{h}</th>)}</tr></thead>
        <tbody>{items.map((r) => <ReleaseRow key={r.id} r={r} standings={of(r)} />)}</tbody>
      </Scroll>
      <More list={releases.data} shown={items.length} more={more} busy={busy} secondary />
    </>
  );
}
