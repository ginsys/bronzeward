// One cluster's page (docs/design/console-pages.md §5.2, ginsys/bronzeward#1352), in look C: the path
// strip of a cluster's first time, one next step, the counts as filters over the machines, the open
// drafts and the cluster's facts. It shows no identifier. What each part says is cluster-state.ts's;
// this file reads and draws.

import { useEffect, useId, useRef, useState } from "react";
import type { components } from "./api/v1";
import { DeleteCluster } from "./cluster-delete.tsx";
import { badgeOf, type Chip, chips, clusterBar, draftTitle, failedRead, lacking, listsNotRead, READING_STEP, type Bar, type BarAction, type Facts, releaseName, rowStep, type Seen, showsStrip, STEPS, talosLine, titleBadge, type Tone } from "./cluster-state.ts";
import { RecordMachineAction } from "./forms.tsx";
import { Head, Ref, Scroll, useItem, useList, usePending, useReads, type Load } from "./list.tsx";
import { firstSentence, Note, PageHead, Panel } from "./layout.tsx";
import { byName } from "./machine-name.ts";
import { type Cluster, type Machine, machineAddress, machineText, openDrafts, Restarted, sharedAddresses } from "./machines.tsx";
import { useBody } from "./titles.tsx";
import type { Position } from "./nextstep.tsx";
import { proposalsPath } from "./proposal-paths.ts";
import { configurationPath } from "./configuration.tsx";
import { changesPath } from "./changes.ts";
import { SHARE_LINK } from "./proposal-state.ts";
import { ruleListPath } from "./rule-paths.ts";
import { safeWord } from "./safe.ts";
import { Action, useGate, useRoles, useServerRevision } from "./shell.tsx";
import { Status, useAnnounced } from "./states.tsx";
import { versionsPath } from "./versions.tsx";
import { TalosAccessSign } from "./talosaccess.tsx";
import { AdminAccess } from "./handout.tsx";
import { inSection } from "./where.tsx";
import { CLUSTER_NOTE, roleWords, RULES_LINK } from "./words.ts";

type Draft = components["schemas"]["DraftBody"];
type Release = components["schemas"]["ReleaseBody"];

export const DRAFT_MEANS = "A draft collects changes to one cluster. Nothing reaches a machine from a draft.";

// A state is always an icon, a word and a colour together (§2.3).
const ICONS: Record<Tone, string> = { green: "✓", amber: "●", blue: "↻", red: "!", grey: "–" };
export const StateBadge = ({ of }: { of: { word: string; tone: Tone } }) => (
  <span className="state" data-tone={of.tone}><span aria-hidden="true">{ICONS[of.tone]} </span>{of.word}</span>
);

function Gated({ action, cluster }: { action: BarAction; cluster: string }) {
  const reason = useGate(action.needs, { cluster });
  const id = useId();
  if (reason === undefined) return <Open action={action} />;
  return (
    <span>
      <button type="button" {...(!action.filled && { className: "outline" })} disabled aria-describedby={id}>{action.label}</button>
      <span id={id}> {reason}</span>
    </span>
  );
}
// How many machines have a release applied: proposing shared settings compares those, so the link is offered from two on (§5.11).
// The server judges the rest: a cluster whose machines share nothing says so on the page.
const appliedCount = (facts: Facts): number => facts.machines.filter((m, i) => (facts.positions[i]?.position.machine ?? m).applied !== null).length;

// The link to the page of settings the machines share. A person without author sees it off, with the reason.
function ShareLink({ cluster }: { cluster: string }) {
  const reason = useGate(["author"], { cluster });
  const id = useId();
  if (reason === undefined) return <Ref to={proposalsPath(cluster)} button="outline">{SHARE_LINK}</Ref>;
  return <span><button type="button" className="outline" disabled aria-describedby={id}>{SHARE_LINK}</button><span id={id}> {reason.toLowerCase()}</span></span>;
}

