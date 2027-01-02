// The publication page (ginsys/bronzeward#342; journeys §5.5; decision T18 of #256, whose publish
// command this follows: cmd/bronzewardctl/publish.go). It reads the draft, sends POST
// /drafts/{id}/publications with the draft's kept ETag (§8.3), follows the publish operation with the
// progress reader (B16) and, once it succeeded, names the release from the operation's result (G4) and
// says that nothing was sent to any machine. The release page shows what each machine needs next (W6).

import { Fragment, type ReactNode, useEffect, useReducer, useRef, useState } from "react";
import type { components } from "./api/v1";
import type { DraftPage } from "./draft-paths.ts";
import { DraftItem, EntryName, forgetETag, isAdoption, isChange, keptETag, keyOf, NO_ETAG, publishScope, showTheirChange, WriteResult } from "./drafts.tsx";
import { startsNew, unsaved, useSend, useWrites } from "./forms.tsx";
import { settledReads, watchView } from "./imports.tsx";
import { Ref, useReads, useSettled } from "./list.tsx";
import { Panel } from "./layout.tsx";
import { eventLine, refusalOf, terminal, watch } from "./progress.ts";
import { Action, useFocusOn } from "./shell.tsx";
import { Status } from "./states.tsx";
import { safeText, safeWord } from "./safe.ts";
import { operationNext, type Pin, pinOf, staleWords, whyRefused, wordsOfCode } from "./problems.tsx";
import { MachineById, useReleaseTitle } from "./titles.tsx";
import { draftBadge, EMPTY_STEP } from "./draft-state.ts";
import { PUBLISH_NOTE, PUBLISH_THIS_DRAFT, revisionWords } from "./words.ts";
import type { Outcome } from "./write.ts";

type S = components["schemas"];
type Draft = S["DraftBody"];
type Operation = S["OperationBody"];
type Source = S["SourceEntry"];
type Adoption = S["AdoptionEntry"];

const enc = encodeURIComponent;

export const SENT_NOTHING = "Nothing has been sent to any machine.";
export const UNSAVED_EDITOR = "Not published: the editor holds unsaved text, which the release would leave out. Save it or switch entries first.";
export const NOT_SHOWN_YET = "Publish waits until the entries are shown again after your change.";
export const CLOSED_DRAFT ="This draft is no longer open, so it takes no publication.";
export const NO_DRAFT ="Not read: the address names no draft. Open the draft and choose Publish.";

// What the publish operation's end says: the release it names, or the text that explains why none is
// named. A failed operation sent nothing to any machine, whatever its code.
// A refusal's machine is named by the page that shows the text, which can read its name.
export type Ended = { release: string } | { text: string; machine?: string; pin?: Pin };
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
  // names a source head says when the change has to be made again in a new draft. A cluster with saved versions says so
  // before its step, which the rule's name does not.
  const moved = code === "stale-input" && o.error !== null && typeof o.error === "object" ? staleWords(o.error as Record<string, unknown>) : undefined;
  const whole = moved ?? (code === "conflict" && rule === "saved-cluster" ? wordsOfCode(code, rule) : undefined);
  const next = whole !== undefined ? ` ${whole.what} ${whole.next}` : operationNext(code === undefined ? undefined : wordsOfCode(code, rule));
  const pin = pinOf(o.error as Record<string, unknown> | null);
  return { text: `The publication ${safeWord(o.state)}${code === undefined ? "" : `: ${code}`}. ${why.facts === "" ? "" : `${why.facts} `}${SENT_NOTHING}${next}`, ...(why.machine !== undefined && { machine: why.machine }), ...(pin !== undefined && { pin }) };
}

// What the accepted answer says: no revision, which a person has no number for (design §6).
export const accepted = (_draft: string, _data: unknown): string => "Publishing this draft.";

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
// The draft is not published, so an adoption or a removal of one is what it does, never what was done (drafts.tsx change).
const changeWord = (e: Source | Adoption) =>
  isAdoption(e) ? (e.revision === null ? "stops following" : "adopts") : e.revision === null ? "removed" : e.head === null ? "new" : "changed";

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

