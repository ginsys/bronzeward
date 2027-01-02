// A cluster's Versions pages (ginsys/bronzeward#1733, persistence and API §3.8): the list, newest first, and one
// version's places and machines. How many machines run a version is counted from the machines' own fields, over every
// page of them. No page here renders a machine's own text.

import type { ReactNode } from "react";
import type { components } from "./api/v1";
import { StateBadge } from "./cluster-page.tsx";
import { KINDS } from "./cluster-state.ts";
import { shown, TITLES } from "./configuration.tsx";
import { Head, type Load, type Listed, type Dropped, More, Ref, Scroll, useItem, useList, usePending } from "./list.tsx";
import { PageHead, Panel } from "./layout.tsx";
import { byName } from "./machine-name.ts";
import { driftLinkText, NO_KEEP } from "./machine.tsx";
import { machineName, machineText, Restarted, sharedAddresses } from "./machines.tsx";
import { driftPath } from "./plan.tsx";
import { Who } from "./principals.tsx";
import { safeWord } from "./safe.ts";
import { useServerRevision } from "./shell.tsx";
import { Status, when } from "./states.tsx";
import { importedConfiguration } from "./titles.ts";
import { useReleaseTitle } from "./titles.tsx";
import { roleWords, UNNAMED_MACHINE } from "./words.ts";
import { inVersions } from "./where.tsx";

type S = components["schemas"];
type Machine = S["MachineBody"];
type Version = S["VersionBody"];
type Detail = S["VersionDetailBody"];

// The first server revision that reads one version; the list came before it, in the same release.
export const VERSIONS_REVISION = 72;
// A release covers the machines that have an import base (§6.1), so not every machine of a cluster.
const MEANS = "Each time a draft is published, the cluster gets a new version: what every imported machine of the cluster should run.";
const NONE_YET = "No version yet. Publishing a draft makes the first one.";
const NAMED_AT_MOST = 5;

export const versionsPath = (cluster: string) => `/clusters/${encodeURIComponent(cluster)}/versions`;
export const versionPath = (cluster: string, release: string) => `${versionsPath(cluster)}/${encodeURIComponent(release)}`;
export const versionsRoute = (path: string): { cluster: string; release: string | undefined } | undefined => {
  const m = /^\/clusters\/([^/]+)\/versions(?:\/([^/]+))?$/.exec(path);
  return m === null ? undefined : { cluster: m[1]!, release: m[2] };
};

const count = (n: number) => `${n} ${n === 1 ? "machine" : "machines"}`;
const made = (madeBy: string) => `Made by ${madeBy === "publication" ? "publishing" : safeWord(madeBy)}`;

// A machine changed outside Bronzeward, in the word and colour the other pages give that state.
// Read at render: cluster-state.ts and this module import each other by way of the cluster page.
const drift = () => KINDS.find((k) => k.key === "drift")!;

const changedAmong = (n: number) => <StateBadge of={{ word: `${n} of them ${drift().one}`, tone: drift().tone }} />;

// How many machines run version `n`, and how many should where that is not the same machines.
function runsOn(machines: readonly Machine[], n: number): ReactNode {
  const runs = machines.filter((m) => m.runsVersion === n);
  const should = machines.filter((m) => m.shouldRunVersion === n).length;
  const changed = runs.filter((m) => m.openDrift !== null).length;
  const onlyWhereItShould = runs.every((m) => m.shouldRunVersion === n);
  const said = !onlyWhereItShould ? `Runs on ${count(runs.length)}, ${should === 0 ? "none" : should} should run it`
    : should !== runs.length ? `Runs on ${runs.length} of ${should} that should`
      : runs.length === 0 ? "Runs on no machine" : `Runs on ${count(runs.length)}`;
  if (changed === 0) return said;
  return <>{said}, {runs.length === 1 ? <StateBadge of={{ word: drift().one, tone: drift().tone }} /> : changedAmong(changed)}</>;
}

export function VersionsPage({ cluster, release }: { cluster: string; release: string | undefined }) {
  const revision = useServerRevision();
  if (revision !== undefined && revision < VERSIONS_REVISION) {
    return (
      <>
        <PageHead heading="Versions" where={inVersions(cluster, false)} />
        <Status>This server serves API revision {revision}; reading versions needs revision {VERSIONS_REVISION} or later.</Status>
      </>
    );
  }
  return release === undefined ? <VersionList cluster={cluster} /> : <OneVersion cluster={cluster} release={release} />;
}

