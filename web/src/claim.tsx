// The protected import review and the claim's actions (W5, ginsys/bronzeward#341; client contracts
// §11.3 and §11.4): the review fetched on demand and held in this page's memory only, and Continue,
// Take over and Abandon as writes on the ingestion, and the marks (marks.tsx) sent from the review.

import { type ReactNode, type RefObject, useCallback, useEffect, useRef, useState } from "react";
import type { components } from "./api/v1";
import { ConfigFields } from "./config-fields.tsx";
import { NO_ASSIST, startsNew, useSend, useWrites, Result } from "./forms.tsx";
import { Panel } from "./layout.tsx";
import { type Load, Ref, useReads, useSettled } from "./list.tsx";
import { markSent, MarksPanel, markSpec } from "./marks.tsx";
import { useParsedDocument } from "./parsed-document.ts";
import { importPath } from "./router.ts";
import { Action, useFocusOn, useSignInHeld } from "./shell.tsx";
import { Status, when } from "./states.tsx";
import { importedConfiguration } from "./titles.ts";
import { useBody, useMachineText } from "./titles.tsx";
import type { Outcome, Write, WriteSpec } from "./write.ts";
import { CA_KEY_WORKER_NOTE } from "./words.ts";

type Ingestion = components["schemas"]["IngestionBody"];
type Verb = "continue" | "takeover" | "abandon";
const enc = encodeURIComponent;

// What an ingestion's claim lets the operator do now: the server's refusal stays authoritative, so
// this only keeps a button from offering what its state never allows (compilation §3.6, journeys §8).
// A takeover waits for the lease to lapse and is encrypted staging only (the CLI's import status).
export function offers(b: Pick<Ingestion, "state" | "mode" | "leaseUntil" | "expiresAt">, now: number): { review: boolean; verbs: Verb[] } {
  // A paused claim whose review time passed offers no review: the server may already have abandoned it.
  if (b.state === "paused") return { review: now <= Date.parse(b.expiresAt), verbs: ["continue", "abandon"] };
  if (b.state !== "held" && b.state !== "resumed") return { review: false, verbs: [] };
  const lapsed = now > Date.parse(b.leaseUntil);
  return { review: false, verbs: lapsed && b.mode !== "transient" ? ["takeover", "abandon"] : ["abandon"] };
}

// The write of one action: no body, the ingestion as the resource to read when its outcome is unknown.
export function claimSpec(id: string, verb: Verb): WriteSpec {
  const route = { continue: "continuations", takeover: "takeovers", abandon: "abandonments" }[verb];
  return { method: "POST", path: `/ingestions/${enc(id)}/${route}`, resource: `/ingestions/${enc(id)}`, body: {} };
}

const LABEL: Record<Verb, string> = { continue: "Continue import", takeover: "Take over import", abandon: "Abandon import" };
const WHAT: Record<Verb, (d: { operation?: string }) => ReactNode> = {
  continue: () => "The import continues.",
  takeover: () => "The import was taken over and resumes.",
  abandon: () => "The import was abandoned. Its staged input is discarded.",
};

const ORDER: Verb[] = ["continue", "takeover", "abandon"];

// The verbs the section shows: those offered now, and those this page sent. The read that follows an
// action moves the claim on and drops its verb from the offered ones, and the outcome of what was sent
// must stay on the page after that, also when no verb is left (Abandon).
export const shownVerbs = (offered: Verb[], sent: Verb[]): Verb[] => ORDER.filter((v) => offered.includes(v) || sent.includes(v));

// When an action's answer sends the page to read the ingestion again: its success, and a 409, which
// says the claim moved on under another operator (Continue after another Continue or an Abandon). A
// 409 is read for and never sent again.
export const rereads = (o: Outcome | undefined): boolean => o?.kind === "done" || (o?.kind === "refused" && o.status === 409);

// One read per write that ended so. `last` is the write already read for; the write to read for next
// is returned. This sends nothing.
export function rereadOnce(w: Write | undefined, last: Write | undefined, again: () => void): Write | undefined {
  if (w === undefined || w === last || !rereads(w.outcome)) return last;
  again();
  return w;
}

