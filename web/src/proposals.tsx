// The page "Settings your machines share" (operator experience §5.11, ginsys/bronzeward#1385): the shared fragments Bronzeward proposes
// for a cluster's machines, and one press that puts the ticked ones into a draft. The page computes no verdict, no projection and no
// carve: it words what the server served (proposal-state.ts). The proposals hold the text of imported configurations, which can hold
// a value nobody marked, so they are held in this page's memory only, shown read-only, and dropped on leaving the page, on pagehide
// and on sign-out, as the protected import review's text is (client contracts §11.4 item 1; claim.tsx).

import { type FormEvent, type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { components } from "./api/v1";
import { discardOn, newest } from "./claim.tsx";
import { documentWords, placeWords } from "./compare.tsx";
import { ConfigFields } from "./config-fields.tsx";
import { createdId, keepOnDone } from "./drafts.tsx";
import { NO_ASSIST, Result, startsNew, useSend, useWrites } from "./forms.tsx";
import { PageHead, Panel } from "./layout.tsx";
import { Ref, useList, usePending, useReads, useSettled } from "./list.tsx";
import { type Machine, machineText, openDrafts, sharedAddresses } from "./machines.tsx";
import { useClusterContract, useParsed } from "./parsed-document.ts";
import { codeOf } from "./problems.tsx";
import {
  ACCEPTED, acceptBody, COMPARED, confirmation, coversCount, DRAFT_GONE, DRAFTS_OFF, DRAFTS_READING, DRAFTS_UNREAD,draftTitle, forWhom, groupRank, leftOutWords, MAX_ACCEPTED, machineRows,
  nameProblems, NAMES_OFF, NAMES_UNREAD, NOTHING_TICKED, nothingToPropose,
  PROJECTED, PROJECTED_NOTE, refusedWords, SHARED_NOTE, settingCount, settingsWords, STALE_INPUT, STAYS_TITLE, stayWords, TOO_MANY, whyNotOffered, type LeftOut, type MachineRow, type Proposal,
} from "./proposal-state.ts";
import { safeText, safeWord } from "./safe.ts";
import { Action } from "./shell.tsx";
import { Status } from "./states.tsx";
import { draftName } from "./titles.ts";
import { useBody } from "./titles.tsx";
import { inRules } from "./where.tsx";
import { NAME_NOT_SHOWN } from "./words.ts";

type S = components["schemas"];
type Body = S["ProposalsBody"];
type Draft = S["DraftBody"];
const enc = encodeURIComponent;
const NEW = "new";

// A name from the server, shown where it is safe text.
const shown = (s: string) => safeText(s) ?? NAME_NOT_SHOWN;

// The proposals of the cluster, held in this page's memory only: read when the page opens and again on request, and gone with the page.
function useHeld(cluster: string): { body: Body | undefined; read: number; why: ReactNode; again: () => void } {
  const read = useSettled();
  const { failure, view, again: round } = useReads();
  const [held, setHeld] = useState<{ body: Body; read: number }>();
  const [why, setWhy] = useState<ReactNode>();
  const [reads] = useState(newest);
  const [asked, setAsked] = useState(0);
  const drop = useCallback(() => {
    reads.drop();
    setHeld(undefined);
  }, [reads]);
  useEffect(() => discardOn(window, drop), [drop]);
  // The shell hands out a new `failure` on each of its renders, so the read starts on the page, the cluster, the view or a request
  // and never on that: it takes the latest of both when it runs.
  const latest = useRef({ read, failure });
  latest.current = { read, failure };
  useEffect(() => {
    const mine = reads.start();
    setWhy(undefined);
    setHeld(undefined);
    void latest.current.read<Body>(`/clusters/${enc(cluster)}/proposals`, () => reads.live(mine)).then((res) => {
      if (!reads.live(mine) || res === undefined) return;
      if (res.kind === "ok") setHeld({ body: res.data, read: mine });
      else if (res.kind !== "loading" && res.kind !== "discarded") setWhy(latest.current.failure(res));
    });
    return drop;
  }, [reads, drop, cluster, view, round, asked]);
  return { body: held?.body, read: held?.read ?? 0, why, again: useCallback(() => setAsked((n) => n + 1), []) };
}

// One proposal's settings: the parsed fields, or on request the text as served, read-only.
function Settings({ text, cluster, label }: { text: string; cluster: string; label: string }) {
  const parsed = useParsed(text, useClusterContract(cluster), false);
  const [raw, setRaw] = useState(false);
  const fields = parsed?.state === "fields" && !raw;
  return (
    <div>
      {parsed?.state === "reading" && <Status testid="fields-status">Reading the fields.</Status>}
      {parsed?.state === "none" && <p data-testid="no-fields">{parsed.sentence}</p>}
      {fields ? <ConfigFields docs={parsed.docs} label={label} />
        : parsed?.state !== "reading" && <p><label>{label}<br /><textarea readOnly data-testid="proposal-text" value={text} rows={12} cols={100} {...NO_ASSIST} /></label></p>}
      {parsed?.state === "fields" && <p><button type="button" className="outline" onClick={() => setRaw((r) => !r)}>{raw ? "Show parsed fields" : "Show raw text"}</button></p>}
    </div>
  );
}

function LeftOutList({ left, label, ofProposal }: { left: readonly LeftOut[]; label: (machine: string) => string; ofProposal?: boolean }) {
  if (left.length === 0) return null;
  return (
    <ul data-testid={ofProposal === true ? "proposal-left-out" : "left-out"}>
      {left.map((l) => {
        const places = (l.differences ?? []).map((d) => safeWord(`${documentWords(d)}, ${placeWords(d.path)}`));
        return <li key={`${l.machine}${l.with ?? ""}`}><strong>{label(l.machine)}</strong>: {leftOutWords(l, places)}</li>;
      })}
    </ul>
  );
}

type Pick = { proposal: Proposal; name: string };

// `namesRead` and `draftsRead` say whether the machine list and the draft list were read: where one was not, `machines` or `drafts` is empty and the
// form shows counts, or turns the draft choice off, and Accept is off with that reason. It is off too while the drafts are read again
// (`draftsBusy`).
function Form({ cluster, clusterName, body, machines, drafts, namesRead, draftsRead, draftsBusy, readDrafts, again, stale, made, onMade, gone, fresh }: {
  cluster: string; clusterName: string; body: Body; machines: readonly Machine[]; drafts: readonly Draft[]; namesRead: boolean; draftsRead: boolean; draftsBusy: boolean; readDrafts: () => void; again: () => void; stale: () => void;
  made: string | undefined; onMade: (id: string | undefined) => void; gone: () => void; fresh: () => void;
}) {
  const writes = useWrites()!;
  const read = useSettled();
  const [ticked, setTicked] = useState<ReadonlySet<string>>(new Set());
  const [named, setNamed] = useState<Readonly<Record<string, string>>>({});
  const empty = openDrafts(drafts, cluster).filter((d) => d.entries.length === 0);
  const [place, setPlace] = useState<string>();
  // An empty open draft is offered as the place: the only one is chosen, of several the person picks; with none a new one is made.
  // A draft that is no longer among the empty ones is not kept as the choice.
  const kept = place === NEW || empty.some((d) => d.id === place) ? place : undefined;
  const chosen = kept ?? (empty.length === 0 ? NEW : empty.length === 1 ? empty[0]!.id : undefined);
  const [cw, create] = useSend();
  const [aw, accept] = useSend();
  const sent = useRef<unknown>(undefined);

  const shared = sharedAddresses(machines);
  const byId = new Map(machines.map((m) => [m.id, m]));
  const label = (id: string) => (byId.has(id) ? shown(machineText(byId.get(id)!, shared)) : "a machine");
  // The text is read once for its count, not again for each key typed.
  const counts = useMemo(() => new Map(body.proposals.map((p) => [p.name, settingCount(p.document)])), [body]);

  const picked: Pick[] = body.proposals.filter((p) => ticked.has(p.name)).map((p) => ({ proposal: p, name: named[p.name] ?? p.name }));
  const problems = nameProblems(picked.map((p) => ({ proposal: p.proposal.name, name: p.name })));
  const covered = [...new Set(picked.flatMap((p) => p.proposal.covers.map((c) => c.machine)))].map(label).sort();
  const draft = empty.find((d) => d.id === chosen);
  const where = chosen === NEW ? (made === undefined ? `a new draft of ${clusterName}` : `the draft just made for ${clusterName}`) : draft === undefined ? "" : `the empty draft "${shown(draftName(draft) ?? "")}" of ${clusterName}`;
  const firstProblem = [...problems.entries()][0];
  const missing = !namesRead ? NAMES_OFF
    : !draftsRead ? DRAFTS_OFF
    : draftsBusy ? DRAFTS_READING
    : picked.length === 0 ? NOTHING_TICKED
    : picked.length > MAX_ACCEPTED ? `${TOO_MANY} (${picked.length} are ticked)`
    : firstProblem !== undefined ? `the name of ${shown(firstProblem[0])} is not valid or repeats. ${firstProblem[1]}`
    : chosen === undefined ? "choose the draft"
    : undefined;
  const o = aw?.outcome;
  const done = o?.kind === "done";
  const busy = (aw !== undefined && !startsNew(writes, aw)) || (cw !== undefined && !startsNew(writes, cw)) || done;

  // The acceptance into a draft, under the ETag the draft was read or made with. A refusal that says the machines changed reads the
  // proposals again and ticks nothing; any other keeps the ticks.
  const send = (id: string, etag: string, b: S["ProposalAcceptInput"]) => {
    const keep = keepOnDone(id, () => writes.client?.currentEpoch);
    accept({
      method: "POST", path: `/drafts/${enc(id)}/proposal-acceptances`, body: b, ifMatch: etag, resource: `/drafts/${id}`,
      settled: (out, w) => {
        keep(out, w);
        if (out.kind === "refused" && out.problem !== null && codeOf(out.problem) === "stale-input") stale();
      },
    });
  };
  const pending = useRef<S["ProposalAcceptInput"]>(undefined);
  // The new draft is made first, and the acceptance goes into it once it is.
  const created = cw?.outcome?.kind === "done" ? cw.outcome : undefined;
  useEffect(() => {
    if (created === undefined || sent.current === created || pending.current === undefined) return;
    sent.current = created;
    const id = createdId(created.data);
    if (id === undefined || created.etag === undefined) return;
    // A refusal of the acceptance leaves this draft empty: the next press goes into it and makes no second one.
    onMade(id);
    send(id, created.etag, pending.current);
  });
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (missing !== undefined || busy || chosen === undefined) return;
    fresh();
    const b = acceptBody(body.fingerprint, picked);
    pending.current = b;
    // The draft a first press made is read again before it is used, as a chosen one is: it may have been edited or removed since, and
    // reading the proposals again does not clear it. It is used under the ETag of this read, and dropped when it is no longer an open draft with no entry.
    const target = chosen === NEW ? made : chosen;
    if (target === undefined) {
      create({ method: "POST", path: "/drafts", resource: "/changes", body: { cluster, title: draftTitle(clusterName) }, settled: keepOnDone((r) => createdId(r.kind === "done" ? r.data : null), () => writes.client?.currentEpoch) });
      return;
    }
    // An open draft's ETag is the one its own read answers with, and the read says whether it is still an open draft with no entry.
    void read<Draft>(`/drafts/${enc(target)}`).then((r) => {
      if (r?.kind === "loading" || r?.kind === "discarded") return;
      if (r?.kind === "ok" && r.etag !== undefined && r.data.cluster === cluster && r.data.state === "open" && r.data.entries.length === 0) send(target, r.etag, b);
      // The draft was removed, changed or not read since the list: nothing was sent, the choice is dropped and the drafts are read again.
      else {
        setPlace(undefined);
        if (target === made) onMade(undefined);
        gone();
      }
    });
  };
  const toggle = (name: string) => setTicked((was) => {
    const next = new Set(was);
    if (!next.delete(name)) next.add(name);
    return next;
  });

  // The blocks, in the order of the specification: what is common to all machines, to control planes, to workers.
  const proposalPanel = (p: Proposal) => {
    const name = named[p.name] ?? p.name;
    const bad = ticked.has(p.name) ? problems.get(p.name) : undefined;
    const covers = p.covers.map((c) => c.machine);
    return (
      <Panel key={p.name} title={forWhom(p.layer, p.role)} testid="proposal">
        <p>
          <label><input type="checkbox" name="proposal" value={p.name} checked={ticked.has(p.name)} onChange={() => toggle(p.name)} disabled={busy} aria-label={`Accept proposal ${shown(p.name)}`} /> Accept this proposal</label>
        </p>
        <p>
          <label>Fragment name{" "}
            <input name={`name-${p.name}`} value={name} onChange={(e) => setNamed((n) => ({ ...n, [p.name]: e.target.value }))} disabled={busy} aria-invalid={bad !== undefined} {...NO_ASSIST} />
          </label>
          {bad !== undefined && <span role="alert"> {bad}</span>}
        </p>
        <p>{settingsWords(counts.get(p.name) ?? 0)}.</p>
        <p data-testid="shared-note">{SHARED_NOTE}</p>
        <Settings text={p.document} cluster={cluster} label={`Settings of proposal ${shown(p.name)}`} />
        {namesRead ? <>
          <p>Machines it covers:</p>
          <ul data-testid="proposal-covers">{covers.map((m) => <li key={m}><strong>{label(m)}</strong>: {PROJECTED}</li>)}</ul>
        </> : <p data-testid="proposal-covers-count">{coversCount(covers.length, p.leftOut.length)}</p>}
        <p data-testid="projected-note">{PROJECTED_NOTE}</p>
        {p.leftOut.length > 0 && <><p>Left out of this proposal, keeping their own settings:</p><LeftOutList left={p.leftOut} label={label} ofProposal /></>}
      </Panel>
    );
  };
  // A group that offers no proposal keeps its block, with the reason.
  const notOfferedPanel = (g: S["ProposalNotOffered"]) => (
    <Panel key={g.name} title={forWhom(g.layer, g.role)} testid="group-not-offered">
      <p>{whyNotOffered(g.why)}</p>
      <LeftOutList left={g.leftOut} label={label} />
    </Panel>
  );
  const rows = machineRows(body, namesRead ? machines.map((m) => m.id) : undefined);

  if (done) {
    return (
      <Panel title="Accept" testid="proposals-accepted">
        <Result w={aw} done={(data) => <>{ACCEPTED} <Ref to={`/drafts/${enc((data as S["ProposalAcceptUpdate"]).draft)}`}>Open the draft</Ref>.</>} />
      </Panel>
    );
  }
  // A refusal, or a 503 repeated until it was given up (the deadline), which committed nothing.
  const problem = o?.kind === "refused" || o?.kind === "not-done" ? o.problem : null;
  const refused = problem === null ? undefined : refusedWords(codeOf(problem), typeof problem.rule === "string" ? problem.rule : undefined, clusterName);
  return (
    <form onSubmit={submit} aria-label="Accept shared settings">
      {[0, 1, 2, 3].flatMap((rank) => {
        const mine = body.proposals.filter((p) => groupRank(p.layer, p.role) === rank);
        return mine.length > 0 ? mine.map(proposalPanel) : body.notOffered.filter((g) => groupRank(g.layer, g.role) === rank).map(notOfferedPanel);
      })}
      <Stays rows={rows} label={label} />
      <Panel title="Accept" label="Accept" testid="proposals-accept">
        {!draftsRead && (
          <>
            <p data-testid="draft-choice-off">{DRAFTS_UNREAD}</p>
            <p><button type="button" className="outline" onClick={readDrafts}>Read the drafts again</button></p>
          </>
        )}
        {empty.length > 1 && (
          <fieldset>
            <legend>Which draft</legend>
            {empty.map((d) => <p key={d.id}><label><input type="radio" name="draft" value={d.id} checked={chosen === d.id} onChange={() => setPlace(d.id)} disabled={busy} /> The empty draft "{shown(draftName(d) ?? "")}"</label></p>)}
            <p><label><input type="radio" name="draft" value={NEW} checked={chosen === NEW} onChange={() => setPlace(NEW)} disabled={busy} /> A new draft of {clusterName}</label></p>
          </fieldset>
        )}
        {missing === undefined && where !== ""
          ? <p data-testid="accept-sentence">{confirmation({ names: picked.map((p) => p.name), where, machines: covered })}</p>
          : <p>When you tick proposals, this says what accepting them does.</p>}
        <p><Action label="Accept" needs={["warden"]} scope={{ cluster }} submit busy={busy || missing !== undefined} /></p>
        {missing !== undefined && <p data-testid="accept-off">To accept: {missing}.</p>}
        <div data-testid="accept-answer">
          <Result w={cw} done={() => "A new draft was made."} />
          <Result w={aw} done={() => ACCEPTED} />
          {refused !== undefined && <Status role="alert" testid="accept-refused">{refused}</Status>}
        </div>
        <p><button type="button" className="outline" onClick={again} disabled={busy}>Read the proposals again</button></p>
      </Panel>
    </form>
  );
}

