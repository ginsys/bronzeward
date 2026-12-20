// Approval and its revocation on the plan page (ginsys/bronzeward#358; decisions B21, B22 and B26 of
// ginsys/bronzeward#259; journeys §5.6 and the warden role; W7). Before approval the page predicts the
// self-approval reasons its reads can show, in W7's words; the returned approval owns the actual
// reasons. Approval is one press under the sentence that says what it records.

import { type FormEvent, type ReactNode, useEffect, useRef, useState } from "react";
import type { components } from "./api/v1";
import { Result, startsNew, useSend, useWrites } from "./forms.tsx";
import { type Load, type Reads, RuleWord, settledRead, useItem, useReads } from "./list.tsx";
import { useReleaseNames } from "./titles.tsx";
import { Panel } from "./layout.tsx";
import { PageNote } from "./page-note.tsx";
import { Who } from "./principals.tsx";
import { safeText, safeWord } from "./safe.ts";
import { savedTitle } from "./titles.ts";
import { REASON_MAX, reasonProblem } from "./plan.tsx";
import { Action, useFocusOn, useServerRevision } from "./shell.tsx";
import { Status, when } from "./states.tsx";
import { partlyTyped, span, WINDOW_CHANGE, WINDOW_PARTIAL, WINDOW_SEND_AFTER, windowFor, type WindowInput } from "./window.ts";
import { NAME_NOT_READ, PLAN_NOTE_APPROVE, revisionWords } from "./words.ts";

type S = components["schemas"];
type Plan = S["PlanBody"];
type Release = S["ReleaseBody"];
type Draft = S["DraftBody"];
type Approval = S["ApprovalBody"];

const enc = encodeURIComponent;

// W7's fixed tail: what no read can predict.
export const UNPREDICTED = "Import-base authorship and automation you own are not predicted. The approval records the actual reasons. Allowed and marked.";
// W7's approved variant, on the revoke control (B22).
export const REVOKE_LIMIT = "Revoking after the controller commits does not stop an attempt already recorded.";
export const afterApproval = (p: Plan, name: (release: string) => string = () => NAME_NOT_READ) => p.operation === "adopt"
  ? `The controller records the adoption without sending anything; Applied becomes release ${name(p.release)} (adoption) once it does.`
  : "Nothing is sent until a warden starts the apply.";
export const AFTER_START = "Bronzeward checks the plan again and applies it only if every check passes.";
// An apply-config plan bound to a drift record overwrites a configuration no reviewer has seen.
export const overwrites = (p: Plan) => p.operation === "apply-config" && p.driftRecord !== null
  ? "Overwrites the drifted configuration of this machine, which no reviewer has seen. Approving records that you approve overwriting it."
  : undefined;
export const recordedReasons = (a: Approval) => `Recorded self-approval reasons: ${a.selfApproval.reasons.length > 0 ? a.selfApproval.reasons.map(safeWord).join(", ") : "none"}.`;

// A revision a release contains, with what its read answered.
export type Source = { kind: string; revision: string; load: Load<{ author: string; createdAt?: string; name?: string; number?: number }> };
// A revision is named by its number: "fragment network-base revision 2, saved 21 Nov, 14:02". Before it is read, its kind only.
const revisionName = (s: Source) => {
  // An assignment revision has a number and no name: its number is worded on its own.
  const numbered = s.load.kind === "ok" ? revisionWords(s.load.data.number).replace(/^a /, "") : "revision";
  const what = `${safeWord(s.kind)} ${s.load.kind === "ok" && s.load.data.name !== undefined ? safeText(s.load.data.name) ?? "" : ""} ${numbered}`.replace(/ +/g, " ").trim();
  return s.load.kind === "ok" && s.load.data.createdAt !== undefined ? savedTitle(what, s.load.data.createdAt) : what;
};

