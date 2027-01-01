// The Configuration page of a cluster (persistence-api.md §3.1.2 "One place", ginsys/bronzeward#1730), to read only: for
// all machines, the control planes or the workers each setting that a fragment gives there, what it beats and what narrower
// places say otherwise. No machine's own text is read, and a secret is never shown. configuration-machine.tsx is the page
// of one machine.

import { Fragment, type ReactNode, type RefObject, useCallback, useEffect, useRef, useState } from "react";
import { AddSetting, Waiting } from "./add-setting.tsx";
import { Fragments } from "./attach.tsx";
import { Profiles } from "./profiles.tsx";
import type { components } from "./api/v1";
import { Changing, RowChange } from "./change-form.tsx";
import { type Answer, type Group, type MachineAnswer, type Named, type Outcome, placeRows, type Row, type Said, settingWords, sheets, widerRows } from "./configuration-rows.ts";
import { firstLine } from "./config-tree.ts";
import { PageHead } from "./layout.tsx";
import { type Load, Ref, settledRead, useItem, usePending, useReads } from "./list.tsx";
import { byName, MACHINE_NAME } from "./machine-name.ts";
import { safeLines, safeWord } from "./safe.ts";
import { useFocusOn, useServerRevision } from "./shell.tsx";
import { Loading, Status } from "./states.tsx";
import { type FormSchema, schemaFor } from "./talos-schema.ts";
import { inRules } from "./where.tsx";
import { UNNAMED_MACHINE } from "./words.ts";

type S = components["schemas"];
type Place = Answer["place"];

// The first server revision whose configuration read takes a place.
export const PLACE_REVISION = 56;
const PLACES: readonly Place[] = ["all", "controlplane", "worker"];
export const TITLES: Record<Place, string> = { all: "All machines", controlplane: "Control planes", worker: "Workers" };
const OWN_NOT_READ = "A machine's own settings are not read here, and can give another value.";
const NOTHING = "No fragment gives a setting here.";
const NOTHING_FOR_ALL = "What a machine gets stands in its own settings, or comes from a narrower place.";

export const configurationPath = (cluster: string, place: Place = "all") => `/clusters/${encodeURIComponent(cluster)}/configuration?place=${place}`;
export const machineConfigurationPath = (cluster: string, machine: string) => `/clusters/${encodeURIComponent(cluster)}/configuration?machine=${encodeURIComponent(machine)}`;
export const configurationId = (path: string): string | undefined => /^\/clusters\/([^/]+)\/configuration$/.exec(path)?.[1];

export function ConfigurationPage({ cluster, query }: { cluster: string; query: string }) {
  const revision = useServerRevision();
  const asked = new URLSearchParams(query).get("place");
  const place = PLACES.find((p) => p === asked) ?? "all";
  if (revision !== undefined && revision < PLACE_REVISION) {
    return (
      <>
        <PageHead heading="Configuration" where={inRules(cluster, false)} />
        <Status>This server serves API revision {revision}; reading a configuration by place needs revision {PLACE_REVISION} or later.</Status>
      </>
    );
  }
  return <PlaceItem cluster={cluster} place={place} />;
}

// The answers of the paths, read and read again together, so a page never pairs one answer with an older one.
// Undefined until all have answered for these paths.
export function useAnswers<T>(paths: readonly string[]): readonly Load<T>[] | undefined {
  const reads = useReads();
  const key = paths.join(" ");
  const [got, setGot] = useState<{ key: string; loads: readonly Load<T>[] }>();
  const held = useRef<string>(undefined);
  useEffect(() => {
    let live = true;
    void Promise.all(paths.map((p) => settledRead<T>(reads, p, () => live, () => held.current === key))).then((loads) => {
      if (!live || !loads.every((l) => l !== undefined)) return;
      held.current = loads.every((l) => l.kind === "ok") ? key : undefined;
      setGot({ key, loads });
    });
    return () => void (live = false);
  }, [key, reads.view, reads.again]);
  return got?.key === key ? got.loads : undefined;
}