// An action's button, when its verb is offered, and its outcome line, as long as the page shows it.
export function ClaimView({ verb, cluster, offered, w, send }: { verb: Verb; cluster: string; offered: boolean; w: Write | undefined; send: () => void }) {
  return (
    <>
      {offered && <Action label={LABEL[verb]} needs={["warden"]} scope={{ cluster }} variant={verb === "abandon" ? "destructive" : "secondary"} onClick={send} busy={w !== undefined && w.outcome === undefined} />}
      <Result w={w} done={(d) => WHAT[verb](d as { operation?: string })} />
    </>
  );
}

// One action: a second click while it runs, or while its outcome is unknown, sends nothing new (B10).
// Once it is done, or refused with a 409, the ingestion is read again, and the progress watch follows
// the new claim generation. `sent` tells the section this verb was sent, so that its outcome stays.
function ClaimAction({ id, cluster, verb, offered, again, sent, ended }: { id: string; cluster: string; verb: Verb; offered: boolean; again: () => void; sent: (v: Verb) => void; ended: () => void }) {
  const [w, send] = useSend();
  const read = useRef<Write>(undefined);
  const settled = rereads(w?.outcome);
  useEffect(() => {
    read.current = rereadOnce(w, read.current, again);
  }, [w, settled, again]);
  const outcome = w?.outcome;
  useEffect(() => {
    if (outcome !== undefined) ended();
  }, [outcome, ended]);
  return <ClaimView verb={verb} cluster={cluster} offered={offered} w={w} send={() => { sent(verb); send(claimSpec(id, verb)); }} />;
}

// The page reads an ingestion again once its expiry has passed. The progress watch stops at a pause, and
// ends with an interrupted continuation or takeover that leaves the claim held or resumed, so nothing
// else would show the expiry on an idle page. The check is a short interval against the clock, not one
// timeout for the whole wait: it follows a clock change and has no cap on the wait. Only a live claim
// (paused, held or resumed) before its end runs one.
export const EXPIRY_TICK = 5000;
export const watchesExpiry = (b: Pick<Ingestion, "state" | "expiresAt">, now: number): boolean =>
  (b.state === "paused" || b.state === "held" || b.state === "resumed") && now <= Date.parse(b.expiresAt);
export function watchExpiry(expiresAt: string, again: () => void): () => void {
  const end = Date.parse(expiresAt);
  const t = setInterval(() => {
    if (Date.now() <= end) return;
    clearInterval(t);
    again();
  }, EXPIRY_TICK);
  return () => clearInterval(t);
}

// How long a review has left, as W5 words it.
export function expiry(expiresAt: string, now: number): string {
  const left = Date.parse(expiresAt) - now;
  if (left <= 0) return `Review expired ${when(expiresAt)}. The server may already have abandoned this import: read it again.`;
  return `Review expires ${when(expiresAt)} (in ${Math.max(1, Math.round(left / 60_000))} min).`;
}

// The review's text is held in this page's memory only (§11.4 item 1): dropped on leaving the page,
// on pagehide and, since sign-out unmounts the signed-in page, on sign-out. Returns the cleanup.
export function discardOn(target: Pick<EventTarget, "addEventListener" | "removeEventListener">, discard: () => void): () => void {
  target.addEventListener("pagehide", discard);
  return () => {
    target.removeEventListener("pagehide", discard);
    discard();
  };
}

// The review's answer as the page keeps it: the document text, or why there is none.
export function reviewed(res: Load<{ document: string }> | undefined): { text: string } | { why: Exclude<Load<unknown>, { kind: "ok" | "loading" | "discarded" }> } | undefined {
  if (res === undefined || res.kind === "loading" || res.kind === "discarded") return undefined;
  return res.kind === "ok" ? { text: res.data.document } : { why: res };
}

// Which read may still set the review: the newest one, and none after a drop. A response that was
// superseded, or that arrives after the review was closed, is dropped unread.
export function newest(): { start: () => number; drop: () => void; live: (n: number) => boolean } {
  let n = 0;
  return { start: () => ++n, drop: () => void ++n, live: (k) => k === n };
}

// The review's read. `live` goes to the shell's settle, so the result of a superseded or dropped read
// changes nothing there: its late failure shows no Offline banner and disables no action.
type ReviewBody = components["schemas"]["IngestionReviewBody"];
export const readReview = (read: <T>(path: string, live?: () => boolean) => Promise<Load<T> | undefined>, id: string, live: () => boolean) =>
  read<ReviewBody>(`/ingestions/${enc(id)}/review`, live);