// The prediction by these reads: one clause per reason, in W7's wording, and a line for each read in
// flight or failed. A reason whose read has not answered is not claimed either way, so the approver
// is never shown as clear of self-approval.
export function predict(p: Plan, me: Load<{ principal: string | null }>, release: Load<Release>, draft: Load<Draft> | undefined, sources: readonly Source[]): string[] {
  const yet: string[] = [], failed: string[] = [];
  const note = (l: Load<unknown>, what: string) => {
    if (l.kind === "loading") yet.push(what);
    else if (l.kind !== "ok") failed.push(what);
  };
  note(me, "your identity");
  note(release, "the release");
  if (release.kind === "ok" && draft !== undefined) note(draft, "the release's draft");
  for (const s of sources) note(s.load, revisionName(s));
  const clauses: string[] = [];
  const who = me.kind === "ok" ? me.data.principal : null;
  if (who !== null) {
    const created = p.createdBy.principal === who;
    if (release.kind !== "ok") clauses.push(created ? "you created this plan" : "you did not create this plan");
    else {
      const published = release.data.publishedBy.principal === who;
      clauses.push(created
        ? published ? "you created this plan and published this release" : "you created this plan but did not publish this release"
        : published ? "you did not create this plan but published this release" : "you did not create this plan or publish this release");
      const mine = sources.filter((s) => s.load.kind === "ok" && s.load.data.author === who);
      const named = (l: readonly Source[]) => l.map(revisionName).join(", ");
      if (mine.length > 0 && draft?.kind === "ok") {
        const introduced = new Set(draft.data.entries.map((e) => e.revision));
        const change = mine.filter((s) => introduced.has(s.revision)), reused = mine.filter((s) => !introduced.has(s.revision));
        if (change.length > 0) clauses.push(`you authored ${named(change)}, which this release's draft introduced`);
        if (reused.length > 0) clauses.push(`you authored ${named(reused)}, which this release reuses`);
      } else if (mine.length > 0) clauses.push(`you authored ${named(mine)} in it`);
      else if (sources.every((s) => s.load.kind === "ok")) clauses.push("you authored no fragment, profile or assignment revision in it");
    }
  }
  const lines = [clauses.length > 0 ? `Self-approval, predicted: ${clauses.join(", and ")}.` : "Self-approval is not predicted."];
  if (yet.length > 0) lines.push(`Not predicted yet: ${yet.join(", ")} ${yet.length > 1 ? "are" : "is"} being read.`);
  if (failed.length > 0) lines.push(`Not predicted, since this read failed: ${failed.join(", ")}.`);
  lines.push(UNPREDICTED);
  return lines;
}

// Reads each path, keyed by the paths together; each answer settles its own entry.
function useAll<T>(paths: readonly string[]): ReadonlyMap<string, Load<T>> {
  const { client, settle, undropped, again, view } = useReads();
  const [got, setGot] = useState<ReadonlyMap<string, Load<T>>>(new Map());
  const has = useRef(new Set<string>());
  const key = paths.join("\n");
  useEffect(() => {
    const ok = undropped();
    let live = true;
    for (const path of key === "" ? [] : key.split("\n")) {
      const put = (r: Load<T>) => {
        if (r.kind === "ok") has.current.add(path);
        else has.current.delete(path);
        setGot((m) => new Map(m).set(path, r));
      };
      void client.read<T>(path).then((res) => settle(res, put, () => live && ok(), () => has.current.has(path)));
    }
    return () => void (live = false);
  }, [client, settle, undropped, again, view, key]);
  return new Map(paths.map((p) => [p, got.get(p) ?? { kind: "loading" }]));
}

