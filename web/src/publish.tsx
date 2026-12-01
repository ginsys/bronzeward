// The publication page (ginsys/bronzeward#342; journeys §5.5; decision T18 of #256, whose publish
// command this follows: cmd/bronzewardctl/publish.go). It reads the draft, sends POST
// /drafts/{id}/publications with the draft's kept ETag (§8.3), follows the publish operation with the
// progress reader (B16) and, once it succeeded, names the release from the operation's result (G4) and
// says that nothing was sent to any machine. The release page shows what each machine needs next (W6).

import { Fragment, type ReactNode, useEffect, useReducer, useRef, useState } from "react";
import type { components } from "./api/v1";
import { EntryName, forgetETag, isAdoption, isChange, keepETag, keptETag, keyOf, lastGood, NO_ETAG, WriteResult } from "./drafts.tsx";
import { startsNew, useSend, useWrites } from "./forms.tsx";
import { settledReads, watchView } from "./imports.tsx";
import { Ref, short, useItem, usePending, useReads, useSettled } from "./list.tsx";
import { PageNote } from "./page-note.tsx";
import { eventLine, refusalOf, terminal, watch } from "./progress.ts";
import { Action, useFocusOn } from "./shell.tsx";
import { Status } from "./states.tsx";
import { safeWord } from "./safe.ts";
import { operationNext, staleWords, whyRefused, wordsOfCode } from "./problems.tsx";
import { DraftHead, MachineById, Named } from "./titles.tsx";
import { PUBLISH_NOTE } from "./words.ts";
import type { Outcome } from "./write.ts";

type S = components["schemas"];
type Draft = S["DraftBody"];
type Operation = S["OperationBody"];
type Source = S["SourceEntry"];
type Adoption = S["AdoptionEntry"];

const enc = encodeURIComponent;

export const SENT_NOTHING = "Nothing has been sent to any machine.";
export const NOT_OPEN = (state: string) => `This draft is ${state}, not open: it cannot be published.`;
export const NO_DRAFT = "Not read: the address names no draft. Open the draft and choose Publish.";

// What the publish operation's end says: the release it names, or the text that explains why none is
// named. A failed operation sent nothing to any machine, whatever its code.
// A refusal's machine is named by the page that shows the text, which can read its name.
export type Ended = { release: string } | { text: string; machine?: string };
export function publishEnd(o: Operation): Ended {
  if (o.state === "succeeded") {
    const r = o.result as S["PublishResult"] | null;
    if (r === null || typeof r.release !== "string" || r.release === "") return { text: `The publication succeeded without naming its release.` };
    return { release: r.release };
  }
  const { code, rule } = refusalOf({ problem: o.error });
  const why = whyRefused(o.error as Record<string, unknown> | null);
  // The table row's next step (§8.2, Failed operations), where this text can carry it. A stale input that names a shared head
  // (an adoption another publication moved) says which head moved and what to do (persistence and API §3.1.1); one that
  // names a source head says when the change has to be made again in a new draft.
  const moved = code === "stale-input" && o.error !== null && typeof o.error === "object" ? staleWords(o.error as Record<string, unknown>) : undefined;
  const next = moved !== undefined ? ` ${moved.what} ${moved.next}` : operationNext(code === undefined ? undefined : wordsOfCode(code, rule));
  return { text: `The publication ${safeWord(o.state)}${code === undefined ? "" : `: ${code}`}. ${why.facts === "" ? "" : `${why.facts} `}${SENT_NOTHING}${next}`, ...(why.machine !== undefined && { machine: why.machine }) };
}

// What the accepted answer says: the draft's revision and the operation, each only when the answer names it.
export function accepted(draft: string, data: unknown): string {
  const o = typeof data === "object" && data !== null ? (data as Partial<Operation>) : {};
  const rev = o.subject?.draftRevision;
  return `Publishing this draft at revision ${rev ?? "?"}.`;
}

// The id of the operation a publication's answer names, when it can be read and names one.
export const operationId = (data: unknown): string | undefined => {
  const id = typeof data === "object" && data !== null ? (data as { id?: unknown }).id : undefined;
  return typeof id === "string" && id !== "" ? id : undefined;
};

// An operation read under another epoch than the client's now decides nothing (§8.5, §8.6 item 2):
// the installation was restored or entered recovery mode after it, so the state is not established.
export const notEstablished = () =>
  `The publication ended when it was read, but the installation was restored or entered recovery mode after that, so its outcome is not established. Read the operation again.`;

// Whether a watched operation's end decides anything: it is terminal and was read under the client's epoch.
export const established = (r: { operation: Operation; epoch: string | undefined }, epoch: string | undefined) =>
  terminal(r.operation.state) && r.epoch !== undefined && r.epoch === epoch;