// Closing the review or the document removes the button that held focus: it returns to the section,
// where the button that opens it again is next.
function useCloser(drop: () => void) {
  const [closed, setClosed] = useState(0);
  const section = useRef<HTMLElement>(null);
  useFocusOn(closed, section);
  const close = useCallback(() => {
    drop();
    setClosed((n) => n + 1);
  }, [drop]);
  return { section, close };
}

// The review view (W5): read on request, `no-store`, shown read-only as served, with no copy, download
// or print action. A failed or dropped read keeps nothing, and the review is read again on request.
function Review({ b, cluster, marking }: { b: Ingestion; cluster: string; marking: { send: (marks: string[]) => void; busy: boolean } }) {
  const read = useSettled();
  const { failure } = useReads();
  const [text, setText] = useState<string>();
  const [why, setWhy] = useState<ReactNode>();
  const [reading, setReading] = useState(false);
  const [reads] = useState(newest);
  // Every drop of the text also drops a read in flight.
  const drop = useCallback(() => {
    reads.drop();
    setReading(false);
    setText(undefined);
  }, [reads]);
  useEffect(() => discardOn(window, drop), [drop]);
  // Its state moved on (continued, abandoned, expired): the review goes with it.
  useEffect(() => {
    if (b.state !== "paused") drop();
  }, [b.state, drop]);
  // A new claim generation is another run: the text and the marks chosen from it belong to the old one.
  const generation = b.ownerGeneration;
  useEffect(() => drop, [generation, drop]);
  const open = useCallback(async () => {
    const mine = reads.start();
    setWhy(undefined);
    setText(undefined);
    setReading(true);
    const r = reviewed(await readReview(read, b.id, () => reads.live(mine)));
    if (!reads.live(mine)) return;
    setReading(false);
    if (r === undefined) return;
    if ("text" in r) setText(r.text);
    else setWhy(failure(r.why));
  }, [reads, read, failure, b.id]);
  const { section, close } = useCloser(drop);
  return (
    <section ref={section} tabIndex={-1} aria-label="Protected review">
      {text === undefined ? <Action label="Review import" needs={["warden"]} scope={{ cluster }} variant="secondary" onClick={() => void open()} busy={reading} /> : <Shown id={b.id} text={text} close={close} marking={{ ...marking, cluster }} />}
      {why}
    </section>
  );
}

// The import base's document, read on request (persistence and API choice §17.41, client contracts §11.3):
// by any author for an import read from a node, and for a file import only by the author who imported and
// reviewed it; a hidden copy only by those of them who are warden (§3.2.1). The same view as the review, with no marks. Held in this page's memory only: dropped on
// leaving the page, on pagehide and on sign-out, and a read in flight goes with it. A server that still
// refuses a node import (the same API revision answers either way) is shown in the console's words and keeps nothing.
type BaseDocumentBody = components["schemas"]["ImportBaseDocument"];
export const readBaseDocument = (read: <T>(path: string, live?: () => boolean) => Promise<Load<T> | undefined>, id: string, live: () => boolean) =>
  read<BaseDocumentBody>(`/import-base-revisions/${enc(id)}/document`, live);