export interface Hold {
  // Whether a newer answer waits behind the shown one.
  readonly waits: boolean;
  // How often the person asked for the newer answer: a panel opened before the last time is closed.
  readonly dropped: number;
  readonly readAgain: () => void;
  // A panel says whether it holds typed text, in the event that types it: an answer can be drawn with that character.
  readonly typing: (panel: string, on: boolean) => void;
}

// While a panel holds typed text the page keeps the answers it shows, since a newer pair can move, drop or re-order the
// row. `atOnce` names the newer pairs that cannot wait; a read that failed cannot either. The ref is the page's column,
// which takes the cursor where an answer that is taken late, or over typed text, moves the row that held it.
export function useHold<T>(got: readonly Load<T>[] | undefined, atOnce: (shown: readonly T[], next: readonly T[]) => boolean): [readonly Load<T>[] | undefined, Hold, RefObject<HTMLDivElement | null>] {
  const [typed, setTyped] = useState<ReadonlySet<string>>(new Set());
  const [shown, setShown] = useState(got);
  const [dropped, setDropped] = useState(0);
  const [held, setHeld] = useState(false);
  const [taken, setTaken] = useState(0);
  const data = (loads: readonly Load<T>[] | undefined) => (loads?.every((l) => l.kind === "ok") ? loads.map((l) => (l as { data: T }).data) : undefined);
  const before = data(shown);
  const after = data(got);
  const waits = typed.size > 0 && before !== undefined && after !== undefined && JSON.stringify(before) !== JSON.stringify(after) && !atOnce(before, after);
  if (held !== waits) setHeld(waits);
  if (!waits && shown !== got) {
    setShown(got);
    if (held || typed.size > 0) setTaken((n) => n + 1);
  }
  const column = useRef<HTMLDivElement>(null);
  useFocusOn(taken, column);
  const typing = useCallback((panel: string, on: boolean) => setTyped((all) => {
    if (all.has(panel) === on) return all;
    const next = new Set(all);
    if (on) next.add(panel);
    else next.delete(panel);
    return next;
  }), []);
  const readAgain = () => {
    setDropped((n) => n + 1);
    setTyped(new Set());
  };
  return [waits ? shown : got, { waits, dropped, typing, readAgain }, column];
}

const HIDDEN = ["secret", "withheld", "not-told"];

// Whether a newer pair of answers is taken without waiting, since it can hide a value that the page drew. It looks at
// three things, and an answer field that gives a fourth has its place here: the outcome of a row or of a text under it
// (turnsHidden); a machine's own settings no longer read (ownText); an answer that is not readable. `given` are the
// newer answers that give the page its rows. One that is not readable holds none, whatever its reason, so nothing says
// what turned hidden.
export function cannotWait(given: readonly (Answer | MachineAnswer)[], before: readonly Row[], after: readonly Row[]): boolean {
  return given.some((a) => a.readable !== true || ("ownText" in a && a.ownText !== "read")) || turnsHidden(before, after);
}

// Whether `after` holds a hidden entry that `before` does not. An entry is a row, or a text under it, that is secret,
// withheld or not told: its setting, who says it, how it is hidden and for which machines. It may say yes where no value
// left the screen. A place page asks it over the rows it draws and over all rows of the answers: a row that the page left
// out can come to be drawn, and a newer hidden row can be one that the page leaves out.
function turnsHidden(before: readonly Row[], after: readonly Row[]): boolean {
  const hidden = (rows: readonly Row[]) => rows.flatMap((r) => [
    { who: [] as unknown[], outcome: r.outcome, machines: r.machines },
    ...[r.from, ...r.beats, ...r.sides, ...r.otherwise, ...(r.same ?? [])].flatMap((s: (Said & { machines?: readonly string[] }) | undefined) => (s === undefined ? []
      : [{ who: [s.place, s.own, s.fragment, s.profile, s.at], outcome: s.outcome, machines: s.machines ?? r.machines }])),
  ].filter((t) => HIDDEN.includes(t.outcome.kind))
    .map((t) => JSON.stringify([settingWords(r.document, r.pointer), t.who, t.outcome.kind, [...t.machines].sort()])));
  const was = new Set(hidden(before));
  return hidden(after).some((entry) => !was.has(entry));
}

