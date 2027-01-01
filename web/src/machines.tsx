// The machine list (wireframe W2). The server filters machines
// by cluster; the browser filters them by state over all pages (G9). A row's state and the counts above
// the list are cluster-state.ts's, from each machine's position. A machine is shown by its name
// where the body carries one and it passes the grammar, else by its address, else as an unnamed machine;
// its identifier is the link's title (G8, client contracts A9).

import { useState } from "react";
import type { components } from "./api/v1";
import { adoptedPending } from "./adoption.ts";
import { StateBadge, StateChips, usePositionRound } from "./cluster-page.tsx";
import { badgeOf, chips, rowStep, type Seen } from "./cluster-state.ts";
import { AddClusterAction, RecordMachineAction } from "./forms.tsx";
import { MACHINE_NAME } from "./machine-name.ts";
import { OnboardClusterAction } from "./onboard.tsx";
import { EmptyList, Head, Id, type Listed, More, Ref, RESTARTED, Scroll, useList, usePending } from "./list.tsx";
import { SAFE, safeWord } from "./safe.ts";
import { Status } from "./states.tsx";
import { firstSentence, Note, PageHead, Panel } from "./layout.tsx";
import { Named } from "./titles.tsx";
import { CHANGED_ON_THE_MACHINE, DIFFERS_IN_FORM_ONLY, LAST_READ_MATCHED, MACHINES_NOTE, NAME_NOT_READ, NOT_MANAGED_YET, RELEASE_NOT_APPLIED_YET, UNNAMED_MACHINE, UNNAMED_MACHINE_HEADING } from "./words.ts";

export type Machine = components["schemas"]["MachineBody"];
export type Cluster = components["schemas"]["ClusterBody"];
type Draft = components["schemas"]["DraftBody"];

// The state filter's values, each a fact about a machine.
export const STATES = [
  ["drifted", CHANGED_ON_THE_MACHINE],
  ["frozen", "Frozen"],
  ["pending", RELEASE_NOT_APPLIED_YET],
  ["matches", LAST_READ_MATCHED],
  ["not-handed-over", NOT_MANAGED_YET],
] as const;

// The filter's facts that hold for a machine, from the list's fields alone: openDrift is the only authority for drift,
// and a match is never health (journeys §2.4). These filter the list and are not the state a row shows: that is
// cluster-state.ts's, from the machine's position, so a row under one filter can show another state.
export function facts(m: Machine): string[] {
  const out: string[] = [];
  if (m.openDrift !== null) out.push(CHANGED_ON_THE_MACHINE);
  if (m.frozen) out.push("Frozen");
  // An adopted machine's release is not one that waits to be applied, so it is outside that filter.
  if (m.pendingConvergence && !adoptedPending(m)) out.push(RELEASE_NOT_APPLIED_YET);
  if (m.desired === null && m.applied === null) out.push(NOT_MANAGED_YET);
  else if (m.openDrift === null && !m.pendingConvergence && m.applied !== null && m.observed?.release === m.applied.release) out.push(LAST_READ_MATCHED);
  return out;
}

// A reading's age at `now`, as W2 shows it, so a reading from another day never looks current. The
// list takes `now` when it renders, and a read again renders it anew. A time more than a minute ahead
// of this browser's clock is said so, never "just now", and a time that does not parse has no age.
function age(at: string, now: number): string {
  const ms = now - Date.parse(at);
  if (Number.isNaN(ms)) return "age unknown";
  if (ms < -60_000) return "ahead of this browser's clock";
  const min = Math.floor(ms / 60_000);
  if (min < 1) return "just now";
  if (min < 60) return `${min} min ago`;
  if (min < 1440) return `${Math.floor(min / 60)} h ago`;
  return `${Math.floor(min / 1440)} d ago`;
}

export function observed(m: Machine, now: number): string {
  const o = m.observed;
  if (o === null) return "none";
  const to = o.release ?? undefined;
  const what = to !== undefined && to === m.applied?.release ? "= applied" : to !== undefined && to === m.desired ? "= desired"
    : m.applied !== null ? "differs from the release applied" : m.desired !== null ? "differs from the release desired" : "nothing to compare with";
  return `${what}, ${age(o.at, now)}`;
}

// The Talos version the machine ran when a read last got it (API revision 72). A server of an earlier
// revision leaves the member out, and nothing is then known about it.
export function talos(m: Machine, now: number): string {
  const r = m.runningTalos;
  if (r === undefined) return "-";
  return r === null ? "not read" : `${safeWord(r.version)}, ${age(r.at, now)}`;
}