// The two numbers of a machine (§3.8), on its own page; a server that gives none shows neither.
export function VersionRows({ m }: { m: Machine }) {
  if (m.shouldRunVersion === undefined || m.runsVersion === undefined) return null;
  const link = (release: string, n: number) => <Ref to={versionPath(m.cluster, release)}>Version {n}</Ref>;
  // A machine not pending convergence runs its Desired release where it has one, else its Applied one.
  const running = m.pendingConvergence || m.desired === null ? m.applied?.release : m.desired;
  return (
    <>
      <dt>Should run</dt><dd>{m.shouldRunVersion === null || m.desired === null ? "no version" : link(m.desired, m.shouldRunVersion)}</dd>
      <dt>Runs</dt>
      <dd>
        {m.runsAsImported ? "as imported" : m.runsVersion === null || running == null ? "not known" : link(running, m.runsVersion)}
        {m.openDrift !== null && <> <StateBadge of={drift()} /> <Ref to={driftPath(m.id)}>{driftLinkText(m)}</Ref></>}
      </dd>
    </>
  );
}

// Machines with no number, named where they are few; one changed on the machine says so, since the line would not.
function Without({ cluster, label, all, machines }: { cluster: string; label: string; all: readonly Machine[]; machines: readonly Machine[] }) {
  if (machines.length === 0) return null;
  // Unnamed machines at one address are told apart as on the other pages, over all of the cluster's.
  const shared = sharedAddresses(all);
  const sorted = [...machines].sort((a, b) => byName(machineText(a, shared), machineText(b, shared)));
  const changed = machines.filter((m) => m.openDrift !== null).length;
  return (
    <p>
      {label}:{" "}
      {machines.length > NAMED_AT_MOST
        ? <><Ref to={`/machines?cluster=${encodeURIComponent(cluster)}`}>{count(machines.length)}</Ref>{changed > 0 && <>, {changedAmong(changed)}</>}</>
        : sorted.map((m, i) => (
          <span key={m.id}>
            {i > 0 && ", "}<Ref to={`/machines/${encodeURIComponent(m.id)}`}>{machineText(m, shared)}</Ref>
            {m.openDrift !== null && <> <StateBadge of={drift()} /></>}
          </span>
        ))}
    </p>
  );
}

// The machines a count or a line may rest on: all of them, each with its numbers, and no read under way, since an
// answer from before the versions were read again does not know a newer one. A machine read with no numbers, from
// an older server during an upgrade, would count as running nothing.
function countable(machines: Load<Listed<Machine>> | Dropped, reading: boolean): readonly Machine[] | "reading" | "not counted" {
  if (reading || machines.kind === "loading" || machines.kind === "discarded") return "reading";
  if (machines.kind !== "ok" || machines.data.items.some((m) => m.runsVersion === undefined || m.shouldRunVersion === undefined)) return "not counted";
  return machines.data.items;
}

function VersionList({ cluster }: { cluster: string }) {
  const [list, more, busy] = useList<Version>(`/clusters/${encodeURIComponent(cluster)}/versions`, "", false);
  // No old answer is kept where a read again finds none: it does not know a version published since.
  const [machines, , reading] = useList<Machine>("/machines", new URLSearchParams({ cluster }).toString(), true, NO_KEEP);
  const pending = usePending(list, "the versions");
  const machinesPending = usePending(machines, "the machines");
  const counted = countable(machines, reading);
  let body: ReactNode = pending;
  if (list.kind === "ok") {
    const { items } = list.data;
    body = items.length === 0 ? <Status>{NONE_YET}</Status> : (
      <>
        {machinesPending}
        {machines.kind === "ok" && <Restarted list={machines.data} />}
        {typeof counted !== "string" && (
          <>
            <Without cluster={cluster} label="Running as imported" all={counted} machines={counted.filter((m) => m.runsAsImported)} />
            <Without cluster={cluster} label="Version not known" all={counted} machines={counted.filter((m) => m.runsVersion === null && !m.runsAsImported)} />
          </>
        )}
        <Scroll label="Versions">
          <Head cols={["Version", "How", "By", "When", "Machines"]} />
          <tbody>
            {items.map((v) => (
              <tr key={v.release}>
                <td className="whole"><Ref to={versionPath(cluster, v.release)}>Version {v.number}</Ref></td>
                <td>{made(v.madeBy)}</td>
                <td><Who id={v.publishedBy.principal} /></td>
                <td>{when(v.publishedAt)}</td>
                <td>{typeof counted === "string" ? counted : runsOn(counted, v.number)}</td>
              </tr>
            ))}
          </tbody>
        </Scroll>
        {/* The lines above and the counts change the table's height as they arrive: no button under it until then. */}
        {counted !== "reading" && <More list={list.data} shown={items.length} more={more} busy={busy} secondary />}
      </>
    );
  }
  return (
    <>
      <PageHead heading="Versions" where={inVersions(cluster, false)}><p className="lede">{MEANS}</p></PageHead>
      <Panel title="Versions, newest first" label="The version list">{body}</Panel>
    </>
  );
}