// The schema of the cluster's contract, for the groups and the help; `done` once it is known whether there is one.
export function useSchema(contract: string | undefined): { done: boolean; schema: FormSchema | undefined } {
  const [got, setGot] = useState<{ contract: string; schema: FormSchema | undefined }>();
  useEffect(() => {
    if (contract === undefined) return;
    let live = true;
    void schemaFor(contract).then((s) => live && setGot({ contract, schema: s.form ? s : undefined }));
    return () => void (live = false);
  }, [contract]);
  return { done: got !== undefined && got.contract === contract, schema: got?.schema };
}

// The rows that the page of a place draws: its own, and on a role's page those of All machines that reach the role.
const drawn = (place: Place, [all, here = all]: readonly Answer[]) => [placeRows(here!), place === "all" ? [] : widerRows(all!, here!)] as const;

function PlaceItem({ cluster, place }: { cluster: string; place: Place }) {
  const item = `/clusters/${encodeURIComponent(cluster)}`;
  const c = useItem<S["ClusterBody"]>(item);
  const paths = [`${item}/configuration?place=all`, ...(place === "all" ? [] : [`${item}/configuration?place=${place}`])];
  const [got, hold, column] = useHold(useAnswers<Answer>(paths), (was, now) =>
    cannotWait(now, drawn(place, was).flat(), drawn(place, now).flat()) || cannotWait(now, was.flatMap(placeRows), now.flatMap(placeRows)));
  const { done, schema } = useSchema(c.kind === "ok" ? c.data.contract : undefined);
  const failed = got?.find((l) => l.kind !== "ok");
  const pending = usePending(failed ?? c, failed === undefined ? "the cluster" : "the configuration");
  const head = <PageHead heading={`Configuration of ${TITLES[place]}`} where={inRules(cluster, false)} />;
  if (pending !== undefined) return <>{head}{pending}</>;
  const [all, here = all] = (got ?? []).map((l) => (l as { data: Answer }).data);
  if (all === undefined || here === undefined || !done) return <>{head}<Loading what="the configuration" /></>;
  const view = viewOf(cluster, [...all.machines, ...all.withoutRole]);
  const [nearRows, widerOnes] = drawn(place, [all, here]);
  const near = sheets(nearRows, schema);
  const wider = place === "all" ? undefined : sheets(widerOnes, schema);
  const role = place === "all" ? "" : roleWords([place]);
  // The settings that have a line here.
  const onPage = new Set((here.readable ? [...placeRows(here), ...(place !== "all" && all.readable ? widerRows(all, here) : [])] : [])
    .map((r) => settingWords(r.document, r.pointer)));
  return (
    <>
      {head}
      <div className="configuration">
        <Places cluster={cluster} place={place} machines={all.machines} />
        {/* One box, the grid's second column, also where no change can be made. */}
        <div ref={column} tabIndex={-1}><Changing cluster={cluster} target={{ place }} schema={schema} hold={hold} key={place}>
          <p>{OWN_NOT_READ}</p>
          {here.withoutRole.length > 0 && <Status>Left out, since no role is recorded for them: {view.list(here.withoutRole.map((m) => m.id))}.</Status>}
          <Unread answer={here} what="What stands here" view={view} />
          <Refused answer={here} view={view} />
          <AddSetting onPage={onPage} contract={c.kind === "ok" ? c.data.contract : ""} />
          <Profiles have={place === "all" ? [all] : [all, here]} />
          <Fragments have={place === "all" ? [all] : [all, here]} />
          <Waiting onPage={onPage} wider={place === "all" ? [] : [{ place: "all" }]} contract={c.kind === "ok" ? c.data.contract : ""} />
          {here.readable && (
            <section className="near" aria-label={place === "all" ? "For all machines" : `Only for ${TITLES[place]}`}>
              <h3>{place === "all" ? "For all machines" : `Only for ${TITLES[place]}`}</h3>
              {here.machines.length === 0 && <p>No machine stands here.</p>}
              {here.settings.length === 0 && <p>{NOTHING}{place === "all" && ` ${NOTHING_FOR_ALL}`}</p>}
              <Sheets groups={near} view={view} role={role} />
            </section>
          )}
          {/* What the role takes off all machines' lines is in its own answer. */}
          {wider !== undefined && here.readable && (
            <details className="far" key={place}>
              <summary>
                <b>From All machines</b>{" "}
                <span className="subjects">{!all.readable ? "cannot be read" : wider.flatMap((g) => g.sheets.map((s) => shown(s.title))).join(", ") || "no other setting"}</span>
              </summary>
              {!all.readable ? <Unread answer={all} what="What all machines give" view={view} />
                : wider.length === 0 ? <p>No other setting comes from All machines.</p>
                  : <Sheets groups={wider} view={view} role={role} />}
            </details>
          )}
        </Changing></div>
      </div>
    </>
  );
}