function Prediction({ p }: { p: Plan }) {
  const me = useItem<{ principal: string | null }>("/identity");
  const release = useItem<Release>(`/releases/${enc(p.release)}`);
  const rel = release.kind === "ok" ? release.data : undefined;
  const revs = (rel?.sources ?? []).flatMap((s) => (s.revision === null ? [] : [{ kind: s.kind, revision: s.revision }]));
  const path = (r: { kind: string; revision: string }) => `/${r.kind}-revisions/${enc(r.revision)}`;
  const draftPath = rel === undefined ? undefined : `/drafts/${enc(rel.draft)}`;
  const all = useAll<unknown>([...(draftPath === undefined ? [] : [draftPath]), ...revs.map(path)]);
  const sources = revs.map((r) => ({ ...r, load: all.get(path(r)) as Source["load"] }));
  const lines = predict(p, me, release, draftPath === undefined ? undefined : (all.get(draftPath) as Load<Draft>), sources);
  return <Status testid="self-approval">{lines.map((l, i) => <span key={i}>{i > 0 && " "}{l}</span>)}</Status>;
}

// [Approve] (B21): the prediction, a sentence on what pressing Approve records, then one press; the
// page is the confirmation. The submit checks nothing, so a role the page disables still reaches the
// server, whose refusal is authoritative. Once the plan is no longer proposed, only the result of the
// approval that ended it stays shown. `reread` reads the plan again.
export function ApproveControl({ p, reread }: { p: Plan; reread: () => void }) {
  const writes = useWrites()!;
  const [w, send] = useSend();
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  const releaseName = useReleaseNames(p.release);
  const done = w?.outcome?.kind === "done";
  useEffect(() => {
    if (done) reread();
  }, [done, reread]);
  const recorded = (data: unknown) => {
    const a = data as Approval;
    return <>Approved. {recordedReasons(a)} {afterApproval(p, releaseName)}</>;
  };
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!done) send({ method: "POST", path: `/plans/${enc(p.id)}/approvals`, body: {}, resource: `/plans/${enc(p.id)}` });
  };
  const over = overwrites(p);
  const busy = (w !== undefined && !startsNew(writes, w)) || done;
  const form = (
    <Panel title="Approval">
      <PageNote parts={[PLAN_NOTE_APPROVE]} />
      <Prediction p={p} />
      {over !== undefined && <Status testid="unseen-overwrite">{over}</Status>}
      <form onSubmit={submit} aria-label="Approve plan">
        <p>Pressing Approve records your approval of this plan. {afterApproval(p, releaseName)} Approval is for a human sign-in only.</p>
        <p><Action label="Approve" needs={["warden"]} scope={{ cluster: p.cluster }} submit busy={busy} /></p>
      </form>
    </Panel>
  );
  // An approved plan whose approval is from an earlier epoch authorizes nothing, and the page offers a new approval.
  const shown = p.state === "proposed" ? form
    : p.state === "approved" && p.approval !== null ? <EarlierEpoch approval={p.approval}>{(earlier) => (earlier ? form : null)}</EarlierEpoch>
    : null;
  // The answer keeps one place in the tree, so the reread that replaces the form leaves it mounted. The
  // Approve button is disabled once the write is accepted, which drops focus; the answer takes it.
  return <>{shown}<div ref={answer} tabIndex={-1} data-testid="approval-answer"><Result w={w} done={recorded} /></div></>;
}