// `below` is drawn under the document while it is open, from its text (the thinning panel); it is gone with the text.
export function BaseDocument({ id, machine, below }: { id: string; machine?: string | null; below?: (text: string) => ReactNode }) {
  const read = useSettled();
  const { failure } = useReads();
  // The document is named by its machine, with the identifier as the label's title: "Imported configuration of cp1".
  const named = importedConfiguration(useMachineText(machine));
  // The document is read on the cluster of its machine; until that is read, on any cluster.
  const cluster = useBody<components["schemas"]["MachineBody"]>(machine == null ? undefined : `/machines/${enc(machine)}`)?.cluster ?? "";
  const [text, setText] = useState<string>();
  const [why, setWhy] = useState<ReactNode>();
  const [reading, setReading] = useState(false);
  // The default view is the parsed fields (docs/spec/configuration-editing.md §5); the switch shows the stored text as it is.
  const [raw, setRaw] = useState(false);
  const [reads] = useState(newest);
  const drop = useCallback(() => {
    reads.drop();
    setReading(false);
    setText(undefined);
    setRaw(false);
  }, [reads]);
  useEffect(() => discardOn(window, drop), [drop]);
  // Another import base is another text: nothing read for the old one stays.
  useEffect(() => drop, [id, drop]);
  const open = useCallback(async () => {
    const mine = reads.start();
    setWhy(undefined);
    setText(undefined);
    setReading(true);
    const r = reviewed(await readBaseDocument(read, id, () => reads.live(mine)));
    if (!reads.live(mine)) return;
    setReading(false);
    if (r === undefined) return;
    if ("text" in r) setText(r.text);
    else setWhy(failure(r.why));
  }, [reads, read, failure, id]);
  const { section, close } = useCloser(drop);
  // The parsed view is derived from the held text and goes with it. The switch is offered only where there are fields.
  const parsed = useParsedDocument(text, machine);
  const fields = parsed?.state === "fields" && !raw;
  const region = useRef<HTMLDivElement>(null);
  const body =
    parsed?.state === "reading" ? <Status testid="fields-status">Reading the fields.</Status>
    : parsed?.state === "fields" && !raw ? <ConfigFields docs={parsed.docs} label={named} ref={region} />
    : undefined;
  const sentence = parsed?.state === "none" ? parsed.sentence : undefined;
  const swap = parsed?.state === "fields" && <button type="button" className="outline" onClick={() => setRaw((r) => !r)}>{raw ? "Show parsed fields" : "Show raw text"}</button>;
  return (
    <>
      <Panel title="Protected document" focus={section} actions={swap}>
        {text === undefined ? (
          <Action label="Show imported configuration" needs={["author"]} scope={{ cluster }} onClick={() => void open()} busy={reading} />
        ) : (
          <Shown id={id} text={text} close={close} kind="document" named={named} again={importPath({ machine })} body={body} sentence={sentence} region={body === undefined ? undefined : { ref: region, ready: fields }} />
        )}
        {why}
      </Panel>
      {text !== undefined && below?.(text)}
    </>
  );
}