const Open = ({ action }: { action: BarAction }) => <Ref to={action.to} button={action.filled ? "filled" : "outline"}>{action.label}</Ref>;

// The one next step: a sentence and at most one button (§2.2 item 3). `cluster` is the cluster of the object the page shows,
// where the button's role is judged.
// `announce` mirrors the sentence into the page's status region, for a page whose state was announced before the bar said it.
export function NextBar({ bar, cluster, testid, announce = false }: { bar: Bar; cluster: string; testid?: string; announce?: boolean }) {
  useAnnounced(announce ? bar.text : undefined);
  return (
    <section className="next" aria-label="Next step" data-testid={testid ?? "next-step-bar"} data-done={bar.label !== "Next step"}>
      <div>
        <h3>{bar.label}</h3>
        <p>{bar.text}</p>
      </div>
      {bar.action !== undefined && (bar.action.needs.length > 0 ? <Gated action={bar.action} cluster={cluster} /> : <Open action={bar.action} />)}
    </section>
  );
}

export function PathStrip({ stage }: { stage: number | undefined }) {
  return (
    <ol className="path" aria-label="From connected to up to date" data-testid="path">
      {STEPS.map((name, i) => {
        const done = stage !== undefined && i + 1 < stage;
        return <li key={name} {...(stage === i + 1 && { "aria-current": "step" as const })} data-done={done}>{done ? "✓" : `${i + 1}.`} {name}</li>;
      })}
    </ol>
  );
}

// Every machine's position, one read each (§4 "Reads"): undefined until each has answered, then one
// entry per machine, itself undefined where its read gave no position.
// `generation` names the caller's own re-read count: an answer read under another generation is not one, so a caller that
// reads again (the draft page) never rests on what was true before. The cluster page passes none and keeps its answers.
// A caller whose list grows (Show more) reads only the machines it has no answer for under the same `generation`, view and
// read again; the answers it has stay, as the same round's. `settled` is told each answered read, a failed one included,
// so a caller that counts its reads (the apply page) counts these too.
export function usePositionRound(ids: readonly string[] | undefined, generation = "", settled?: () => void, partial = false): Readonly<Record<string, Seen>> | undefined {
  const { client, settle, undropped, again, view } = useReads();
  const wanted = ids?.join(" ");
  const stamp = `${view} ${again}`;
  type Answers = Readonly<Record<string, Load<Position>>>;
  // `read` holds the answers of the round now being read, as they come; `done` the last round every machine of which answered.
  const [read, setRead] = useState<{ generation: string; stamp: string; by: Answers }>({ generation: "", stamp: "", by: {} });
  const [done, setDone] = useState<{ generation: string; stamp: string; by: Answers }>({ generation: "", stamp: "", by: {} });
  const held = useRef(partial ? read : done);
  held.current = partial ? read : done;
  const told = useRef(settled);
  told.current = settled;
  // A read again that finds no answer keeps nothing: an old position could still say that nothing is left to do
  // (as the machine page's own position read keeps nothing).
  useEffect(() => {
    if (wanted === undefined) return;
    const ok = undropped();
    let live = true;
    // A round is taken whole, once every machine of it has answered, a failed read included: until then the last round
    // read for the same `generation` stays (`done`), so no claim rests on old and new readings side by side. A caller
    // that asks for the answers as they come (`partial`, one that judges each of its own items) gets those instead.
    const all = wanted.split(" ").filter((x) => x !== "");
    const by: Record<string, Load<Position>> = {};
    // The answers a longer list keeps are those of the round it shows: the answers as they came for a `partial` caller, and
    // for a whole-round one only those of a round that completed, as before.
    const same = held.current.generation === generation && held.current.stamp === stamp;
    if (!same) partial && setRead({ generation, stamp, by: {} });
    else for (const id of all) if (held.current.by[id] !== undefined) by[id] = held.current.by[id]!;
    const complete = () => all.every((x) => by[x] !== undefined) && setDone({ generation, stamp, by: { ...by } });
    for (const id of all.filter((x) => by[x] === undefined)) {
      void client.read<Position>(`/machines/${encodeURIComponent(id)}/position`).then((res) => {
        const put = (r: Load<Position>) => {
          by[id] = r;
          if (partial) setRead({ generation, stamp, by: { ...by } });
          told.current?.();
          complete();
        };
        // The shell hands a discarded answer to nobody: the round counts it as not read, or it would never complete.
        if (res.kind === "discarded") return void (live && put(res as unknown as Load<Position>));
        settle(res, put, () => live && ok(), () => false);
      });
    }
    complete();
    return () => void (live = false);
  }, [client, settle, undropped, wanted, generation, stamp, partial]);
  if (ids === undefined) return undefined;
  // The answers of a round now being read count only for its own generation and view: the first render after a change of
  // either must not hand out what the round before read.
  const shown = partial ? read : done;
  if (shown.generation !== generation || (partial && read.stamp !== stamp)) return {};
  return Object.fromEntries(ids.filter((id) => shown.by[id] !== undefined).map((id) => {
    const r = shown.by[id]!;
    return [id, r.kind === "ok" ? { position: r.data, recovery: r.recoveryMode === true } : undefined] as const;
  }));
}

