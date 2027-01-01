// What each machine would get, below the changes that wait on the page Changes (ginsys/bronzeward#1731). One request for each
// machine, a few at a time, each time the list is read and again when a person opens a machine: no answer is kept to show
// later.

import { Fragment, useState } from "react";
import { type Change, words } from "./changes.ts";
import { acts, asked, BLOCKED_WORDS, type Compared, type ComparedSetting, type Comparison, comparisonPath, COMPARISON_REVISION, DECIDED_BY_WORDS, lineOf, listed, ONLY_WOULD_SAYS, onlyWould, others, outdated, unsure } from "./comparison.ts";
import { ReleaseSaid } from "./configuration-machine.tsx";
import { outcomeOf, type Said, settingName, settingWords } from "./configuration-rows.ts";
import { machineConfigurationPath, Refused, roleWords, shown, Source, Value, type View } from "./configuration.tsx";
import { Ref, useEachAgain, useReads } from "./list.tsx";
import { byName } from "./machine-name.ts";
import { type Machine, machineText, sharedAddresses } from "./machines.tsx";
import { safeSentence, safeWhole } from "./safe.ts";
import { useServerRevision } from "./shell.tsx";
import { Status, when } from "./states.tsx";

const TITLE = "What each machine would get";
const MOVED = "The changes that wait moved since this list was read.";
const UNREAD = "Could not be read.";
const READING = "Reading...";
const NO_ROLE = "This machine's role is not recorded: changes at Control planes and Workers do not reach it.";
// How the server ends its message for a change that does not fit where it gives no reason of its own.
const NO_REASON = ": this change does not fit what the cluster holds now.";
const TODAY = "“Today” is what the published texts give. A machine can still run an older release. Changes made on the machine outside Bronzeward are not in this.";
// No fault of one machine's answer names other machines, so none are listed.
const NO_MACHINES: View = { list: () => null, role: () => "" };

interface Props {
  readonly cluster: string;
  // The whole list of waiting changes.
  readonly changes: readonly Change[];
  readonly machines: readonly Machine[];
  // The place of a change, as the list above names it.
  readonly placeOf: (c: Change) => string;
  // How often the list was asked for again.
  readonly read: number;
  readonly readAgain: () => void;
}

export function Comparisons(props: Props) {
  const revision = useServerRevision();
  if (revision !== undefined && revision < COMPARISON_REVISION) {
    return <Status>This server serves API revision {revision}; comparing needs revision {COMPARISON_REVISION}.</Status>;
  }
  return <Section {...props} />;
}

// When each answer came in: a machine says when it was read, whenever it is opened.
const READ_AT = new WeakMap<Comparison, string>();