// G8: the node ID when the machine was recorded by it, else its SMBIOS UUID.
const safeValue = (v: unknown): string => (typeof v === "string" && SAFE.test(v) ? v : "unknown");
// A machine's page keeps the whole value, labelled with what it is: a person compares it with what Talos itself reports.
export const node = (m: Machine) => (m.hardware.talosNodeId != null ? `Talos node ID ${safeValue(m.hardware.talosNodeId)}` : `SMBIOS UUID ${safeValue(m.hardware.smbiosUuid)}`);
// A list's cell keeps the whole value too: machines of one fixture or one image share a prefix, so a cut makes rows read alike.
export const nodeLabel = (m: Machine) => (m.hardware.talosNodeId != null ? `node ${safeValue(m.hardware.talosNodeId)}` : `UUID ${safeValue(m.hardware.smbiosUuid)}`);
// A release as its title (the identifier is the title attribute): `Named` reads it through the page's store.
export const release = (id: string | null) => <Named id={id} />;

// A9: a name is remote text, shown only when the received value matches the grammar (machine-name.ts),
// else the machine is shown by its address. It replaces A7's control and format character test.
export const machineName = (name: unknown): string | undefined => (typeof name === "string" && MACHINE_NAME.test(name) ? name : undefined);

// What a display reads of a machine: a body, a list row, or the part of one a view holds.
export type MachineLike = { id: string; name?: unknown; talosEndpoint?: unknown; hardware?: Pick<Machine["hardware"], "talosNodeId" | "smbiosUuid"> };

// A9 item 1: an endpoint is remote text, shown only when it has the stored form (an IPv4 address or a
// bracketed IPv6 address, then a port; `0001_schema.sql` talos_endpoint_form). The port is dropped, and
// the brackets with it. A value of another shape shows nothing: it is split by the form and never on ":",
// which would cut an IPv6 address.
const ENDPOINT = /^(?:((?:\d{1,3}\.){3}\d{1,3})|\[([0-9a-f:.]+)\]):([1-9]\d{0,4})$/;
export function machineAddress(endpoint: unknown): string | undefined {
  if (typeof endpoint !== "string" || endpoint.length > 64) return undefined;
  const m = ENDPOINT.exec(endpoint);
  if (m === null || Number(m[3]) > 65535) return undefined;
  const v4 = m[1];
  if (v4 !== undefined) return v4.split(".").every((o) => Number(o) <= 255) ? v4 : undefined;
  return m[2];
}

// The node ID or UUID of G8 for a suffix, cut to `cut` characters when longer than eight: `node 4c1f…`,
// `UUID 9a3e…`. A machine holds exactly one of the two (`machine_identity_key`). It is remote text like a name: a
// value that is not safe to show (A8 rule 3) reads "unknown".
const SHORT = 4;
const nodeShort = (h: MachineLike["hardware"], cut = SHORT): string => {
  const [kind, given] = h?.talosNodeId != null ? ["node", h.talosNodeId] : ["UUID", h?.smbiosUuid];
  const value = typeof given === "string" && SAFE.test(given) ? given : "unknown";
  return `${kind} ${value.length > Math.max(8, cut) ? `${value.slice(0, cut)}…` : value}`;
};

// The addresses that two or more unnamed machines of a list in hand share, each with the length its suffixes are
// cut to: four characters, or longer where machines of one address would otherwise read alike (VMware UUIDs
// share a prefix). Only such a list can tell: a pair on different pages, or a page that shows one machine, gets
// no suffix.
export function sharedAddresses(machines: readonly MachineLike[]): ReadonlyMap<string, number> {
  const groups = new Map<string, MachineLike[]>();
  for (const m of machines) {
    const address = machineName(m.name) === undefined ? machineAddress(m.talosEndpoint) : undefined;
    if (address !== undefined) groups.set(address, [...(groups.get(address) ?? []), m]);
  }
  const shared = new Map<string, number>();
  for (const [address, group] of groups) if (group.length > 1) shared.set(address, suffixCut(group));
  return shared;
}

// The length a group's suffixes are cut to: lengthened until they tell as many apart as the whole values do;
// equal values never will.
function suffixCut(group: readonly MachineLike[]): number {
  const whole = new Set(group.map((m) => nodeShort(m.hardware, 300))).size;
  let cut = SHORT;
  while (new Set(group.map((m) => nodeShort(m.hardware, cut))).size < whole) cut++;
  return cut;
}