const PLACES = ["all", "controlplane", "worker"] as const;
// A fragment's number is its "version" on every page (attach.tsx), though the API calls it a revision.
const revisionText = (a: { fragment: string; revisionNumber: number }) => `${shown(a.fragment)}, version ${a.revisionNumber}`;

function Attached({ item }: { item: S["VersionItem"] }) {
  return (
    <>
      <Ref to={`/fragment-revisions/${encodeURIComponent(item.revision)}`}>{revisionText(item)}</Ref>
      {item.profile !== null && ` from profile ${shown(item.profile)}`}
    </>
  );
}

type Covered = S["VersionMachine"];
type NameOf = (m: Covered) => string;

// A machine's words on one version's page: its name, else what the list of machines calls it, so that two machines
// with no name are told apart. `all` holds the cluster's machines where the version has such a one.
function namer(all: readonly Machine[]): NameOf {
  const shared = sharedAddresses(all);
  return (m) => {
    const body = all.find((b) => b.id === m.machine);
    return machineName(m.name) ?? (body === undefined ? UNNAMED_MACHINE : machineText(body, shared));
  };
}

// What the reader has of a machine's own text: a link to the page that shows it, or why there is none.
function OwnText({ m, nameOf }: { m: Covered; nameOf: NameOf }) {
  if (m.ownText === "hidden") return "A warden hid the stored copy.";
  if (m.ownText !== "read" || m.importBase === null) return "You may not read it.";
  return <Ref to={`/import-base-revisions/${encodeURIComponent(m.importBase)}`}>{importedConfiguration(nameOf(m))}</Ref>;
}

function Places({ d, nameOf }: { d: Detail; nameOf: NameOf }) {
  return PLACES.map((place) => {
    const stand = d.machines.filter((m) => place === "all" || m.role === place);
    const items = d.places.find((p) => p.place === place)?.items ?? [];
    const only = (ids: readonly string[]) => (ids.length >= stand.length ? ""
      : `, only ${stand.filter((m) => ids.includes(m.machine)).map(nameOf).sort(byName).join(", ")}`);
    return (
      <Panel key={place} title={TITLES[place]}>
        {stand.length === 0 ? <p>No machine of this version stands here.</p>
          : items.length === 0 ? <p>Nothing is attached here.</p>
            : <ul>{items.map((item, i) => <li key={i}><Attached item={item} />{only(item.machines)}</li>)}</ul>}
      </Panel>
    );
  });
}

function OneVersion({ cluster, release }: { cluster: string; release: string }) {
  const item = useItem<Detail>(`/clusters/${encodeURIComponent(cluster)}/versions/${encodeURIComponent(release)}`);
  const title = useReleaseTitle(release);
  const unnamed = item.kind === "ok" && item.data.machines.some((m) => machineName(m.name) === undefined);
  const [machines] = useList<Machine>(unnamed ? "/machines" : "", new URLSearchParams({ cluster }).toString(), true);
  const pending = usePending(item, "the version");
  const machinesPending = usePending(machines, "the machines");
  if (item.kind !== "ok") return <><PageHead heading="Version" where={inVersions(cluster)} />{pending}</>;
  const d = item.data;
  const nameOf = namer(unnamed && machines.kind === "ok" ? machines.data.items : []);
  return (
    <>
      <PageHead heading={`Version ${d.number}`} where={inVersions(cluster)}>
        <p>{made(d.madeBy)}, by <Who id={d.publishedBy.principal} />, {when(d.publishedAt)}</p>
        <p><small>Release: <Ref to={`/releases/${encodeURIComponent(d.release)}`}>{title ?? "this version's release"}</Ref></small></p>
      </PageHead>
      {unnamed && machinesPending}
      {unnamed && machines.kind === "ok" && <Restarted list={machines.data} />}
      <Places d={d} nameOf={nameOf} />
      <Panel title="Machines">
        {d.machines.length === 0 ? <Status>This version covers no machine.</Status> : (
          <Scroll label="Machines of this version">
            <Head cols={["Machine", "Role", "On this machine alone", "Its own settings"]} />
            <tbody>
              {[...d.machines].sort((a, b) => byName(nameOf(a), nameOf(b))).map((m) => (
                <tr key={m.machine}>
                  <td><Ref to={`/machines/${encodeURIComponent(m.machine)}`}>{nameOf(m)}</Ref></td>
                  <td>{m.role === null ? "no role recorded" : roleWords(m.role)}</td>
                  <td>{m.attached.length === 0 ? "nothing" : m.attached.map((a, i) => <span key={i}>{i > 0 && ", "}<Attached item={a} /></span>)}</td>
                  <td><OwnText m={m} nameOf={nameOf} /></td>
                </tr>
              ))}
            </tbody>
          </Scroll>
        )}
      </Panel>
    </>
  );
}