export function usePositions(ids: readonly string[] | undefined, generation = "", settled?: () => void): readonly Seen[] | undefined {
  const round = usePositionRound(ids, generation, settled);
  if (ids === undefined || round === undefined) return undefined;
  if (ids.length === 0) return [];
  return ids.some((id) => !(id in round)) ? undefined : ids.map((id) => round[id]);
}

// The counts above a list of machines, each a filter over it: `all` is the first button's text, `on` the pressed state.
export function StateChips({ all, counted, on, pick, note }: { all: string; counted: readonly Chip[]; on: string | undefined; pick: (key: string | undefined) => void; note?: string }) {
  const chip = (key: string | undefined, text: string, icon?: Tone) => (
    <button key={key ?? "all"} type="button" className="outline chip" aria-pressed={on === key} onClick={() => pick(key)}>
      {icon !== undefined && <span aria-hidden="true">{ICONS[icon]} </span>}{text}
    </button>
  );
  return (
    <div className="chips" role="group" aria-label="Machines by state">
      {chip(undefined, all)}
      {counted.map((c) => chip(c.key, c.text, c.tone))}
      {note !== undefined && <span className="muted">{note}</span>}
    </div>
  );
}

export function MachineTable({ facts }: { facts: Facts }) {
  const [filter, setFilter] = useState<string>();
  const counted = chips(facts);
  const shown = counted.some((c) => c.key === filter) ? filter : undefined;
  const shared = sharedAddresses(facts.machines);
  const rows = facts.machines.map((m, i) => ({ m, seen: facts.positions[i] })).filter((r) => shown === undefined || badgeOf(r.seen).key === shown)
    .sort((a, b) => byName(a.m.name ?? "", b.m.name ?? ""));
  return (
    <>
      <StateChips all={`All ${facts.machines.length}`} counted={counted} on={shown} pick={setFilter} />
      <Scroll label="Machines of this cluster">
        <Head cols={["Machine", "Role", "Address", "State", "Release applied", "Next step"]} />
        <tbody>
          {rows.map(({ m, seen }) => {
            const step = rowStep(seen);
            const applied = (seen?.position.machine ?? m).applied;
            return (
              <tr key={m.id}>
                <th scope="row"><Ref to={`/machines/${m.id}`}>{machineText(m, shared)}</Ref></th>
                <td>{m.role == null ? "not recorded" : safeWord(roleWords(m.role))}</td>
                <td>{machineAddress(m.talosEndpoint) ?? "not shown"}</td>
                <td><StateBadge of={badgeOf(seen)} /></td>
                <td>{applied === null ? "none" : <Ref to={`/releases/${applied.release}`}>{releaseName(applied.release, facts)}</Ref>}</td>
                <td>{step.to === undefined ? step.text : <Ref to={step.to}>{step.text}</Ref>}</td>
              </tr>
            );
          })}
        </tbody>
      </Scroll>
    </>
  );
}