function Section({ cluster, changes, machines, placeOf, read, readAgain }: Props) {
  const shared = sharedAddresses(machines);
  const reached = asked(changes, machines)
    .map((m) => ({ id: m.id, name: machineText(m, shared) }))
    .sort((a, b) => byName(a.name, b.name));
  const signature = changes.map((c) => `${c.id}:${c.revision}`).sort().join(" ");
  const { again } = useReads();
  const [got, reread] = useEachAgain(reached.map((m) => comparisonPath(cluster, m.id)), `${read} ${again} ${signature}`);
  const state = reached.map((m) => {
    const body = got.get(comparisonPath(cluster, m.id)) as Comparison | null | undefined;
    if (body != null && !READ_AT.has(body)) READ_AT.set(body, new Date().toISOString());
    const moved = body != null && outdated(body, changes);
    const line = body === undefined ? READING : body === null ? UNREAD : moved ? MOVED : lineOf(body);
    const answer = body == null || moved ? undefined : body;
    return { ...m, body, moved, line, answer };
  });

  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  // Whether what stands open is settled: one machine opened by itself, or the person opened or closed one.
  const [settled, setSettled] = useState(false);
  if (!settled) {
    const unread = state.findIndex((m) => m.body === undefined);
    // The first machine that the changes are known to do something to, or that has a warning; once all are read, else the
    // first with something else to read.
    const first = state.slice(0, unread < 0 ? state.length : unread)
      .find((m) => m.answer !== undefined && (acts(m.answer) || (m.answer.warnings?.length ?? 0) > 0))
      ?? (unread < 0 ? state.find((m) => m.answer !== undefined && unsure(m.answer)) : undefined);
    if (first !== undefined) {
      setSettled(true);
      setOpen(new Set([first.id]));
    }
  }
  const toggle = (id: string) => {
    setSettled(true);
    // Read each time it is shown: a publication moves what a machine gets without a change to the list.
    if (!open.has(id)) reread(comparisonPath(cluster, id));
    setOpen((was) => {
      const next = new Set(was);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  };

  return (
    <section className="comparisons" aria-label={TITLE}>
      <h3>{TITLE}</h3>
      <p>{TODAY}</p>
      {state.some((m) => m.moved) && <Status>{MOVED} <button type="button" className="outline" onClick={readAgain}>Read again</button></Status>}
      {state.map((m) => (
        <details className="machine-gets" key={m.id} open={open.has(m.id)}>
          <summary onClick={(e) => { e.preventDefault(); toggle(m.id); }}><b>{m.name}</b> <span>{m.line}</span></summary>
          {open.has(m.id) && m.answer !== undefined && <One cluster={cluster} answer={m.answer} changes={changes} placeOf={placeOf} />}
        </details>
      ))}
      {changes.every((c) => c.machine !== undefined) && <p>Only the machines that a change above names are shown.</p>}
    </section>
  );
}

// A setting's name as the list above gives it: the block it stands in, then its name there.
const Name = ({ document, pointer }: { document: string; pointer: string }) => {
  const { title, name } = settingName(document, pointer);
  return <><span className="muted">{shown(title)}</span> {shown(name)}</>;
};

function One({ cluster, answer: a, changes, placeOf }: { cluster: string; answer: Comparison; changes: readonly Change[]; placeOf: Props["placeOf"] }) {
  const role = roleWords([a.machine.role ?? ""]);
  const change = (id: string) => changes.find((c) => c.id === id);
  // Each place of the changes that touch a setting, once.
  const touches = (ids: readonly string[]) => [...new Set(ids.map((id) => {
    const c = change(id);
    return c === undefined ? undefined : c.machine !== undefined ? "for this machine" : `at ${placeOf(c)}`;
  }).filter((p) => p !== undefined))].map((p) => <div key={p} className="from">A change {p} touches it.</div>);
  // A setting that the place rules refuse, and whose refusal names no change to undo.
  const unnamed = (s: ComparedSetting) => s.would?.decidedBy === "undecided"
    && !(a.blocked ?? []).some((b) => b.change !== undefined && b.settings?.some((x) => x.document === s.document && x.pointer === s.pointer));
  const rest = others(a);
  const line = (s: ComparedSetting) => <Line key={JSON.stringify([s.document, s.pointer])} setting={s} role={role} unnamed={unnamed(s)} gone={onlyWould(a) && s.would === undefined} touches={touches} />;
  return (
    <div className="machine-said">
      <p className="from">Read {when(READ_AT.get(a)!)}. <Ref to={machineConfigurationPath(cluster, a.machine.id)}>Configuration of this machine</Ref></p>
      <ReleaseSaid release={a.release} />
      {a.machine.role === null && a.changes.some((c) => !c.reaches) && <p>{NO_ROLE}</p>}
      {a.withheld && <p>You may not read this machine's own settings, so it is not compared for you.</p>}
      {(a.warnings ?? []).map((w, i) => <Status key={i}>Warning: {safeWhole(w.message)}</Status>)}
      {(a.blocked ?? []).map((b, i) => {
        const named = b.change === undefined ? undefined : change(b.change);
        // A change that does not fit and is named says the whole of it: the server's message would say it twice more.
        if (b.kind === "does-not-fit" && named !== undefined) {
          return (
            <Status key={i}>
              Cannot be saved: {BLOCKED_WORDS[b.kind]}: {shown(words(named) ?? "the change")}, {placeOf(named)}. Undo it in the list above.
              {!b.message.endsWith(NO_REASON) && <><br />{safeSentence(b.message)}</>}
            </Status>
          );
        }
        return (
          <Status key={i}>
            Cannot be saved: {BLOCKED_WORDS[b.kind]}. {safeSentence(b.message)}
            {(b.settings?.length ?? 0) > 0 && <> At: {b.settings!.map((s, j) => <Fragment key={j}>{j > 0 && ", "}<Name {...s} /></Fragment>)}.</>}
            {named !== undefined && <> To undo it: {shown(words(named) ?? "the change")}, {placeOf(named)}, in the list above.</>}
          </Status>
        );
      })}
      <Refused answer={{ refused: a.refused ?? [] }} view={NO_MACHINES} />
      {onlyWould(a) && <p>{ONLY_WOULD_SAYS}</p>}
      {(!onlyWould(a) || listed(a).length > 0) && <ul>{listed(a).map(line)}</ul>}
      {rest.length > 0 && (
        <details>
          <summary>{rest.length === 1 ? "The other setting" : `The other ${rest.length} settings`}</summary>
          <ul>{rest.map(line)}</ul>
        </details>
      )}
    </div>
  );
}

const said = (x: NonNullable<Compared["from"]>, of: ComparedSetting): Said => ({
  place: x.place, own: x.own, waiting: x.waiting, fragment: x.fragment, profile: x.profile, revision: x.revision, outcome: outcomeOf(x),
  at: x.document === of.document && x.pointer === of.pointer ? undefined : settingWords(x.document, x.pointer),
});

// One side of a setting: its value and the text that gives it, with what that text beats.
function Side({ label, value: v, of, role }: { label: string; value: Compared | undefined; of: ComparedSetting; role: string }) {
  if (v === undefined) return <div>{label}: not set</div>;
  const note = DECIDED_BY_WORDS[v.decidedBy];
  return (
    <div>
      {(v.beats ?? []).map((b, i) => (
        <div className="beaten" key={i}>
          <span className="sr-only">beats </span><s><Value of={outcomeOf(b)} /></s> <small>of <Source said={said(b, of)} role={role} /></small>
        </div>
      ))}
      <div>{label !== "" && `${label}: `}<span className="value"><Value of={v.decidedBy === "undecided" ? { kind: "undecided" } : outcomeOf(v)} /></span></div>
      {v.from !== undefined && (
        <div className="from">
          <Source said={said(v.from, of)} role={role} />
          {v.same?.map((s, i) => <Fragment key={i}>; the same in <Source said={said(s, of)} role={role} /></Fragment>)}
        </div>
      )}
      {note !== null && <div className="note">{note}</div>}
      {(v.sides?.length ?? 0) > 0 && (
        <ul className="sides">{v.sides!.map((s, i) => <li key={i}><Source said={said(s, of)} role={role} />: <Value of={outcomeOf(s)} /></li>)}</ul>
      )}
    </div>
  );
}

// gone: a setting of a result that stands alone, which that result holds no value for.
function Line({ setting: s, role, unnamed, gone, touches }: { setting: ComparedSetting; role: string; unnamed: boolean; gone: boolean; touches: (ids: readonly string[]) => React.ReactNode }) {
  // Without `changed` nothing is compared: under today's order only today's side is told, to a person who may not read the
  // settings neither side.
  // `own` also marks what the roles and All machines typed: only a text at the machine's own place is its own.
  const from = s.would?.from;
  const keepsOwn = s.changed === false && from?.place === "machine" && from.own === true && from.waiting !== true && (s.would?.beats?.some((b) => b.waiting) ?? false);
  // Nothing, a delete and an empty list or block are the same to the server: they "stay" only where both sides read the
  // same and the same text gives them. On such a row an absent side is never "not set": at a block it says only that no
  // text speaks at that exact place.
  const gives = (v: Compared) => v.from && JSON.stringify(said(v.from, s));
  const stays = s.changed === false && s.would !== undefined && s.stored !== undefined && s.stored.deleted === s.would.deleted && s.stored.value === s.would.value && gives(s.stored) === gives(s.would);
  const moves = s.changed === false && !stays;
  return (
    <li className="setting">
      <span className="setting-name"><Name document={s.document} pointer={s.pointer} /></span>
      <div className="setting-said">
        {s.changed === true && <><Side label="Today" value={s.stored} of={s} role={role} /><Side label="With the changes" value={s.would} of={s} role={role} /></>}
        {moves && s.stored !== undefined && <Side label="Today" value={s.stored} of={s} role={role} />}
        {moves && s.would !== undefined && <Side label="With the changes" value={s.would} of={s} role={role} />}
        {moves && s.would === undefined && s.stored !== undefined && <div>With the changes: no longer {s.stored.deleted ? "left out" : "written here"}</div>}
        {stays && <Side label="Stays" value={s.would} of={s} role={role} />}
        {keepsOwn && <p className="note">This machine keeps its own.</p>}
        {s.changed === undefined && s.stored !== undefined && <Side label="Today" value={s.stored} of={s} role={role} />}
        {s.changed === undefined && s.stored === undefined && s.would !== undefined && <Side label="" value={s.would} of={s} role={role} />}
        {gone && <div>Nothing is written here.</div>}
        {(s.changed === undefined || unnamed || (moves && s.would === undefined && s.stored === undefined)) && touches(s.changes)}
      </div>
    </li>
  );
}