// The places and the machines, the page shown marked. A machine without a shown name is counted and gets no link.
export function Places({ cluster, place, machine, machines }: { cluster: string; place?: Place; machine?: string; machines: Answer["machines"] }) {
  const [find, setFind] = useState("");
  const found = machines.filter((m) => (machineName(m.name) ?? UNNAMED_MACHINE).toLowerCase().includes(find.trim().toLowerCase()))
    .sort((a, b) => byName(a.name ?? "", b.name ?? ""));
  const count = (p: Place) => (p === "all" ? machines.length : machines.filter((m) => m.role === p).length);
  return (
    <section className="places" aria-label="Places and machines">
      <ul>
        {PLACES.map((p) => (
          <li key={p}><Ref to={configurationPath(cluster, p)} current={p === place}><span>{TITLES[p]}</span><span className="count">{count(p)}</span></Ref></li>
        ))}
      </ul>
      <label>Find a machine<input type="search" value={find} onChange={(e) => setFind(e.target.value)} /></label>
      {([["Control planes", "controlplane"], ["Workers", "worker"], ["No role recorded", null]] as const).map(([title, role]) => {
        const of = found.filter((m) => m.role === role);
        const unnamed = of.filter((m) => machineName(m.name) === undefined);
        return of.length === 0 ? null : (
          <div key={title}>
            <h4>{title}</h4>
            <ul className="machines">
              {of.map((m) => machineName(m.name) !== undefined && <li key={m.id} className="machine"><Ref to={machineConfigurationPath(cluster, m.id)} current={m.id === machine}>{m.name}</Ref></li>)}
              {unnamed.length > 0 && <li className="machine">{listed(cluster, unnamed)}</li>}
            </ul>
          </div>
        );
      })}
      {machines.length > 0 && found.length === 0 && <p>No machine has that name.</p>}
    </section>
  );
}

export type View = { list: (ids: readonly string[]) => ReactNode; role: (ids: readonly string[]) => string };

// A machine's name where it has one that the console shows, never its identifier (client contracts A9 item 1).
export const machineName = (name: string | null | undefined): string | undefined => (name != null && MACHINE_NAME.test(name) ? name : undefined);
// The named machines, each a link to its page, then how many have no name, each in one box: a line breaks between them,
// not at a name's dash.
const listed = (cluster: string, machines: readonly { id: string; name?: string | null | undefined }[]): ReactNode => {
  const named = machines.flatMap(({ id, name }) => (machineName(name) === undefined ? [] : [{ id, name: name! }])).sort((a, b) => byName(a.name, b.name));
  const rest = machines.length - named.length;
  return [
    ...named.map((m) => ({ key: m.id, node: <Ref to={machineConfigurationPath(cluster, m.id)}>{m.name}</Ref> as ReactNode })),
    ...(rest === 0 ? [] : [{ key: "", node: rest === 1 ? UNNAMED_MACHINE : `${rest} unnamed machines` }]),
  ].map(({ key, node }, i) => <Fragment key={key}>{i > 0 && ", "}<span className="whole">{node}</span></Fragment>);
};
export function viewOf(cluster: string, machines: readonly Answer["machines"][number][]): View {
  const known = new Map(machines.map((m) => [m.id, m]));
  return {
    list: (ids) => listed(cluster, ids.map((id) => ({ id, name: known.get(id)?.name }))),
    role: (ids) => roleWords([...new Set(ids.map((id) => known.get(id)?.role ?? ""))]),
  };
}
// A name an author typed, as the other pages show it (client contracts A8 rule 3).
export const shown = (name: string | undefined): string => safeWord(name ?? "");