// What a draft holds, by kind.
export function holds(d: Draft): string {
  const imports = d.entries.filter((e) => (e as { kind?: unknown }).kind === "import-base").length;
  const other = d.entries.length - imports;
  const parts = [
    ...(imports > 0 ? [`${imports} imported ${imports === 1 ? "configuration" : "configurations"}`] : []),
    ...(other > 0 ? [`${other} ${imports > 0 ? "other " : ""}${other === 1 ? "change" : "changes"}`] : []),
  ];
  return parts.length === 0 ? "nothing yet" : parts.join(", ");
}

export function OpenDraftsView({ drafts }: { drafts: readonly Draft[] }) {
  if (drafts.length === 0) return <Status>No open draft in this cluster.</Status>;
  return (
    <Scroll label="Open drafts of this cluster">
      <Head cols={["Draft", "Holds"]} />
      <tbody>
        {drafts.map((d) => (
          <tr key={d.id}><th scope="row"><Ref to={`/drafts/${encodeURIComponent(d.id)}`}>{draftTitle(d)}</Ref></th><td>{holds(d)}</td></tr>
        ))}
      </tbody>
    </Scroll>
  );
}

// The first API revision with `GET /clusters/{id}/unnamed-images`; an earlier server answers 404, so it is not asked.
const UNNAMED_REVISION = 76;
type Unnamed = components["schemas"]["UnnamedImagesBody"];
export const UNNAMED_NOT_READ = "Which machines leave a Kubernetes image unnamed could not be read.";
export const UNNAMED_LEAD = "Machines that leave a Kubernetes image to the default of their Talos:";
export const UNNAMED_NEXT = "Before you upgrade the Talos of one of them, name the Kubernetes version for these images, publish, and apply the release (adopt a machine that was only imported first): an upgrade otherwise changes them.";
export const unreadableText = (names: string) => `Bronzeward cannot tell which Kubernetes images the configuration of ${names} names. Check on each machine that its configuration names them before you upgrade its Talos.`;
const together = new Intl.ListFormat("en-GB");

// The machines that leave an image unnamed, and those whose configuration Bronzeward cannot read
// (ginsys/bronzeward#1212). A read not yet answered shows nothing; one that failed says so.
function UnnamedImages({ set, machines }: { set: Unnamed | null | undefined; machines: readonly Machine[] }) {
  if (set === undefined) return null;
  // An answer without its two lists of machines is no answer: it must not throw, and must not read as no such machine.
  const filled = (v: unknown) => typeof v === "string" && v !== "";
  const listed = (list: unknown, also: (m: Record<string, unknown>) => boolean) => Array.isArray(list) && list.every((m) => filled(m?.id) && also(m));
  const strings = (v: unknown) => Array.isArray(v) && v.length > 0 && v.every(filled);
  if (set === null || !listed(set.unnamed, (m) => strings(m["images"])) || !listed(set.unreadable, () => true)) return <p data-testid="unnamed-images">{UNNAMED_NOT_READ}</p>;
  if (set.unnamed.length + set.unreadable.length === 0) return null;
  const shared = sharedAddresses(machines);
  // A machine recorded since the list was read has only its name.
  const text = (r: { id: string; name: string | null }) => machineText(machines.find((m) => m.id === r.id) ?? r, shared);
  const groups = new Map<string, string[]>();
  for (const m of set.unnamed) {
    const images = together.format(m.images);
    groups.set(images, [...(groups.get(images) ?? []), text(m)]);
  }
  const named = (names: string[]) => together.format(names.sort(byName));
  return (
    <div data-testid="unnamed-images">
      {groups.size > 0 && <>
        <p>{UNNAMED_LEAD}</p>
        <ul>{[...groups].map(([images, names]) => <li key={images}>{named(names)}: {images}</li>).sort((a, b) => byName(String(a.key), String(b.key)))}</ul>
        <p>{UNNAMED_NEXT}</p>
      </>}
      {set.unreadable.length > 0 && <p>{unreadableText(named(set.unreadable.map(text)))}</p>}
    </div>
  );
}