// The release a publication made, as a link: "release <title>" once its title is read, else "the release", never its identifier
// (design §6, which counts a link's hover text: the link is `plain`, with no title attribute).
export function ReleaseName({ id }: { id: string }) {
  const title = useReleaseTitle(id);
  // The link is the same element at the same place whether the title is read or not, so a keyboard user's focus on it survives the answer.
  return <>{title === undefined ? null : "release "}<Ref to={`/releases/${enc(id)}`}>{title ?? "the release"}</Ref></>;
}

// What each of the three pin refusals says, and only what its rule says; `fragment` is the fragment by its name, or says it
// could not be read, and `revision` is the pinned revision in words ("revision 3", or "a revision" while its number is not read).
export const pinSentence = (pin: Pick<Pin, "kind">, profile: string, fragment: string, revision: string): string =>
  pin.kind === "detached" ? `Profile ${profile}, which this draft detaches, pins ${revision} of ${fragment} that the cluster's view does not hold.`
    : pin.kind === "shared" ? `The shared profile ${profile} pins ${revision} of ${fragment} that is neither its shared head nor proposed by this draft.`
      : `Profile ${profile} pins ${revision} of ${fragment}, not the revision the draft leaves.`;

// A profile's pin the publication was refused for, in words: the fragment by its name, which only a detached profile's refusal
// carries, else read from the pinned revision.
export function PinNote({ pin, onSaid }: { pin: Pin; onSaid?: (sentence: string | undefined) => void }) {
  const read = useSettled();
  // Read again with the shell's refresh and after an offline spell; `held` false makes a read with no answer a failed one,
  // which the sentence says in words (the fragment's name could not be read) instead of showing nothing.
  const { again, regained } = useReads();
  const [name, setName] = useState<string | null | undefined>();
  const [number, setNumber] = useState<number | undefined>();
  // The pinned revision is always read, for its number, and for the fragment's name where the refusal carries none.
  useEffect(() => {
    let live = true;
    void read<S["FragmentRevisionBody"]>(`/fragment-revisions/${encodeURIComponent(pin.revision)}`, () => live, () => false).then((r) => {
      if (!live || r === undefined) return;
      setName(r.kind === "ok" ? safeText(r.data.name) ?? null : null);
      setNumber(r.kind === "ok" ? r.data.number : undefined);
    });
    return () => void (live = false);
  }, [read, pin.revision, again, regained]);
  const profile = safeText(pin.profile) ?? "a profile";
  const given = pin.fragment === undefined ? undefined : safeText(pin.fragment) ?? null;
  const shown = pin.fragment === undefined ? name : given;
  const said = shown === undefined ? undefined : pinSentence(pin, profile, shown === null ? "a fragment whose name could not be read" : `the fragment ${shown}`, revisionWords(number));
  // For a caller that announces its line: the sentence arrives after the read.
  useEffect(() => {
    onSaid?.(said);
    return () => onSaid?.(undefined);
  }, [onSaid, said]);
  return said === undefined ? null : <> {said}</>;
}