export function ProposalsPage({ id }: { id: string }) {
  const cluster = useBody<S["ClusterBody"]>(`/clusters/${enc(id)}`);
  const clusterName = cluster == null ? "this cluster" : shown(cluster.name);
  const [namesAsked, setNamesAsked] = useState(0);
  const [machines] = useList<Machine>("/machines", new URLSearchParams({ cluster: id }).toString(), true, undefined, namesAsked);
  const [listed, setListed] = useState(0);
  const [drafts, , listBusy] = useList<Draft>("/drafts", "", true, undefined, listed);
  // The list's busy flag is set by its effect, so the render that asks for a new read still shows the old list as settled: the read
  // counts as under way from that render on.
  const [readFor, setReadFor] = useState(listed);
  useEffect(() => setReadFor(listed), [listed]);
  const draftsBusy = listBusy || readFor !== listed;
  const noMachines = usePending(machines, "the cluster's machines");
  const noDrafts = usePending(drafts, "the drafts");
  // A read that failed does not hide the proposals: only a read still under way does. A machine list that could not be read leaves
  // the proposals shown with counts, and a draft list that could not leaves only the draft choice off; accepting needs both.
  const settled = (l: { kind: string }) => l.kind !== "loading" && l.kind !== "discarded";
  const namesRead = machines.kind === "ok";
  const draftsRead = drafts.kind === "ok";
  const held = useHeld(id);
  const [note, setNote] = useState<string>();
  // The draft a press made: the page keeps it past a read of the proposals again.
  const [made, setMade] = useState<string>();
  const again = held.again;
  const stale = useCallback(() => {
    setNote(STALE_INPUT);
    again();
  }, [again]);
  const gone = useCallback(() => {
    setNote(DRAFT_GONE);
    setListed((n) => n + 1);
  }, []);
  return (
    <>
      <PageHead heading="Settings your machines share" where={inRules(id, false)} />
      {note !== undefined && <Status role="alert" testid="proposals-stale">{note}</Status>}
      {settled(machines) && settled(drafts) ? (
        held.body === undefined ? (held.why ?? <Status>Reading the proposals. This can take a minute.</Status>) : (
          <>
            {namesRead ? null : (
              <>
                <Status testid="machines-unread">{NAMES_UNREAD}</Status>
                {noMachines}
                <p><button type="button" className="outline" onClick={() => setNamesAsked((n) => n + 1)}>Read the machine names again</button></p>
              </>
            )}
            {draftsRead ? null : noDrafts}
            <p data-testid="proposals-intro">{COMPARED(machines.kind === "ok" ? machines.data.items.length : undefined, clusterName, held.body.proposals.length > 0)}</p>
            {held.body.proposals.length === 0 && <Status testid="proposals-none">{nothingToPropose(held.body.notOffered)}</Status>}
            <Form key={held.read} cluster={id} clusterName={clusterName} body={held.body} machines={machines.kind === "ok" ? machines.data.items : []} drafts={drafts.kind === "ok" ? drafts.data.items : []} namesRead={namesRead} draftsRead={draftsRead} draftsBusy={draftsBusy}
              readDrafts={() => setListed((n) => n + 1)} again={held.again} stale={stale} made={made} onMade={setMade} gone={gone} fresh={() => setNote(undefined)} />          </>
        )
      ) : <>{noMachines}{noDrafts}</>}
      <p><Ref to={`/clusters/${enc(id)}`}>Back to the cluster</Ref></p>
    </>
  );
}

// What stays on each machine (ginsys/bronzeward#1541): read only, one row for each machine, from what the server served. A machine
// that no proposal covers, or that is left out, says why and that all or the rest of its imported configuration stays on it.
function Stays({ rows, label }: { rows: readonly MachineRow[]; label: (machine: string) => string }) {
  if (rows.length === 0) return null;
  return (
    <Panel title={STAYS_TITLE} testid="proposals-stays">
      <table aria-label={STAYS_TITLE}>
        <thead><tr><th scope="col">Machine</th><th scope="col">Shares</th><th scope="col">What stays</th></tr></thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={`${r.machine}${i}`}>
              <th scope="row">{label(r.machine)}</th>
              <td>{r.shares.length > 0 ? r.shares.join(", ") : "none"}</td>
              <td>
                {r.leftOut.map((l, n) => <p key={`${l.machine}${l.with ?? ""}${n}`}>{leftOutWords(l, (l.differences ?? []).map((d) => safeWord(`${documentWords(d)}, ${placeWords(d.path)}`)))}</p>)}
                <p>{stayWords(r)}</p>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </Panel>
  );
}