// The open review or document: the notice, the read-only text and the close button. Closing is a plain
// button, not a gated action: it only drops what the page holds, so no role, connection or epoch state
// may disable it.
//
// A document may be shown as parsed fields in place of the text (`body`, with `region` as the focus target once it is
// `ready`), or as the text under one sentence that says why there are no fields (`sentence`). The review is always the text.
export function Shown({ id, text, close, marking, kind = "review", again, named = importedConfiguration(undefined), body, sentence, region }: { id: string; text: string; close: () => void; marking?: { send: (marks: string[]) => void; busy: boolean; cluster: string }; kind?: "review" | "document"; again?: string; named?: string; body?: ReactNode; sentence?: string | undefined; region?: { ref: RefObject<HTMLElement | null>; ready: boolean } | undefined }) {
  const doc = kind === "document";
  // The button that opened it is gone: focus is on the text, or on the parsed fields once they are drawn, with the marks and Close after it.
  const area = useRef<HTMLTextAreaElement>(null);
  useFocusOn(region === undefined ? true : region.ready, region === undefined ? area : region.ref);
  return (
    <>
      <Status testid="review-notice">{doc ? "PROTECTED DOCUMENT" : "PROTECTED REVIEW"}. This may contain secrets nothing has recognised yet. This page stores none of it. Screen capture and copying by hand are outside its control, and browser extensions can read this page.</Status>
      {sentence !== undefined && <p data-testid="no-fields">{sentence}</p>}
      {body ?? <p><label>{doc ? named : "Review of the import"}<br /><textarea ref={area} readOnly data-testid="review-text" value={text} rows={24} cols={100} {...NO_ASSIST} /></label></p>}
      {doc && <p data-testid="ca-key-note">{CA_KEY_WORKER_NOTE}</p>}
      {marking && <MarksPanel text={text} cluster={marking.cluster} send={marking.send} busy={marking.busy} />}
      {again !== undefined && <p data-testid="hide-note">A value found here that should be hidden cannot be marked on this import. <Ref to={again}>Import this machine again</Ref>, and put the value's path in Marks. This copy stays stored and readable as it is.</p>}
      <p><button type="button" onClick={close}>{doc ? "Close imported configuration" : "Close review"}</button></p>
    </>
  );
}

// After an action of the section ended (`armed`), the first change of the offer checks focus once more and
// disarms; a later change (the expiry tick, a lease that lapsed, another operator) never does.
export function recheckOnOffer(armed: boolean, was: string, now: string): { check: boolean; armed: boolean } {
  return armed && was !== now ? { check: true, armed: false } : { check: false, armed };
}

// The claim's actions under the import page's state line (W5).
export function Claim(p: { b: Ingestion; again: () => void; now: number }) {
  return useWrites() === undefined ? null : <ClaimSection {...p} />;
}

// The marks are one write of the claim, not of the review: a done send moves the claim out of `paused`,
// which closes the review, and the send's notice stays (an unknown outcome is never hidden by that).
function ClaimSection({ b, again, now }: { b: Ingestion; again: () => void; now: number }) {
  // §9.3 item 1: held for the sign-in, the page drops no editor by its own clock either. The offer
  // stays as it stood before the hold, so the open review and its typed marks stay past the expiry.
  const held = useSignInHeld();
  // The claim's actions are judged on the cluster of its draft; until that is read, on any cluster.
  const cluster = useBody<components["schemas"]["DraftBody"]>(`/drafts/${enc(b.draft)}`)?.cluster ?? "";
  const offeredAt = useRef(now);
  if (!held) offeredAt.current = now;
  const o = offers(b, held ? offeredAt.current : now);
  const watching = watchesExpiry(b, now);
  const { expiresAt } = b;
  useEffect(() => (watching ? watchExpiry(expiresAt, again) : undefined), [watching, expiresAt, again]);
  // The verbs this page sent stay shown with their outcome, also once the read that follows has moved
  // the claim on and no verb is offered.
  const [sent, setSent] = useState<Verb[]>([]);
  const sentVerb = useCallback((v: Verb) => setSent((s) => (s.includes(v) ? s : [...s, v])), []);
  const shown = shownVerbs(o.verbs, sent);
  const [mw, msend] = useSend();
  // Send marks waits while the write is in flight or its outcome is unknown: the layer refuses a new
  // write then, and the panel would empty its typed list for nothing.
  const writes = useWrites()!;
  const marking = !startsNew(writes, mw);
  // A done send moves the claim on, and a 409 means another operator did: both read the import once.
  const readMarks = useRef<Write>(undefined);
  const markSettled = rereads(mw?.outcome);
  useEffect(() => {
    readMarks.current = rereadOnce(mw, readMarks.current, again);
  }, [mw, markSettled, again]);
  // An action of the section ended: the button that sent it was disabled while it ran or is gone, so focus goes
  // to the section, where the outcome is and the next action follows.
  const [ends, setEnds] = useState(0);
  const armed = useRef(false);
  const ended = useCallback(() => {
    armed.current = true;
    setEnds((n) => n + 1);
  }, []);
  const marked = mw?.outcome;
  useEffect(() => {
    if (marked !== undefined) ended();
  }, [marked, ended]);
  // The read that follows an action can remove the button focus stayed on (a browser keeps focus on a control
  // that is disabled): the first change of the offer after an action ended checks focus once more, then no more.
  // This effect follows the ones that end an action (the marks above, the actions' own, which run first as
  // children), so an action ending in the commit that changes the offer is armed before the offer is read.
  const offer = `${o.review} ${o.verbs.join()}`;
  const seen = useRef(offer);
  useEffect(() => {
    const r = recheckOnOffer(armed.current, seen.current, offer);
    seen.current = offer;
    armed.current = r.armed;
    if (r.check) setEnds((n) => n + 1);
  }, [offer]);
  const section = useRef<HTMLElement>(null);
  useFocusOn(ends, section);
  if (!o.review && shown.length === 0 && mw === undefined) return null;
  return (
    <Panel title="Claim" focus={section}>
      <p>{b.state === "paused" ? expiry(b.expiresAt, now) : null}</p>
      {o.review && <Review b={b} cluster={cluster} marking={{ send: (marks) => msend(markSpec(b.id, marks)), busy: marking }} />}
      <Result w={mw} done={markSent} />
      {shown.map((v) => <ClaimAction key={v} id={b.id} cluster={cluster} verb={v} offered={o.verbs.includes(v)} again={again} sent={sentVerb} ended={ended} />)}
    </Panel>
  );
}