export const roleWords = (roles: readonly string[]) =>
  roles.map((r) => (r === "controlplane" ? "control planes" : r === "worker" ? "workers" : "the machine's role")).join(" and ");

const fragmentLink = (name: string | undefined, revision: string | undefined) =>
  revision === undefined ? shown(name) : <Ref to={`/fragment-revisions/${encodeURIComponent(revision)}`}>{shown(name)}</Ref>;

const UNREAD_REASON: Record<string, string> = { "not-settings": "a text cannot be read as settings" };

function Unread({ answer, what, view }: { answer: Answer; what: string; view: View }) {
  if (answer.readable) return null;
  return (
    <div className="unread">
      <Status>{what} cannot be read setting by setting: {UNREAD_REASON[answer.reason ?? ""] ?? "the server gives no reason"}.</Status>
      <NotRead entries={answer.notRead} view={view} />
    </div>
  );
}

// The fragments that could not be read, and at which machines.
export function NotRead({ entries, view }: { entries: Answer["notRead"]; view: View }) {
  return entries.map((n, i) => (
    <p key={i}>
      {n.fragments.length === 1 ? "Not to be read: fragment " : "Not to be read together: fragments "}
      {n.fragments.map((f, j) => <span key={j}>{j > 0 && " and "}{fragmentLink(f.fragment, f.revision)} (layer {shown(f.layer)})</span>)}
      , at {view.list(n.machines)}.
    </p>
  ));
}

type Fault = S["ConfigurationFault"] | S["ConfigurationPlaceFault"];
const CAUSES: Record<Fault["cause"], (f: Fault) => string> = {
  "no-revision": () => "is selected and has no revision",
  "other-layer": (f) => `does not stand in the layer that it is selected in, ${shown(f.layer)}`,
  "pin-moved": (f) => `is not at the revision that profile ${shown(f.profile)} pins`,
  "two-revisions": () => "is there in two revisions",
};

export function Refused({ answer, view }: { answer: { refused: readonly Fault[] }; view: View }) {
  return answer.refused.map((f, i) => (
    <Status key={i}>
      Not complete, and a publication would refuse it: {f.fragment === undefined ? `profile ${shown(f.profile)}` : `fragment ${shown(f.fragment)}`}{" "}
      {CAUSES[f.cause]?.(f) ?? `is refused: ${safeWord(f.cause)}`}{"machines" in f && <> ({view.list(f.machines)})</>}.
    </Status>
  ));
}

// A row holds what a person types, so a reread that adds or removes another setting must not make it a new row: its key
// is its setting, numbered among the rows of that setting only.
function keyed(rows: readonly Named[]): [string, Named][] {
  const seen = new Map<string, number>();
  return rows.map((r) => {
    const of = JSON.stringify([r.document, r.pointer]);
    const n = seen.get(of) ?? 0;
    seen.set(of, n + 1);
    return [`${of} ${n}`, r];
  });
}

export function Sheets({ groups, view, role }: { groups: readonly Group[]; view: View; role: string }) {
  return groups.map((g) => (
    <div className="sheet-group" key={g.group}>
      <h4>{g.group}</h4>
      <div>
        {g.sheets.map((s) => (
          <section className="sheet" key={s.title} aria-label={shown(s.title)}>
            <h5>{shown(s.title)}</h5>
            <ul>{keyed(s.rows).map(([key, r]) => <SettingRow key={key} row={r} name={r.name} help={r.help} view={view} role={role} />)}</ul>
          </section>
        ))}
      </div>
    </div>
  ));
}

// A long name breaks after a dot before it breaks inside a word.
export const SettingName = ({ name }: { name: string }) => (
  <span className="setting-name">{shown(name).split(".").map((part, i) => <Fragment key={i}>{i > 0 && <>.<wbr /></>}{part}</Fragment>)}</span>
);