function Progress({ op, draft, held, onFailed, onPublished, onEnd }: { op: string; draft: string; held: Draft | undefined; onFailed: (op: string) => void; onPublished: () => void; onEnd: (op: string) => void }) {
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
      // An end that could not be read or is not established leaves Publish offered again: a press then does no harm. The server
      // answers it with the operation still queued or running, or with 409 once it ended published (the panel reads the draft again).
      if (r.kind === "failed") return show({ type: "end", text: now.current.failure(r.res) }), onFailed(op), onEnd(op);
      if (!established(r, client.currentEpoch)) return show({ type: "end", text: notEstablished() }), onFailed(op), onEnd(op);
      const e = publishEnd(r.operation);
      // A published draft takes no write: its ETag is forgotten once the operation is known to have succeeded,
      // whether or not its result names the release (the CLI does the same).
      if (r.operation.state === "succeeded") {
        forgetETag(draft);
        onPublished();
      }
      // A publication that definitively failed left the draft open: Publish may send again (the server
      // reuses only a queued or running operation).
      else {
        setRefusedAt(changesRevision(r.operation));
        onFailed(op);
      }
      onEnd(op);
      show({ type: "end", text: "release" in e ? <>Publication succeeded: <ReleaseName id={e.release} /> was published. {SENT_NOTHING}</> : <>{e.text}{e.pin !== undefined && <PinNote pin={e.pin} />}{e.machine !== undefined && <> The machine it names: <MachineById id={e.machine} />.</>}</> });
    });
    return () => abort.abort();
  }, [client, op, draft, onFailed, onPublished, onEnd]);
  return (
    <section aria-label="Progress">
      <h3>Progress of the publication</h3>
      {cleared !== undefined && <Status testid="cleared">{cleared}</Status>}
      <ol aria-live="polite" data-testid="events">{lines.map((l, i) => <li key={i}>{l}</li>)}</ol>
      {end !== undefined && <Status testid="ended">{end}<DraftChanges d={held} revision={refusedAt} /></Status>}
    </section>
  );
}