export function ClusterItem({ id }: { id: string }) {
  const { go } = useReads();
  const revision = useServerRevision();
  // A server of an earlier revision has no such route and is not asked.
  const unnamedPath = revision !== undefined && revision >= UNNAMED_REVISION ? `/clusters/${encodeURIComponent(id)}/unnamed-images` : undefined;
  const answer = useBody<Unnamed>(unnamedPath);
  // The last answer stays while a later read is out, so the note keeps its place.
  const answered = useRef<{ id: string; set: Unnamed | null }>(undefined);
  if (answer !== undefined) answered.current = { id, set: answer };
  const unnamed = answered.current?.id === id ? answered.current.set : undefined;
  const imagesPending = unnamedPath !== undefined && unnamed === undefined;
  const c = useItem<Cluster>(`/clusters/${encodeURIComponent(id)}`);
  const pending = usePending(c, "the cluster");
  const [machines] = useList<Machine>("/machines", new URLSearchParams({ cluster: id }).toString(), true);
  const [drafts, , draftsReading] = useList<Draft>("/drafts", "", true);
  const [releases, , releasesReading] = useList<Release>("/releases", "", true);
  const machinesPending = usePending(machines, "machines");
  const draftsPending = usePending(drafts, "drafts");
  const releasesPending = usePending(releases, "releases");
  const positions = usePositions(machines.kind === "ok" ? machines.data.items.map((m) => m.id) : undefined);
  const settled = useRef("");
  const warden = useRoles().includes("warden");
  // The cluster whose Talos access read has ended.
  const [checked, setChecked] = useState("");
  if (c.kind !== "ok") return <><h2>Cluster</h2>{pending}</>;
  const d = c.data;
  // A drafts or releases read that failed keeps the machines as read: their states need neither list, the step needs both and is not named.
  const lack = lacking(drafts.kind, releases.kind);
  const items = <T,>(l: { kind: string; data?: { items: T[] } }): readonly T[] => (l.kind === "ok" ? l.data!.items : []);
  const facts: Facts | undefined = machines.kind === "ok" && positions !== undefined && positions.length === machines.data.items.length
    && (lack !== undefined || (drafts.kind === "ok" && releases.kind === "ok"))
    ? { cluster: d.id, machines: machines.data.items, positions, drafts: items(drafts), releases: items(releases) }
    : undefined;
  const state = facts && titleBadge(facts);
  const bar = facts && (lack === undefined ? clusterBar(facts) : listsNotRead(lack));
  // The next step after adopting opens the same page: the header then offers no second link to it (one button for one place).
  const share = facts !== undefined && appliedCount(facts) >= 2 && bar?.action?.to !== proposalsPath(d.id);
  // The three lists alone say whether the path is drawn; the positions only give its stage.
  const path = machines.kind === "ok" && drafts.kind === "ok" && releases.kind === "ok" && machines.data.items.length > 0 && showsStrip(releases.data.items, d.id);
  const step = bar ?? (failedRead(machines.kind) ? undefined : READING_STEP);
  // The panels stand below content whose height only the facts give, so nothing in them is offered before that is
  // final (ginsys/bronzeward#1773). Once shown they stay: a later read must not take away what a person typed there.
  // A failed read ends its own wait only: a list still being read would push what stands below it when it arrives.
  // A list read again keeps its earlier result, a failure included, so whether it is being read counts too.
  const listed = drafts.kind !== "loading" && releases.kind !== "loading" && !draftsReading && !releasesReading;
  // The note on unnamed images stands above controls too, so they wait for its read, however it ends.
  if (listed && !imagesPending && (facts !== undefined || failedRead(machines.kind))) settled.current = d.id;
  const shown = settled.current === d.id;
  const waiting = machinesPending ?? (failedRead(drafts.kind) ? undefined : draftsPending) ?? (failedRead(releases.kind) ? undefined : releasesPending)
    ?? (facts === undefined ? <Status>Loading each machine's state</Status> : undefined)
    ?? (!shown && imagesPending ? <Status>Loading which images each machine names</Status> : undefined);
  const talos = talosLine(d.contract, items(machines));
  return (
    <>
      <PageHead heading={d.name} where={inSection("/clusters")} actions={<><Ref to={configurationPath(d.id)} button="outline">Configuration</Ref><Ref to={changesPath(d.id)} button="outline">Changes</Ref><Ref to={versionsPath(d.id)} button="outline">Versions</Ref><Ref to={ruleListPath(d.id)} button="outline">{RULES_LINK}</Ref>{share && <span className="own-row"><ShareLink cluster={d.id} /></span>}</>}>
        {/* Drawn empty until the state is known: its place keeps a long name's lines the same. */}
        <p className="beside-name" data-testid={state && "cluster-state"}>{state !== undefined && <StateBadge of={state} />}</p>
      </PageHead>
      {path && <PathStrip stage={bar?.stage} />}
      {step !== undefined && <NextBar bar={step} cluster={d.id} announce={bar !== undefined} />}
      {!shown && waiting}
      <div hidden={!shown}>
      <Panel title={machines.kind === "ok" ? `Machines (${machines.data.items.length})` : "Machines"} label="Machines" actions={<RecordMachineAction cluster={d.id} variant="secondary" />}>
        {machines.kind === "ok" && <Restarted list={machines.data} />}
        <p data-testid="talos-line">{talos.written}{talos.run !== undefined && <>{" "}<Ref to={`/machines?cluster=${encodeURIComponent(d.id)}`}>{talos.run}</Ref></>}{talos.rest !== undefined && ` ${talos.rest}`}</p>
        {shown && (waiting ?? (facts!.machines.length === 0 ? <Status>No machines recorded in this cluster.</Status>
          : <>{failedRead(drafts.kind) && draftsPending}{failedRead(releases.kind) && releasesPending}<MachineTable facts={facts!} /></>))}
        {shown && <UnnamedImages set={unnamed} machines={machines.kind === "ok" ? machines.data.items : []} />}
      </Panel>
      <Panel title="Open drafts" actions={<Action label="Create draft" needs={["author"]} scope={{ cluster: d.id }} variant="secondary" onClick={() => go(`/drafts/new?cluster=${encodeURIComponent(d.id)}`)} />}>
        <p>{DRAFT_MEANS}</p>
        {drafts.kind === "ok" ? <><Restarted list={drafts.data} /><OpenDraftsView drafts={openDrafts(drafts.data.items, d.id)} /></> : draftsPending}
      </Panel>
      <Panel title="About this cluster">
        <dl>
          <dt>Kubernetes endpoint</dt><dd>{d.endpoint}</dd>
          <dt>Configuration written for</dt><dd>Talos {d.contract}</dd>
        </dl>
        <TalosAccessSign cluster={d.id} onEnd={setChecked} />
      </Panel>
      </div>
      {/* Under the warden's Talos access line, so it waits for that read too. */}
      <div hidden={!shown || (warden && checked !== d.id)}>
      <AdminAccess cluster={d.id} name={d.name} />
      <DeleteCluster cluster={d.id} />
      <Note line={firstSentence(CLUSTER_NOTE)} parts={[CLUSTER_NOTE]} />
      </div>
    </>
  );
}