// Whether Publish stays locked. A write still open (in flight, or unknown with its notice not yet dismissed)
// locks it. An accepted one keeps it locked until its operation is known to have failed, because only then
// has the draft stayed open. A dismissed unknown outcome locks nothing: the write is no longer open.
export function publishLocked(open: boolean, o: Outcome | undefined, failed: string | undefined): boolean {
  if (open) return true;
  if (o?.kind !== "done") return false;
  const op = operationId(o.data);
  return op === undefined || failed !== op;
}

const MAX_CHANGES = 10;

// The revision of the draft a failed publication was made from, only where its refusal is the one that names no fragment:
// the rule `invalid`, Talos's validation of the whole configuration. A deadlock, a busy scope, a stale input or a recovery
// mode is no reason to look at the draft's fragments, and a refusal of one fragment already names it.
export function changesRevision(o: Operation): number | undefined {
  const rule = (o.error as Record<string, unknown> | null)?.["rule"];
  return rule === "invalid" ? o.subject?.draftRevision : undefined;
}
const changeWord = (e: Source | Adoption) =>
  isAdoption(e) ? (e.revision === null ? "no longer followed" : "adopted") : e.revision === null ? "removed" : e.head === null ? "new" : "changed";

// After a publication refused with the rule invalid (`changesRevision`): what the draft this page holds changes, because a
// refusal of the machine's whole configuration names no fragment and the cause may be one the draft changed. The draft must be the one the refused
// publication was made from (its revision); a draft saved since says it cannot be listed.
export function DraftChanges({ d, revision }: { d: Draft | undefined; revision: number | undefined }) {
  if (d === undefined || revision === undefined) return null;
  const sources = d.entries.filter(isChange);
  if (sources.length === 0) return null;
  if (d.revision !== revision) return <> This draft has changed since this publication was refused, so the changes it made are not listed.</>;
  const more = sources.length - MAX_CHANGES;
  return (
    <>
      {" "}This draft changes: {sources.slice(0, MAX_CHANGES).map((e, i) => <Fragment key={keyOf(e)}>{i > 0 && ", "}<EntryName e={e} /> ({changeWord(e)})</Fragment>)}
      {more > 0 && ` and ${more} more`}. The conflict may also be with a fragment this draft does not change, one selected for the machine.
    </>
  );
}

function Progress({ op, draft, held, onFailed }: { op: string; draft: string; held: Draft | undefined; onFailed: (op: string) => void }) {
  const client = useWrites()?.client;
  const reads = useReads();
  const now = useRef(reads);
  now.current = reads;
  // The revision to list the draft's changes for, once the publication is known to have failed with the rule invalid.
  const [refusedAt, setRefusedAt] = useState<number | undefined>();
  const [{ lines, cleared, end }, show] = useReducer(watchView, { lines: [] });
  useEffect(() => {
    if (client === undefined) return;
    const abort = new AbortController();
    show({ type: "start" });
    const reading = settledReads(client, { settle: now.current.settle, undropped: now.current.undropped }, () => !abort.signal.aborted);
    void watch(reading, op, {
      show: (e) => show({ type: "show", line: eventLine(e) }),
      clear: (why) => show({ type: "clear", why }),
      signal: abort.signal,
    }).then((r) => {
      if (r.kind === "stopped" || abort.signal.aborted) return;
      if (r.kind === "failed") return show({ type: "end", text: now.current.failure(r.res) });
      if (!established(r, client.currentEpoch)) return show({ type: "end", text: notEstablished() });
      const e = publishEnd(r.operation);
      // A published draft takes no write: its ETag is forgotten once the operation is known to have succeeded,
      // whether or not its result names the release (the CLI does the same).
      if (r.operation.state === "succeeded") forgetETag(draft);
      // A publication that definitively failed left the draft open: Publish may send again (the server
      // reuses only a queued or running operation).
      else {
        setRefusedAt(changesRevision(r.operation));
        onFailed(op);
      }
      show({ type: "end", text: "release" in e ? <>Publication succeeded: release <Named id={e.release} /> was published. {SENT_NOTHING}</> : <>{e.text}{e.machine !== undefined && <> The machine it names: <MachineById id={e.machine} />.</>}</> });
    });
    return () => abort.abort();
  }, [client, op, draft, onFailed]);
  return (
    <section aria-label="Progress">
      <h3>Progress of operation <Named id={op} /></h3>
      {cleared !== undefined && <Status testid="cleared">{cleared}</Status>}
      <ol aria-live="polite" data-testid="events">{lines.map((l, i) => <li key={i}>{l}</li>)}</ol>
      {end !== undefined && <Status testid="ended">{end}<DraftChanges d={held} revision={refusedAt} /></Status>}
    </section>
  );
}