// The draft page's publish panel (docs/design/console-pages.md §5.10): what publishing does, one press, the progress and the
// end on the release. The draft and its ETag are the page's own (drafts.tsx), so a 412 asks the page to read the draft again.
// `primary` draws Publish as the page's one filled button; a draft holding imports gives that to Adopt. `published` is told
// when the operation succeeded, or when Publish was refused 409 (the draft is no longer open), so the page reads the draft again
// and shows its state while this panel keeps its answer.
export function PublishPanel({ draft, primary, shown, waiting, take, running, seeChange, started, published }: { draft: Draft; primary: boolean; shown: boolean; waiting?: string | undefined; take?: () => boolean; running?: (on: boolean) => void; seeChange: () => void; started: () => void; published: () => void }) {
  const id = draft.id;
  const scope = publishScope(draft);
  const writes = useWrites();
  const epoch = writes?.client?.currentEpoch;
  const [w, send] = useSend();
  const [note, setNote] = useState<string | undefined>();
  const o = w?.outcome;
  const op = o?.kind === "done" ? operationId(o.data) : undefined;
  // Publish is disabled once the write is accepted (publishLocked), so focus falls to the page: it goes to the answer (WCAG 2.4.3).
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(o, answer);
  // The newest refusal's read is the only one shown: a read still pending when the person reads the draft again or publishes
  // again answers a refusal that is no longer the page's, so a later start invalidates it.
  const newest = useRef(0);
  // The draft's state as one plain read answered after a 412 (§8.3): shown under the refusal. It is no re-read of the page, so
  // it keeps no ETag and Publish sends nothing until the person reads the draft again. Its revision is not shown (design §6).
  const [now, setNow] = useState<string>();
  const read = useSettled();
  const showNow = () => {
    const mine = ++newest.current;
    // The read is live only while it is the newest: the shell settles every read before it answers, so a superseded or
    // unmounted page's read must not reach it (it would restore or raise the offline banner).
    void read<Draft>(`/drafts/${enc(id)}`, () => mine === newest.current).then((r) => r?.kind === "ok" && setNow(draftBadge(r.data).word));
  };
  useEffect(() => () => void newest.current++, []);
  const publish = () => {
    // The press publishes what is stored, so text the editor holds unsaved would be left out of the release (as Adopt holds).
    if (unsaved.size > 0) return setNote(UNSAVED_EDITOR);
    const mine = ++newest.current;
    const ifMatch = keptETag(id, epoch);
    setNote(ifMatch === undefined ? NO_ETAG : undefined);
    setNow(undefined);
    // A 412 says the kept ETag is stale: it is forgotten, so Publish sends nothing until the draft is read again.
    // A 409 says the draft is no longer open: the server checks that before If-Match, so a publication that ended after the
    // page read the draft ends here (ginsys/bronzeward#1402). The page reads the draft again and shows its state.
    // The refusal may answer after this press was overtaken or the page left: it then starts no read.
    const settled = (s: Outcome) => {
      if (s.kind !== "refused" || (s.status !== 412 && s.status !== 409)) return;
      forgetETag(id);
      if (mine !== newest.current) return;
      if (s.status === 412) showNow();
      else published();
    };
    if (ifMatch === undefined || take?.() === false) return;
    // A new press forgets what the last one ended as: the server may answer it with the same operation, still running, and
    // the page then holds Publish and Adopt again until that operation is read to its end.
    setFailed(undefined);
    setEnded(undefined);
    // The page keeps this panel from the press on, so a re-read that reports the draft published first cannot unmount it.
    started();
    send({ method: "POST", path: `/drafts/${enc(id)}/publications`, body: {}, ifMatch, resource: `/drafts/${id}`, settled });
  };
  const again = () => {
    newest.current++;
    setNow(undefined);
    setNote(showTheirChange(seeChange));
  };
  const [failed, setFailed] = useState<string | undefined>();
  const empty = draft.entries.length === 0;
  // The panel stays from the press on for its progress, but a draft that is no longer open takes no publication.
  const closed = draft.state !== "open";
  // A write stores its ETag at once and the page shows its entries again a read later: until then Publish would send under
  // an ETag whose entries the person has not seen.
  // `waiting` is the page's reason to hold Publish while Adopt writes under the same ETag.
  const open = writes !== undefined && w !== undefined && !startsNew(writes, w);
  const busy = empty || closed || !shown || waiting !== undefined || publishLocked(open, o, failed);
  // The page holds Adopt from the press until the publication has ended (one ETag, one writer).
  const [ended, setEnded] = useState<string>();
  // An accepted publication that names no operation cannot be followed, so it is never known to have ended: it holds Adopt as it holds Publish.
  const on = open || (o?.kind === "done" && (op === undefined || ended !== op));
  useEffect(() => {
    running?.(on);
    return () => running?.(false);
  }, [on, running]);
  return (
    <Panel title={PUBLISH_THIS_DRAFT}>
      <p data-testid="publish-sentence">{PUBLISH_NOTE} {SENT_NOTHING}</p>
      <p><Action label="Publish" needs={["publisher"]} scope={scope} variant={primary ? "primary" : "secondary"} onClick={publish} busy={busy} />{closed ? <span data-testid="publish-closed"> {CLOSED_DRAFT}</span> : empty ? <span data-testid="publish-empty"> {EMPTY_STEP}</span> : waiting !== undefined ? <span data-testid="publish-waiting"> {waiting}</span> : !shown && <span data-testid="publish-unshown"> {NOT_SHOWN_YET}</span>}</p>
      {note !== undefined && <Status testid="no-etag">{note} <button type="button" onClick={again}>Read the draft again</button></Status>}
      <div ref={answer} tabIndex={-1} data-testid="publish-answer">
        <WriteResult
          w={w}
          done={(data): ReactNode => accepted(id, data)}
          conflict={<Status testid="write-result" role="alert">Not published: someone changed this draft since this page read it.{now !== undefined && ` The draft is now: ${now}.`} <button type="button" onClick={again}>Read the draft again</button></Status>}
        />
        {o?.kind === "done" && typeof o.data === "object" && op === undefined && <Status testid="no-operation">The publication was accepted without naming its operation. Find it in the operations list, kind publish.</Status>}
        {op !== undefined && <Progress key={op} op={op} draft={id} held={draft} onFailed={setFailed} onPublished={published} onEnd={setEnded} />}
      </div>
    </Panel>
  );
}

// /publications/new?draft=<id>: the draft's Publish step, which carries the publish panel. Keyed by the draft so a move to another
// keeps none of the last one's reads or ETag.
const PUBLISH_STEP: DraftPage = { is: "publish" };
export function PublishDraft({ query }: { query: string }) {
  const draft = new URLSearchParams(query).get("draft") ?? "";
  return draft === "" ? <Status testid="no-draft">{NO_DRAFT}</Status> : <DraftItem key={draft} id={draft} page={PUBLISH_STEP} />;
}