// [Start apply] (ginsys/bronzeward#1487): warden or admin, for a plan a person approved that waits for its start.
// One press under the sentence that says what it does; the answer keeps one place in the tree, as ApproveControl's.
export function StartControl({ p, reread }: { p: Plan; reread: () => void }) {
  const writes = useWrites()!;
  const revision = useServerRevision();
  const [w, send] = useSend();
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  const [note, setNote] = useState<string | undefined>();
  const done = w?.outcome?.kind === "done";
  useEffect(() => {
    if (done) reread();
  }, [done, reread]);
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = e.currentTarget;
    const data = new FormData(form);
    const input: WindowInput = partlyTyped(form.elements.namedItem("from"), form.elements.namedItem("until"))
      ? { kind: "problem", text: WINDOW_PARTIAL }
      : windowFor(String(data.get("from") ?? ""), String(data.get("until") ?? ""), revision);
    setNote(input.kind === "problem" ? input.text : undefined);
    if (input.kind !== "problem" && !done) {
      send({ method: "POST", path: `/plans/${enc(p.id)}/apply-starts`, body: input.kind === "window" ? { window: input.window } : {}, resource: `/plans/${enc(p.id)}` });
    }
  };
  const busy = (w !== undefined && !startsNew(writes, w)) || done;
  const recorded = (data: unknown) => {
    const s = data as S["ApplyStartBody"];
    return <>Apply started. {s.window == null ? "" : `Bronzeward commits the plan only ${span(s.window)}. ${WINDOW_SEND_AFTER} `}{AFTER_START}</>;
  };
  return <>
    {p.awaitsApplyStart && (
      <Panel title="Apply">
        <form onSubmit={submit} aria-label="Start apply">
          <p>This plan is approved. Pressing Start apply tells Bronzeward to apply it now. {AFTER_START}</p>
          <p>Leave both empty to apply now. To have Bronzeward commit it only inside a window, give a start and an end in your time zone; the end must be in the future and no later than this plan's expiry, {when(p.expiresAt)}. The window bounds when Bronzeward commits the plan: {WINDOW_SEND_AFTER} {WINDOW_CHANGE}</p>
          <p>
            <label>Apply from <input type="datetime-local" name="from" disabled={busy} /></label>{" "}
            <label>until <input type="datetime-local" name="until" disabled={busy} /></label>
          </p>
          <p><Action label="Start apply" needs={["warden"]} scope={{ cluster: p.cluster }} submit busy={busy} /></p>
          {note !== undefined && <p role="alert" data-testid="start-window-input">{note}</p>}
        </form>
      </Panel>
    )}
    <div ref={answer} tabIndex={-1} data-testid="start-answer"><Result w={w} done={recorded} /></div>
  </>;
}

// Whether an approval was recorded in an epoch before the current one; false until both reads answer.
function EarlierEpoch({ approval, children }: { approval: string; children: (earlier: boolean) => ReactNode }) {
  const a = useItem<Approval>(`/approvals/${enc(approval)}`);
  const me = useItem<{ epoch: string }>("/identity");
  return <>{children(a.kind === "ok" && me.kind === "ok" && a.data.epoch !== me.data.epoch)}</>;
}

// [Revoke approval] (B22): warden or admin, for an approved or committed plan's approval.
export function RevokeControl({ p, reread }: { p: Plan; reread: () => void }) {
  const writes = useWrites()!;
  const [note, setNote] = useState<string | undefined>();
  const [w, send] = useSend();
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  const done = w?.outcome?.kind === "done";
  useEffect(() => {
    if (done) reread();
  }, [done, reread]);
  const recorded = (data: unknown) => {
    const r = data as S["ApprovalRevocationBody"];
    return <>Revocation of the approval recorded by <Who id={r.revokedBy} /> ({safeWord(r.role)}). {REVOKE_LIMIT} The plan's state above is read again.</>;
  };
  const approval = p.approval;
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (approval === null) return;
    const reason = String(new FormData(e.currentTarget).get("reason") ?? "");
    const bad = reasonProblem(reason);
    setNote(bad);
    if (bad === undefined && !done) send({ method: "POST", path: `/approvals/${enc(approval)}/revocations`, body: { reason }, resource: `/plans/${enc(p.id)}` });
  };
  const busy = (w !== undefined && !startsNew(writes, w)) || done;
  const form = (
    <Panel title="Revoke approval" label="Revocation">
      <form onSubmit={submit} aria-label="Revoke approval">
        <p><label>Reason (at most {REASON_MAX} bytes) <input name="reason" autoComplete="off" disabled={busy} /></label></p>
        <p><Action label="Revoke approval" variant="destructive" needs={["warden"]} scope={{ cluster: p.cluster }} submit busy={busy} /> <span data-testid="revoke-limit">{REVOKE_LIMIT}</span></p>
        {note !== undefined && <p role="alert" data-testid="revoke-input">{note}</p>}
      </form>
    </Panel>
  );
  // The answer keeps one place in the tree, so the reread that ends the approved state does not unmount it.
  return <>{approval !== null && (p.state === "approved" || p.state === "committed") ? form : null}<div ref={answer} tabIndex={-1} data-testid="revoke-answer"><Result w={w} done={recorded} /></div></>;
}