// `role` is the role whose place is shown; what stands at a role on the page of all machines is named by its machines' roles.
function SettingRow({ row, name, help, view, role }: { row: Named; name: string; help: string | undefined; view: View; role: string }) {
  return (
    <li className="setting" data-setting={settingWords(row.document, row.pointer)} tabIndex={-1}>
      <SettingName name={name} />
      <div className="setting-said">
        {row.beats.map((b, i) => (
          <div className="beaten" key={i}>
            <span className="sr-only">beats </span><s><Value of={b.outcome} /></s> <small>of <Source said={b} role={role} /></small>
          </div>
        ))}
        <span className="value"><Value of={row.outcome} /></span>
        {row.from !== undefined && (
          <div className="from">
            <Source said={row.from} role={role} />
            {row.same?.map((s, i) => <Fragment key={i}>; the same in <Source said={s} role={role} /></Fragment>)}
          </div>
        )}
        {row.note !== undefined && <div className="note">{row.note}</div>}
        {row.sides.length > 0 && (
          <ul className="sides">
            {row.sides.map((s, i) => <li key={i}><Source said={s} role={role} />{s.outcome.kind !== "withheld" && <>: <Value of={s.outcome} /></>}</li>)}
          </ul>
        )}
        {/* Not "only": another line of the same setting can give its machines the same value. */}
        {row.some && <div className="some">For <Names ids={row.machines} view={view} />.</div>}
        {row.otherwise.map((o, i) => (
          <div className="otherwise" key={i}>
            <Source said={o} role={o.place === "role" ? view.role(o.machines) : role} />{" "}
            {o.outcome.kind === "left-out" ? "leaves it out" : <>says <Value of={o.outcome} /></>} for <Names ids={o.machines} view={view} />
          </div>
        ))}
      </div>
      {help !== undefined && <p className="help">{firstLine(help)}</p>}
      <RowChange row={{ ...row, name, help }} role={role} />
    </li>
  );
}

export function Source({ said, role }: { said: Said; role: string }) {
  if (said.waiting) return <>a change that waits {said.place === "machine" ? "for this machine" : `at ${said.place === "all" ? TITLES.all : role === roleWords(["worker"]) ? TITLES.worker : TITLES.controlplane}`}{said.at !== undefined && ` at ${shown(said.at)}`}</>;
  if (said.own) return <>its own settings{said.at !== undefined && ` at ${shown(said.at)}`}</>;
  return (
    <>
      {said.place === "all" ? "all machines" : said.place === "machine" ? "one machine" : role}, fragment {fragmentLink(said.fragment, said.revision)}
      {said.profile !== undefined && ` of profile ${shown(said.profile)}`}
      {said.at !== undefined && ` at ${shown(said.at)}`}
    </>
  );
}

// How much of a value is shown before it is folded.
const VALUE_WIDTH = 60;

// A YAML text block starts with a line of its marks alone, so its first line of text is shown.
const preview = (text: string): string => {
  const [first = "", ...rest] = text.trimEnd().split("\n");
  const line = rest.length > 0 && /^[|>+\-0-9]*$/.test(first) ? rest.join("\n").trim().split("\n")[0]! : first;
  return `${line.slice(0, VALUE_WIDTH).trimEnd()} ...`;
};

const NO_VALUE = { secret: "secret, kept in OpenBao", "left-out": "left out here", undecided: "not decided here", withheld: "not shown to you", "not-told": "not told" } as const;

export function Value({ of }: { of: Outcome }) {
  if (of.kind !== "value") return NO_VALUE[of.kind];
  const text = safeLines(of.text);
  if (text.length <= VALUE_WIDTH && !text.trimEnd().includes("\n")) return <span className="exact">{text}</span>;
  return <details className="long"><summary className="exact">{preview(text)}</summary><pre>{text}</pre></details>;
}

function Names({ ids, view }: { ids: readonly string[]; view: View }) {
  const named = view.list(ids);
  if (ids.length <= 4) return named;
  return <details className="names"><summary>{ids.length} machines</summary>{named}</details>;
}