function Publish({ id }: { id: string }) {
  const writes = useWrites();
  const epoch = writes?.client?.currentEpoch;
  const [n, reread] = useState(0);
  const item = useItem<Draft>(`/drafts/${enc(id)}`, undefined, n);
  // Whether the next read's ETag is kept: the first, and one the operator asked for after a refusal.
  const keep = useRef(true);
  useEffect(() => {
    if (item.kind !== "ok" || !keep.current) return;
    keep.current = false;
    if (item.etag !== undefined && item.data.state === "open") keepETag(id, item.etag, epoch);
  }, [item, id, epoch]);
  const pending = usePending(item, "the draft");
  const last = useRef<{ id: string; data: Draft }>(undefined);
  last.current = lastGood(last.current, id, item);
  const d = last.current?.data;
  const [w, send] = useSend();
  const [note, setNote] = useState<string | undefined>();
  const o = w?.outcome;
  const op = o?.kind === "done" ? operationId(o.data) : undefined;
  // Publish is disabled once the write is accepted (publishLocked), so focus falls to the page: it goes to the answer (WCAG 2.4.3).
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(o, answer);
  // The newest refusal's read is the only one shown: a read still pending when the person reads the draft again or
  // publishes again answers a refusal that is no longer the page's, so a later start invalidates it.
  const newest = useRef(0);
  const readAgain = () => {
    keep.current = true;
    newest.current++;
    setNote(undefined);
    setNow(undefined);
    reread((x) => x + 1);
  };
  // The draft as one plain read answered after a 412 (§8.3): shown under the refusal. It is no re-read of the page
  // (`keep` stays false), so it keeps no ETag and Publish sends nothing until the person reads the draft again.
  const [now, setNow] = useState<{ revision: number; state: string }>();
  const read = useSettled();
  const showNow = () => {
    const mine = ++newest.current;
    // The read is live only while it is the newest: the shell settles every read before it answers, so a superseded or
    // unmounted page's read must not reach it (it would restore or raise the offline banner).
    void read<Draft>(`/drafts/${enc(id)}`, () => mine === newest.current).then((r) => r?.kind === "ok" && setNow({ revision: r.data.revision, state: r.data.state }));
  };
  useEffect(() => () => void newest.current++, []);
  const publish = () => {
    const mine = ++newest.current;
    const ifMatch = keptETag(id, epoch);
    setNote(ifMatch === undefined ? NO_ETAG : undefined);
    setNow(undefined);
    // A 412 says the kept ETag is stale: it is forgotten, so Publish sends nothing until the draft is read again.
    // The refusal may answer after this press was overtaken or the page left: it then starts no read.
    const settled = (s: Outcome) => {
      if (s.kind !== "refused" || s.status !== 412) return;
      forgetETag(id);
      if (mine === newest.current) showNow();
    };
    if (ifMatch !== undefined) send({ method: "POST", path: `/drafts/${enc(id)}/publications`, body: {}, ifMatch, resource: `/drafts/${id}`, settled });
  };
  const [failed, setFailed] = useState<string | undefined>();
  const busy = publishLocked(writes !== undefined && w !== undefined && !startsNew(writes, w), o, failed);
  return (
    <>
      <DraftHead id={id} d={d} lead="Publish draft" />
      {d !== undefined && d.state === "open" && <PageNote parts={[PUBLISH_NOTE, SENT_NOTHING]} />}
      {pending}
      {d !== undefined && d.state !== "open" && <Status testid="not-open">{NOT_OPEN(safeWord(d.state))}</Status>}
      {d !== undefined && d.state === "open" && <p><Action label="Publish" needs={["publisher"]} onClick={publish} busy={busy} /></p>}
      {note !== undefined && <Status testid="no-etag">{note} <button type="button" onClick={readAgain}>Read the draft again</button></Status>}
      <div ref={answer} tabIndex={-1} data-testid="publish-answer">
        <WriteResult
          w={w}
          done={(data): ReactNode => accepted(id, data)}
          conflict={<Status testid="write-result" role="alert">Not published: someone changed this draft since this page read it.{now !== undefined && ` The draft is now at revision ${now.revision}, state ${safeWord(now.state)}.`} <button type="button" onClick={readAgain}>Read the draft again</button></Status>}
        />
        {o?.kind === "done" && typeof o.data === "object" && op === undefined && <Status testid="no-operation">The publication was accepted without naming its operation. Find it in the operations list, kind publish.</Status>}
        {op !== undefined && <Progress key={op} op={op} draft={id} held={d} onFailed={setFailed} />}
      </div>
      <p><Ref to={`/drafts/${id}`} id={id}>Back to the draft</Ref></p>
    </>
  );
}

// /publications/new?draft=<id>: one page per draft, keyed by it so a move to another draft keeps none
// of the last one's reads or ETag (as the draft page does).
export function PublishDraft({ query }: { query: string }) {
  const draft = new URLSearchParams(query).get("draft") ?? "";
  return draft === "" ? <Status testid="no-draft">{NO_DRAFT}</Status> : <Publish key={draft} id={draft} />;
}