// The recorded approval's own line: the standing rule that approved, where one did (client
// contracts §3.2), its reasons, and the unseen overwrite it approved. A server before API revision
// 24 sends no `rule`.
export const ApprovalRecord = ({ p }: { p: Plan }): ReactNode => (p.approval === null ? null : <Recorded id={p.approval} />);
function Recorded({ id }: { id: string }) {
  const a = useItem<Approval>(`/approvals/${enc(id)}`);
  if (a.kind !== "ok") return null;
  return <Status testid="approval-record">{a.data.rule && <ApprovedByRule rule={a.data.rule} />}{recordedReasons(a.data)}{a.data.unseenOverwrite && " It approved overwriting the drifted configuration, which no reviewer has seen."}</Status>;
}
export const ApprovedByRule = ({ rule }: { rule: NonNullable<Approval["rule"]> }) => <>Approved by <RuleWord id={rule.id} />, written by <Who id={rule.author} />. </>;

type Revocation = { reason?: string; principal?: string };

// The timeline entry of one approval's revocation: reads the pages newest first, on through each
// `next`, and stops at the entry or at the end of the timeline. Each page is settled through the shell.
// The answer is the entry's own members, or undefined inside an ok answer when the timeline holds none.
export async function findRevocation(reads: Pick<Reads, "client" | "settle" | "undropped">, machine: string, approval: string, live: () => boolean): Promise<Load<Revocation | undefined> | undefined> {
  const path = `/machines/${enc(machine)}/timeline`;
  for (let cursor: string | undefined; ; ) {
    const q = new URLSearchParams({ order: "newest", ...(cursor === undefined ? {} : { cursor }) });
    const page = await settledRead<{ items: S["TimelineEntry"][]; next?: string }>(reads, `${path}?${q}`, live);
    if (page === undefined || page.kind !== "ok") return page;
    const hit = page.data.items.find((x) => x.kind === "approval-revocation" && (x.entry as { approval?: string }).approval === approval);
    if (hit !== undefined || page.data.next === undefined) return { kind: "ok", data: hit?.entry as Revocation | undefined };
    cursor = page.data.next;
  }
}

// A revoked plan's reason: the plan carries none, so the machine's timeline entry for the revocation
// is read, page after page until it is found. Where the timeline holds none, the line says so.
export const RevocationReason = ({ p }: { p: Plan }): ReactNode => (p.approval === null ? null : <Reason machine={p.machine} approval={p.approval} />);
function Reason({ machine, approval }: { machine: string; approval: string }) {
  const { client, settle, undropped, again, view } = useReads();
  const [e, setE] = useState<Load<Revocation | undefined>>({ kind: "loading" });
  useEffect(() => {
    let live = true;
    void findRevocation({ client, settle, undropped }, machine, approval, () => live).then((r) => {
      if (live && r !== undefined) setE(r);
    });
    return () => void (live = false);
  }, [client, settle, undropped, again, view, machine, approval]);
  if (e.kind !== "ok") return null;
  const r = e.data;
  return <Status testid="revocation-reason">{r?.reason === undefined ? "The machine's timeline holds no reason for this revocation." : <RevokedBy principal={r.principal} reason={r.reason} />}</Status>;
}
export const RevokedBy = ({ principal, reason }: { principal: string | undefined; reason: string }) => <>Revoked by <Who id={principal} none="a warden" />{`: ${safeWord(reason)}`}</>;