// A machine as text, where a title or a link names it (A8 rule 1, as ginsys/bronzeward#1055 amends it for the web): its
// name, else its address, with the shortened node ID or UUID where the list in hand holds two with that
// address, else "an unnamed machine". Never its identifier: that stays on the detail line.
export function machineText(m: MachineLike, shared?: ReadonlyMap<string, number>): string {
  const name = machineName(m.name);
  if (name !== undefined) return name;
  const address = machineAddress(m.talosEndpoint);
  if (address === undefined) return UNNAMED_MACHINE;
  const cut = shared?.get(address);
  return cut === undefined ? address : `${address} (${nodeShort(m.hardware, cut)})`;
}

// A machine page's heading: "Machine cp1", "Machine 172.31.104.15", or "Unnamed machine".
export function machineHeading(m: MachineLike): string {
  const text = machineText(m);
  return text === UNNAMED_MACHINE ? UNNAMED_MACHINE_HEADING : `Machine ${text}`;
}

// A choice in a list of machines: the text, and the endpoint beside it where the text is a name and the endpoint
// has its stored form (A9 item 1).
export function machineOption(m: MachineLike, shared?: ReadonlyMap<string, number>): string {
  const text = machineText(m, shared);
  return machineName(m.name) === undefined || machineAddress(m.talosEndpoint) === undefined ? text : `${text} ${String(m.talosEndpoint)}`;
}

// The choices of a list that spans clusters, by machine id. A name is unique only within its cluster and an endpoint
// is not unique at all, so two named machines of different clusters can read alike: those choices carry the
// machine's node ID or UUID, as unnamed machines of one address do.
export function machineOptions(machines: readonly MachineLike[], shared?: ReadonlyMap<string, number>): ReadonlyMap<string, string> {
  const rows = machines.map((m) => ({ m, text: machineOption(m, shared) }));
  const alike = new Map<string, MachineLike[]>();
  for (const { m, text } of rows) if (machineName(m.name) !== undefined) alike.set(text, [...(alike.get(text) ?? []), m]);
  const cuts = new Map<string, number>();
  for (const [text, group] of alike) if (group.length > 1) cuts.set(text, suffixCut(group));
  return new Map(rows.map(({ m, text }) => {
    const cut = machineName(m.name) === undefined ? undefined : cuts.get(text);
    return [m.id, cut === undefined ? text : `${text} (${nodeShort(m.hardware, cut)})`];
  }));
}

// A machine's link: the text above, the whole identifier the title. The one display of a machine for every view.
export const MachineRef = ({ machine, shared }: { machine: MachineLike; shared?: ReadonlyMap<string, number> }) => (
  <Ref to={`/machines/${machine.id}`}>{machineText(machine, shared)}</Ref>
);

export function Filter({ label, value, options, onChange }: { label: string; value: string; options: readonly (readonly [string, string])[]; onChange: (v: string) => void }) {
  return (
    <label>
      {label}{" "}
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">all</option>
        {options.map(([v, t]) => <option key={v} value={v}>{t}</option>)}
      </select>{" "}
    </label>
  );
}

// A row's state: the cluster page's badge of the same position, and for a changed machine the way to its decision. A
// freeze that the badge does not name, and a difference in form only, stand beside it. The box keeps its size while the
// position is read (`app.css`), so no row moves when the answer comes.
function RowState({ m, reading, seen }: { m: Machine; reading: boolean; seen: Seen }) {
  const state = badgeOf(seen);
  const step = state.key === "drift" ? rowStep(seen) : undefined;
  // The position is its own read: what stands beside the badge comes from the same one as the badge.
  const of = seen?.position.machine ?? m;
  const frozen = of.frozen && state.key !== "frozen";
  return (
    <div className="machine-state">
      <div>{reading ? "Reading state" : <StateBadge of={state} />}</div>
      <div>
        {step?.to !== undefined && <><Ref to={step.to}>{step.text}</Ref>{" "}</>}
        {frozen && <StateBadge of={{ word: "Frozen", tone: "grey" }} />}
      </div>
      {of.formOnly && <small className="muted">{DIFFERS_IN_FORM_ONLY}</small>}
    </div>
  );
}

export function Machines({ query, go }: { query: string; go: (to: string) => void }) {
  const q = new URLSearchParams(query);
  const cluster = q.get("cluster") ?? "";
  const state = STATES.find(([v]) => v === q.get("state"));
  const [list, more, busy] = useList<Machine>("/machines", cluster === "" ? "" : new URLSearchParams({ cluster }).toString(), state !== undefined);
  const [clusters] = useList<Cluster>("/clusters", "", true);
  const unread = usePending(clusters, "clusters");
  const options: (readonly [string, string])[] = clusters.kind === "ok" ? clusters.data.items.map((c) => [c.id, c.name]) : [];
  // The selected cluster keeps its option while the clusters are not read, so the filter never
  // says "all" over a filtered list.
  if (cluster !== "" && !options.some(([id]) => id === cluster)) options.push([cluster, `a cluster ${NAME_NOT_READ}`]);
  let body = usePending(list, "machines");
  const matching = list.kind === "ok" ? list.data.items.filter((m) => state === undefined || facts(m).includes(state[1])) : undefined;
  // One position read for each machine of the list in hand that the filter shows, all sent at once (console pages §5.4).
  // Each row fills in as its answer comes, and keeps it over Show more; a machine with none yet says it is being read.
  const positions = usePositionRound(matching?.map((m) => m.id), "", undefined, true) ?? {};
  const [picked, setPicked] = useState<string>();
  const filter = (k: string, v: string) => {
    if (v === "") q.delete(k);
    else q.set(k, v);
    go(q.size > 0 ? `/machines?${q}` : "/machines");
  };
  if (list.kind === "ok" && matching !== undefined) {
    const now = Date.now();
    const shared = sharedAddresses(list.data.items);
    // Counted once every row has its answer. A picked count stands, over the answered rows, while rows are read (a
    // refresh, another cluster, Show more), and ends when every row is read and none has its state.
    const read = matching.filter((m) => m.id in positions);
    const whole = read.length === matching.length;
    const counted = whole || picked !== undefined ? chips({ positions: read.map((m) => positions[m.id]) }, whole ? undefined : picked) : [];
    const on = counted.some((c) => c.key === picked) ? picked : undefined;
    if (picked !== undefined && on === undefined) setPicked(undefined);
    const shown = on === undefined ? matching : read.filter((m) => badgeOf(positions[m.id]).key === on);
    body = matching.length === 0 && more === undefined
      ? <EmptyList list={list.data} text={cluster === "" && state === undefined ? "No machines recorded yet." : "No machine matches this filter."} />
      : (
        <>
          <StateChips all={more === undefined ? `All ${matching.length}` : `First ${matching.length}`} counted={counted} on={on} pick={setPicked}
            {...(more !== undefined && { note: "More machines below; counts are of these." })} />
          <Scroll label="Machines">
            <Head cols={["Machine", "Endpoint", "Talos", "Node", "Desired", "Applied (source)", "Observed", "State"]} />
            <tbody>
              {on !== undefined && shown.length === 0 && <tr><td colSpan={8}>Reading state</td></tr>}
              {shown.map((m) => (
                <tr key={m.id}>
                  <th scope="row"><MachineRef machine={m} shared={shared} /></th>
                  <td>{m.talosEndpoint}</td>
                  <td title={m.runningTalos?.at}>{talos(m, now)}</td>
                  <td>{nodeLabel(m)}</td>
                  <td>{release(m.desired)}</td>
                  <td>{m.applied === null ? "none" : <>{release(m.applied.release)} ({safeWord(m.applied.source)})</>}</td>
                  <td title={m.observed?.at}>{observed(m, now)}</td>
                  <td><RowState m={m} reading={!(m.id in positions)} seen={positions[m.id]} /></td>
                </tr>
              ))}
            </tbody>
          </Scroll>
          <More list={list.data} shown={shown.length} more={more} busy={busy} secondary />
        </>
      );
  }
  // The console layout (docs/design/console-layout.md §4 group A): the page's one filled button is Add machine, the two ways to
  // bring in a cluster are outlined, and the filters are the toolbar row at the top of the table's panel.
  return (
    <>
      <PageHead heading="Machines" actions={<><RecordMachineAction cluster={cluster} /><AddClusterAction variant="secondary" /><OnboardClusterAction variant="secondary" /></>} />
      <Note line={firstSentence(MACHINES_NOTE)} parts={[MACHINES_NOTE]} />
      {/* The panel's name differs from the table region's ("Machines"), so a screen reader never meets two regions of one name. */}
      <Panel title="Machines" label="The machine list">
        <div className="toolbar">
          <Filter label="Cluster:" value={cluster} options={options} onChange={(v) => filter("cluster", v)} />
          {clusters.kind !== "loading" && unread}
          <Filter label="State:" value={state?.[0] ?? ""} options={STATES} onChange={(v) => filter("state", v)} />
        </div>
        {body}
        <p>Health is not checked.</p>
      </Panel>
    </>
  );
}

// A list read again from its start after the server refused its position says so (§8, "Epoch changed").
export const Restarted = ({ list }: { list: Listed<unknown> }) => (list.restarted ? <Status testid="restarted">{RESTARTED}</Status> : null);

// GET /drafts has no cluster filter, so a cluster's open drafts are picked in the browser from every
// page of the list, as the Drafts and releases page does.
export const openDrafts = (drafts: readonly Draft[], cluster: string) => drafts.filter((d) => d.cluster === cluster && d.state === "open");
