// The shell's recovery parts (journeys §5.9, §8; client contracts §8.5): the start mode, the
// recovery banner with its scope summary and process restriction, and the state before a recovery
// start's entry.

import { type FormEvent, Fragment, type ReactNode, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { Result, useSend, useWrites } from "./forms.tsx";
import { Head, Id, type Load, Scroll, useList, usePending, useReads, useSettled } from "./list.tsx";
import { NO_NAME } from "./principals.ts";
import { Who } from "./principals.tsx";
import type { Problem, ReadResult } from "./request.ts";
import type { Outcome } from "./write.ts";
import { useGate, useOffline, usePrincipal, useRecoveryState, useRoles, useRolesFor, useServerRevision } from "./shell.tsx";
import { ENTER_RECOVERY_NOTE, RECOVERY_NOTE, RECOVERY_ROLE_NOTE } from "./words.ts";
import { RequestRef } from "./problems.tsx";
import { clock, Disconnected, ProblemFields, problemFields, problemSentences, Refused, Status, when } from "./states.tsx";
import { firstSentence, Note, PageHead, Panel } from "./layout.tsx";
import { nextStep, ScopeDecision } from "./scope-decisions.tsx";
import { MachineById } from "./titles.tsx";
import { safeSentence, safeWord } from "./safe.ts";
import type { components } from "./api/v1";

export type Recovery = components["schemas"]["RecoveryBody"];
type Scope = components["schemas"]["RecoveryScope"];
type EntryBody = components["schemas"]["EntryBody"];

// §8.5 start mode: the last one an answer showed, unknown before any.
export type StartMode = "normal" | "recovery" | "unknown";

export const PRE_ENTRY = "This server was started for recovery and serves only the recovery entry until it is recorded.";
export const RECOVERY_START =
  "Server started for recovery: plan creation, approval and unfreeze wait for its normal restart, and publications it accepts complete only then. Imports complete here.";
export const UNKNOWN_START = "Whether this server was started for recovery is not known yet.";

// A 409 recovery-mode-active without a scope member is the process's refusal, a recovery start's;
// with one it is a scope's and says nothing about the start mode (§8.5 item 1).
export function startRefusal(res: ReadResult<unknown>): boolean {
  if (res.kind !== "refused" || res.status !== 409 || res.problem === null) return false;
  return res.problem.type === "urn:bronzeward:problem:recovery-mode-active" && !("scope" in res.problem);
}

// The start mode an answer shows, or undefined when it shows none. A value that is neither mode is
// unknown, never the mode shown before (§7 item 2).
export function startModeOf(res: ReadResult<{ startMode?: string }>): StartMode | undefined {
  if (res.kind === "ok") {
    const mode = res.data.startMode;
    return mode === undefined ? undefined : mode === "recovery" || mode === "normal" ? mode : "unknown";
  }
  return startRefusal(res) ? "recovery" : undefined;
}

// The wireframe's "4 of 4 scopes not released: none can commit."
export function scopeSummary(scopes: readonly Scope[]): string {
  const held = scopes.filter((s) => s.state !== "released").length;
  if (scopes.length === 0) return "No machine scopes.";
  if (held === 0) return `All ${scopes.length} scopes released.`;
  return `${held} of ${scopes.length} scopes not released: ${held === scopes.length ? "none can commit" : "those cannot commit"}.`;
}

// Shown while responses carry Bronzeward-Recovery-Mode: true. It never disables an action: only a
// scope's state or the process refuses one, and the server's refusal says which.
export function RecoveryBanner({ recovery, mode, withheld = false }: { recovery: Recovery | undefined; mode: StartMode; withheld?: boolean }) {
  const since = recovery?.entry != null ? ` since ${clock(new Date(recovery.entry.enteredAt))}` : "";
  return (
    <Status testid="recovery">
      Recovery mode{since}{recovery !== undefined ? `. ${scopeSummary(recovery.scopes)}` : "."}{withheld ? WITHHELD : ""} Drafts can be edited.{" "}
      {mode === "recovery" ? RECOVERY_START : mode === "unknown" ? UNKNOWN_START : ""}
    </Status>
  );
}

// What the banner says when GET /recovery was refused to a person who holds roles on some clusters only:
// it needs viewer on the whole installation (persistence and API §10.6), and the banner shows the mode alone.
const WITHHELD = " What recovery holds is shown only to someone with the viewer role on the whole installation.";

// The banner's read refused as a `403 forbidden`: the person lacks viewer on the whole installation. Any
// other 403, identity-revoked included, is not this and keeps its own handling.
export function recoveryWithheld(res: ReadResult<unknown> | { kind: "loading" }): boolean {
  return res.kind === "refused" && res.status === 403 && res.problem?.type === "urn:bronzeward:problem:forbidden";
}

// The banner's own read when it found no data, under the banner, so the missing entry and scopes
// are explained with the catalogue's text (W11). Once its data was shown, a read without answer
// keeps that data under the offline banner instead. Under the banner, a read withheld from this person is
// said in the banner itself, so nothing is shown under it; on the console page, which has no banner of its
// own outside recovery mode, the refusal is shown as for any other.
export function RecoveryRead({ res, underBanner = false }: { res: ReadResult<Recovery>; underBanner?: boolean }) {
  if (res.kind === "ok" || res.kind === "discarded" || (underBanner && recoveryWithheld(res))) return null;
  if (res.kind === "transport") return <Disconnected testid="recovery-read" />;
  if (res.kind === "defect") return <Status testid="recovery-read">Not read: {res.message}.</Status>;
  return <Refused testid="recovery-read" problem={res.problem} status={"status" in res ? res.status : 0} verb="read" />;
}

// The refusal's own fields stay under the restriction (§8.2): title, detail and the request ID.
// The two alerts are the entry page's state alerts: they sit loose between its note and its panel.
export const PreEntry = ({ res, onRead }: { res: ReadResult<unknown>; onRead: () => void }) => (
  <EnterRecovery onRead={onRead}>
    <Status actions={<button type="button" onClick={onRead}>Read again</button>}>{PRE_ENTRY}</Status>
    {/* The sentence above is the next step: this page is where the entry is made, so no "wait for an administrator". */}
    <ProblemFields problem={problemFields(res)} next={false} />
  </EnterRecovery>
);

// The administrator steps stay outside the browser (B30): the restores, the auth.deniedSubjects edit
// and the restarts. The operator guide is published with the documentation site.
const GUIDE = "https://ginsys.github.io/bronzeward/operator/recovery/";
const STEPS = [
  ["Restoring from a backup", "restoring-from-a-backup"],
  ["Record the entry", "3-record-the-entry"],
  ["Restart normally", "5-restart-normally"],
] as const;
const Steps = () => (
  <p>
    Administrator steps, outside the browser:{" "}
    {STEPS.map(([title, anchor], i) => <span key={anchor}>{i > 0 && ", "}<a href={`${GUIDE}#${anchor}`}>{title}</a></span>)}.
  </p>
);

// T32's effects text, as the CLI says it (cmd/bronzewardctl/recovery.go).
export const ENTRY_EFFECTS = [
  "The entry mints a new epoch: every other client's pending write is refused.",
  "It marks every machine's scope pre-restore-unaccounted.",
  "It takes over every non-terminal apply-config operation as unresolved, and ends the running import and publish jobs.",
  "The server then releases each machine that passes every check, which takes several minutes; each other machine is yours to account, mark and release.",
  "Once every machine is released, recovery mode ends by itself.",
  "First, if you restored the database: put everybody removed after the moment you restored to in auth.deniedSubjects and restart the recovery instance, because the restore forgot those revocations.",
];
export const NORMAL_START = "This server was started normally, so it takes no recovery entry. Stop every instance, restore the backups, and start one for recovery.";
export const REVOCATION_LIMITS = [
  "A revocation is permanent: nothing undoes it.",
  "It adds no auth.deniedSubjects entry and reissues no token, and a restore of the database can erase it.",
  "First add the subject to auth.deniedSubjects, a human by iss and sub, a service identity by its identity and name (bronzeward token list on the server shows both), and leave it there. After a restore, record this revocation again.",
];

export { nextStep };

// The scopes in recovery: a scope in `normal` state is outside it.
const inRecovery = (scopes: readonly Scope[]) => scopes.filter((s) => s.state !== "normal");
export const unreleased = (scopes: readonly Scope[]) => inRecovery(scopes).filter((s) => s.state !== "released");

// The result of the entry this page made, kept after the epoch change its commit causes replaced the
// page it was sent from (the entry's form lives on the start's pre-entry state, which that read ends).
// It is the entry's body; null when the success could not be read (it is still saved); or the problem of
// the 409 that refused it (REC-02): without `epoch` the server takes no entry, so the restriction the
// page showed is stale; with `epoch` another entry committed under another key. The form does not
// outlive either, so the header keeps the refusal's title, detail and request (§8.2).
type Noted = EntryBody | null | { refused: Problem };
// What a refused entry means (REC-02), one sentence.
const reading = (p: Problem) =>
  p["epoch"] === undefined ? NORMAL_START : `An entry is already recorded on this server, under another request. Nothing was added. Read the console.`;
let entered: Noted | undefined;
const listeners = new Set<() => void>();
export const noteEntry = (e: Noted | undefined) => {
  entered = e;
  for (const f of listeners) f();
};
const watch = (f: () => void) => (listeners.add(f), () => void listeners.delete(f));

export function Entered() {
  useSyncExternalStore(watch, () => entered, () => entered);
  if (entered === undefined) return null;
  const dismiss = <button type="button" onClick={() => noteEntry(undefined)}>Dismiss</button>;
  if (entered === null) {
    return <Status testid="entered" actions={dismiss}>Recovery entry saved (the server answered), but its answer could not be read. Read the Recovery page.</Status>;
  }
  if ("refused" in entered) {
    return <Status testid="entered" role="alert" actions={dismiss} reference={<RequestRef problem={entered.refused} status={entered.refused.status} />}>{reading(entered.refused)} {problemSentences(entered.refused, entered.refused.status)}</Status>;
  }
  return (
    <Status testid="entered" actions={dismiss}>
      Recovery mode entered. Scopes marked pre-restore-unaccounted: {entered.machines} machines.
      Apply-config operations taken over: {entered.operations.length === 0 ? "none" : entered.operations.length}. Restart the server normally when ready; recovery mode continues.
    </Status>
  );
}

const TIME = /^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d)(?::(\d\d)(?:\.\d+)?)?(?:Z|[+-](\d\d):(\d\d))$/;
const FAMILIES = ["database", "provider", "credential-store"] as const;
// An RFC 3339 time with a zone whose calendar parts exist: Date.parse rolls 2026-02-30 over to March,
// which would record a different time than the operator typed.
export const stamp = (v: string): string | undefined => {
  const m = TIME.exec(v);
  if (m === null) return undefined;
  const [year, month, day, hour, minute, second = 0, zoneHour = 0, zoneMinute = 0] = m.slice(1).map((p) => (p === undefined ? undefined : Number(p)));
  const leap = (year! % 4 === 0 && year! % 100 !== 0) || year! % 400 === 0;
  const days = month === 2 ? (leap ? 29 : 28) : [4, 6, 9, 11].includes(month!) ? 30 : 31;
  const exists = month! >= 1 && month! <= 12 && day! >= 1 && day! <= days && hour! < 24 && minute! < 60 && second < 60 && zoneHour < 24 && zoneMinute < 60;
  return exists && !Number.isNaN(Date.parse(v)) ? new Date(v).toISOString() : undefined;
};
const text = (d: FormData, n: string) => String(d.get(n) ?? "").trim();
// The 409 conflict an entry meets on a start that takes none (no `epoch`) or one already entered under
// another key (with `epoch`).
const conflict = (o: Outcome | undefined): Problem | undefined =>
  o?.kind === "refused" && o.status === 409 && o.problem?.type === "urn:bronzeward:problem:conflict" ? o.problem : undefined;

// B31, on a recovery start before its entry. REC-02: a 409 conflict without `epoch` is read as a
// normal start; one with `epoch` is a recovery start whose entry committed under another key.
// `children` are the page's state alerts, drawn between its note and its panel.
export function EnterRecovery({ onRead, children }: { onRead?: () => void; children?: ReactNode }) {
  const writes = useWrites();
  const [w, send] = useSend();
  const [bad, complain] = useState<string>();
  // Before the entry no role was read, so only the offline banner gates it: the server decides.
  const off = useOffline() ? "Offline" : undefined;
  if (writes === undefined) return <>{children}</>;
  const held = w !== undefined && writes.open.includes(w);
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    // The button is off offline or while a send is open, but a submit event does not need the button.
    if (off !== undefined || held) return;
    const d = new FormData(e.currentTarget);
    const restored = FAMILIES.flatMap((family) => {
      const backup = text(d, `${family}-backup`);
      return backup === "" ? [] : [{ family, backup, takenAt: stamp(text(d, `${family}-taken`)) }];
    });
    const stoppedAt = stamp(text(d, "stoppedAt"));
    const reason = text(d, "reason");
    const why =
      restored.length === 0 ? "Name at least one restored backup."
      : restored.some((r) => r.takenAt === undefined) ? "Give the time each backup was taken in RFC 3339 with its zone, such as 2026-11-01T08:00:00Z."
      : stoppedAt === undefined ? "Give the time the restore stopped writes in RFC 3339 with its zone, such as 2026-11-01T08:30:00Z."
      : reason === "" ? "Give a reason."
      : undefined;
    complain(why);
    if (why !== undefined) return;
    const settled = (o: Outcome) => {
      if (o.kind === "done") noteEntry(typeof o.data === "object" && o.data !== null ? (o.data as EntryBody) : null);
      else {
        // REC-02: the refusal is kept in the header, since the read it causes (or §8.5's move to the
        // recovery state) replaces this form. Without `epoch` the start takes no entry and the page's
        // restriction is stale, so the shell reads again.
        const p = conflict(o);
        if (p !== undefined) (noteEntry({ refused: p }), p["epoch"] === undefined && onRead?.());
      }
    };
    send({ method: "POST", path: "/recovery/entries", resource: "/recovery", entry: true, body: { restored, stoppedAt, reason }, settled });
  };
  const o = w?.outcome;
  const p = conflict(o);
  return (
    <>
      <PageHead heading="Enter recovery" />
      <Note line={firstSentence(ENTER_RECOVERY_NOTE)} parts={[ENTER_RECOVERY_NOTE]} />
      {children}
      <Panel title="Enter recovery">
        <form onSubmit={submit} aria-label="Enter recovery">
          {FAMILIES.map((f) => (
            <Fragment key={f}>
              <p><label>Restored {f} backup: <input name={`${f}-backup`} autoComplete="off" /></label></p>
              <p><label>taken at: <input name={`${f}-taken`} autoComplete="off" placeholder="2026-11-01T08:00:00Z" /></label></p>
            </Fragment>
          ))}
          <p><label>Restore stopped at: <input name="stoppedAt" autoComplete="off" placeholder="2026-11-01T08:30:00Z" /></label></p>
          <p><label>Reason: <input name="reason" autoComplete="off" /></label></p>
          <ul>{ENTRY_EFFECTS.map((e) => <li key={e}>{e}</li>)}</ul>
          <Steps />
          <p>
            <button type="submit" disabled={off !== undefined || held}>Enter recovery</button>
            {off !== undefined && ` ${off}`}
          </p>
          {bad !== undefined && <p role="alert" data-testid="entry-input">{bad}</p>}
          {p === undefined || o?.kind !== "refused" ? <Result w={w} done={() => "Recovery mode entered."} /> : (
            <>
              <Refused testid="write-result" problem={p} status={o.status} verb="saved" />
              <Status testid="write-reading" role="alert">{reading(p)}</Status>
            </>
          )}
        </form>
      </Panel>
    </>
  );
}

// What a restored database cannot know, said once recovery mode has ended after its restore.
const ADDED_AFTER_RESTORE = "A machine you added after the moment you restored to is not here: add it again.";

// Who entered recovery and who left it, and what the entry restored.
export const RecoveryFacts = ({ r }: { r: Recovery }) => (
  <>
    {r.entry != null && (
      <p data-testid="recovery-entry">
        Entered {when(r.entry.enteredAt)} by <Who id={r.entry.enteredBy} />: {safeWord(r.entry.reason)}. Restore stopped {when(r.entry.stoppedAt)}. Restored:{" "}
        {r.entry.restored.map((b) => `${b.family} ${b.backup} (taken ${when(b.takenAt)})`).join("; ")}.
      </p>
    )}
    {r.exit != null && (
      <p data-testid="recovery-exit">
        Exited {when(r.exit.at)} by {r.exit.automatic === true && "the server, on the recovery entry of "}<Who id={r.exit.exitedBy} />.
      </p>
    )}
    {r.exit != null && r.entry?.restored.some((b) => b.family === "database") === true && <p>{ADDED_AFTER_RESTORE}</p>}
  </>
);

// W10. Read again every 5 s while shown (no stream serves recovery state, cc §8.6 item 6).
export const REREAD_MS = 5000;

export function RecoveryConsole() {
  const settled = useSettled();
  const { again: shellAgain, view } = useReads();
  const [n, again] = useState(0);
  const [read, put] = useState<Load<Recovery>>({ kind: "loading" });
  // One read at a time. The next is scheduled when the last one has settled, whatever its result (a
  // read without answer keeps what is shown), so a slow answer is never discarded by the next tick.
  // A refresh asked for (n, or the shell's) cancels the schedule and reads once the read in flight
  // has settled: `flight` chains the reads, and a refresh superseded while it waits reads nothing.
  const flight = useRef<Promise<unknown>>(Promise.resolve());
  // Whether the console shows an answer now: only then does a read without answer keep it under the
  // offline banner. The first read failing shows the disconnected state instead of loading for good.
  const shown = useRef(false);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // A read that rejects (a credential renewal that threw) is a read without answer: the next one
    // is still scheduled, and the chain never rejects.
    const run = flight.current.then(() => (live ? settled<Recovery>("/recovery", () => live, () => shown.current) : undefined)).catch(() => undefined);
    flight.current = run;
    void run.then((res) => {
      if (!live) return;
      if (res !== undefined) (shown.current = res.kind === "ok", put(res));
      timer = setTimeout(() => again((i) => i + 1), REREAD_MS);
    });
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [settled, n, shellAgain, view]);
  const { mode } = useRecoveryState();
  const roles = useRoles();
  if (read.kind === "loading") return <><h2>Recovery</h2><Status>Loading the recovery state</Status></>;
  if (read.kind === "discarded") return null;
  if (read.kind !== "ok") return <><h2>Recovery</h2><RecoveryRead res={read} /></>;
  const r = read.data;
  const held = unreleased(r.scopes);
  return (
    <>
      <PageHead heading="Recovery" />
      <Note line={firstSentence(RECOVERY_NOTE)} parts={[RECOVERY_NOTE, !roles.includes("admin") && RECOVERY_ROLE_NOTE]} />
      <Status testid="recovery-state">
        Recovery mode {r.recoveryMode ? "on" : "off"}. {mode === "recovery" ? RECOVERY_START : mode === "normal" ? "Server started normally." : UNKNOWN_START}
        {r.automatic !== undefined && ` ${sentence(r.automatic.reason)}`}
      </Status>
      {(r.entry != null || r.exit != null) && <Panel title="Details"><RecoveryFacts r={r} /></Panel>}
      <Scopes scopes={inRecovery(r.scopes)} stoppedAt={r.entry?.stoppedAt} />
      <ExitRecovery held={held.length} recoveryMode={r.recoveryMode} onChanged={() => again((i) => i + 1)} />
      <Revocation />
      <Steps />
    </>
  );
}

// A server's reason, which starts in lower case, as a sentence.
const sentence = (reason: string) => `${reason.charAt(0).toUpperCase()}${safeWord(reason.slice(1))}.`;

// Where the server's release of a scope stands (execution-recovery.md §7.7), and a person's next step
// where the server leaves the scope to one; as the CLI says it (cmd/bronzewardctl/recovery.go).
const serversStep = (s: Scope) => {
  const v = s.automatic;
  if (v === undefined) return nextStep(s.state);
  const reason = `${safeWord(v.reason)}${v.until === undefined ? "" : `, not before ${when(v.until)}`}`;
  if (v.status === "waiting") return `The server goes on by itself: ${reason}.`;
  if (v.status === "by-hand") return `By hand: ${reason}. ${nextStep(s.state)}`;
  return `Not known: ${reason}.`;
};

// ginsys/bronzeward#1716: only a machine left to a person shows its controls. While the server goes on, or cannot say,
// they are behind a line that opens them. A read again never closes them, so what a person types stays.
function ByHand({ status, children }: { status: string | undefined; children: ReactNode }) {
  // A status this page does not know is not a machine left to a person.
  const open = status === undefined || status === "by-hand";
  return (
    <>
      {status === "waiting" && <p>Nothing to do here</p>}
      <details className="by-hand" ref={(d) => { if (d !== null && open) d.open = true; }}>
        <summary hidden={open}>Do it by hand instead</summary>
        {children}
      </details>
    </>
  );
}

function Scopes({ scopes, stoppedAt }: { scopes: readonly Scope[]; stoppedAt?: string | undefined }) {
  if (scopes.length === 0) return <Panel title="Scopes in recovery"><Status testid="scopes">No scope is in recovery.</Status></Panel>;
  return (
    <Panel title="Scopes in recovery">
      <Scroll label="Scopes in recovery" testid="scopes">
        <Head cols={["Machine", "Scope state", "Next step", "Decision"]} />
        <tbody>
          {scopes.map((s) => (
            <tr key={s.machine} data-testid={`scope-${s.machine}`}>
              <td><MachineById id={s.machine} /></td>
              <td data-testid="scope-state">{safeWord(s.state)}</td>
              <td>{serversStep(s)}</td>
              <td>
                <ByHand status={s.automatic?.status}><ScopeDecision machine={s.machine} state={s.state} stoppedAt={stoppedAt} /></ByHand>
              </td>
            </tr>
          ))}
        </tbody>
      </Scroll>
    </Panel>
  );
}

// B31: disabled with the reason until `GET /recovery` shows every scope released. A send forced past it
// shows the server's refusal, which names the scope (internal/api/recovery_exits.go).
export function ExitRecovery({ held, recoveryMode, onChanged }: { held: number; recoveryMode: boolean; onChanged: () => void }) {
  const [w, send] = useSend();
  const gate = useGate(["admin"], "installation");
  const writes = useWrites();
  const busy = w !== undefined && writes?.open.includes(w) === true;
  const done = w?.outcome?.kind === "done";
  // Once per completed exit: the parent's callback changes on every render, so it is not a dependency.
  const changed = useRef(onChanged);
  changed.current = onChanged;
  useEffect(() => {
    if (done) changed.current();
  }, [done]);
  const reason = !recoveryMode ? "Recovery mode is off" : held > 0 ? `${held} ${held === 1 ? "scope" : "scopes"} not released (ready is not released)` : undefined;
  const why = gate ?? reason;
  return (
    <Panel title="Exit recovery">
      <form aria-label="Exit recovery" onSubmit={(e) => (e.preventDefault(), send({ method: "POST", path: "/recovery/exits", resource: "/recovery", body: {} }))}>
        <p>
          <button type="submit" className="outline" disabled={why !== undefined || busy}>Exit recovery</button>
          {why !== undefined && ` ${why}`}
        </p>
        <Result w={w} done={(d) => "Recovery mode left."} />
      </form>
    </Panel>
  );
}

// A target is confirmed only when every character of what names it is printable ASCII (U+0020 to U+007E) and neither
// edge is a space: an allow list, so an invisible, look-alike or non-ASCII character cannot reach a confirmation by
// construction, and a space at an edge, which the line cannot show, cannot either. What names a target is the issuer and
// the subject, typed or read from the list, or a service identity's name: the chosen identity's identifier is sent as the
// server gave it and never shown. An OpenID Connect subject is ASCII by definition (OIDC Core, ID Token; recalled, not
// read) and the issuer must be the configured one. A person's display name, which its owner chooses, names nothing: it is
// shown after those, quoted, unable to close that quotation or break the line (`named`).
const CONFIRMABLE = /^[\x21-\x7e]([\x20-\x7e]*[\x21-\x7e])?$/;
const NOT_CONFIRMABLE = (field: string) => `The ${field} holds a character that cannot be confirmed here. Only plain letters, digits and signs are accepted, with no space at the start or end.`;

// The first API revision with `GET /identities`; an earlier server answers 404, so it is not asked.
const IDENTITIES_REVISION = 50;
type Identity = components["schemas"]["IdentityEntry"];

// A line's parts: the text, and each display name apart, which is drawn in an element of its own.
export type Line = readonly (string | { name: string })[];

// An identity the list offers: its entry in the choice, what the line above the button calls it, and why it cannot be
// chosen where it cannot.
export interface Choice { id: string; kind: Identity["kind"]; option: string; line: Line; off?: "already revoked" | "revoke on the command line" }

// What names a target is shown whole: a confirmable value is printable ASCII, so nothing in it needs replacing or cutting.
const exact = (v: string) => (CONFIRMABLE.test(v) ? v : safeSentence(v));
// An option collapses runs of ordinary spaces, so those of a value are drawn as no-break spaces.
const spaced = (v: string) => exact(v).replaceAll(" ", "\u00a0");
// A display name cannot close its quotation, break the line or pad it.
const named = (d: string) =>
  safeSentence(d)
    .replace(/[\p{Zl}\p{Zp}]/gu, "\ufffd")
    .replace(/[\p{Quotation_Mark}\u02ba\u02dd\u02ee\u2033\u2036\u3003]/gu, "'")
    .replace(/\p{Zs}+/gu, " ");
const fixed = (p: Identity, value: (v: string) => string) => `subject ${value(p.subject ?? "")} at ${value(p.issuer ?? "")}`;
const personOption = (p: Identity) => `${p.display ? named(p.display) : NO_NAME}, ${fixed(p, spaced)}`;
// The fixed values first and the display name last, quoted: a display name cannot make the line name another person.
const personLine = (p: Identity): Line =>
  p.display ? [`the person with ${fixed(p, exact)}, shown as "`, { name: named(p.display) }, '"'] : [`the person with ${fixed(p, exact)}`];

export function identityChoices(items: readonly Identity[], me: string | null): Choice[] {
  const byId = new Map(items.map((i) => [i.id, i]));
  return items
    .map((i): Choice => {
      const service = i.kind === "service";
      const responsible = service ? byId.get(i.responsible ?? "") : undefined;
      // A service name is free text ahead of the responsible person, so it is quoted, and one holding a quotation mark
      // is not confirmable here: two entries could otherwise read the same.
      const name = `"${exact(i.service ?? "")}"`;
      const option = service ? `"${spaced(i.service ?? "")}", responsible ${responsible ? personOption(responsible) : "not read"}` : personOption(i);
      const confirmable = (service ? [i.service] : [i.issuer, i.subject]).every((v) => CONFIRMABLE.test(v ?? "")) && !i.service?.includes('"');
      const off = i.revoked ? "already revoked" : confirmable ? undefined : "revoke on the command line";
      return {
        id: i.id,
        kind: i.kind,
        option: `${option}${i.id === me ? " (you)" : ""}${off === undefined ? "" : ` (${off})`}`,
        line: service ? [`the service identity ${name}, responsible: `, ...(responsible ? personLine(responsible) : ["not read"])] : personLine(i),
        ...(off !== undefined && { off }),
      };
    })
    .sort((a, b) => a.option.localeCompare(b.option));
}

// What the revocation form shows before its one press, and what that press sends. The chosen identity, or the issuer and
// subject, not both (RevocationInput), and a reason. One press confirms a permanent act, so the line is the only check
// a person has: it names the chosen entry, or the typed issuer and subject exactly as entered, and a target that is not
// confirmable keeps the press off, never trimmed, so the value sent is the value shown. `listed`: the choice is offered.
export function revocationConfirmation(chosen: Choice | undefined, iss: string, sub: string, reason: string, listed = false): { line?: Line; target?: { identity: string; reason: string } | { iss: string; sub: string; reason: string }; why?: string } {
  const [s, u, r] = [iss, sub, reason.trim()];
  const blank = (v: string) => v.trim() === "";
  const byIdentity = chosen !== undefined && blank(s) && blank(u);
  const bySubject = chosen === undefined && !blank(s) && !blank(u);
  if (!(byIdentity || bySubject) || r === "") return { why: `${listed ? "Choose the identity, or name" : "Name"} the issuer and subject, and give a reason.` };
  if (byIdentity) return { line: ["Revokes ", ...chosen.line, ". A revocation is permanent."], target: { identity: chosen.id, reason: r } };
  const bad = ([["issuer", s], ["subject", u]] as const).find(([, v]) => !CONFIRMABLE.test(v));
  if (bad !== undefined) return { why: NOT_CONFIRMABLE(bad[0]) };
  return { line: [`Revokes the subject ${u} of the issuer ${s}. A revocation is permanent.`], target: { iss: s, sub: u, reason: r } };
}

// The line that names the target keeps its spaces (class exact): two subjects that differ only in spaces must read
// differently. A display name is isolated (bdi), so its direction cannot reorder the words around it.
export function ConfirmationLine({ line }: { line: Line }) {
  return <p className="exact" data-testid="revocation-line">{line.map((p, i) => (typeof p === "string" ? p : <bdi key={i}>{p.name}</bdi>))}</p>;
}

// Mounted only where the choice is offered, so the list is read only then; it hands the form what it read, and shows what
// stands in its way. `n` reads it again.
function IdentityReads({ n, onRead }: { n: number; onRead: (items: readonly Identity[] | undefined) => void }) {
  const [list] = useList<Identity>("/identities", "", true, undefined, n);
  const items = list.kind === "ok" ? list.data.items : undefined;
  useEffect(() => onRead(items), [items, onRead]);
  useEffect(() => () => onRead(undefined), [onRead]);
  return <>{usePending(list, "identities")}</>;
}

// B35: the identity chosen by name, or the issuer and subject, and a reason; one press sends it after the line that names
// the target (console-pages.md §5.24).
export function Revocation() {
  const [w, send] = useSend();
  const [identity, setIdentity] = useState("");
  const [items, setItems] = useState<readonly Identity[]>();
  const [n, setN] = useState(0);
  const revision = useServerRevision();
  const admin = useRolesFor("installation").includes("admin");
  const listed = admin && revision !== undefined && revision >= IDENTITIES_REVISION;
  const me = usePrincipal();
  const choices = listed && items !== undefined ? identityChoices(items, me) : undefined;
  const chosen = choices?.find((c) => c.id === identity && c.off === undefined);
  const done = w?.outcome?.kind === "done";
  // Once per recorded revocation: the list is read again, and nothing stays chosen.
  useEffect(() => {
    if (!done) return;
    setIdentity("");
    setN((v) => v + 1);
  }, [done]);
  const [iss, setIss] = useState("");
  const [sub, setSub] = useState("");
  const [reason, setReason] = useState("");
  const gate = useGate(["admin"], "installation");
  const writes = useWrites();
  const busy = w !== undefined && writes?.open.includes(w) === true;
  const confirmation = revocationConfirmation(chosen, iss, sub, reason, listed);
  const why = gate ?? confirmation.why;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    // A submit event does not need the button: the guards that disable it also stop the send, so a
    // permanent revocation goes out neither without the role, nor without a target a person can read, nor twice.
    if (why !== undefined || busy || confirmation.target === undefined) return;
    send({ method: "POST", path: "/identity-revocations", resource: "/recovery", body: confirmation.target });
  };
  return (
    <Panel title="Revoke identity">
      <form aria-label="Revoke identity" onSubmit={submit}>
        <ul>{REVOCATION_LIMITS.map((l) => <li key={l}>{l}</li>)}</ul>
        {listed && <IdentityReads n={n} onRead={setItems} />}
        {choices !== undefined && (
          <>
            <p>
              <label>
                Identity:{" "}
                <select value={chosen?.id ?? ""} onChange={(e) => setIdentity(e.target.value)}>
                  <option value="">Choose one</option>
                  {([["People", "human"], ["Service identities", "service"]] as const).map(([label, kind]) => (
                    <optgroup key={kind} label={label}>
                      {choices.filter((c) => c.kind === kind).map((c) => <option key={c.id} value={c.id} disabled={c.off !== undefined}>{c.option}</option>)}
                    </optgroup>
                  ))}
                </select>
              </label>
            </p>
            {choices.some((c) => c.off === "revoke on the command line") && <p>An entry marked “revoke on the command line” cannot be confirmed here: use bronzewardctl identity revoke.</p>}
            <p>Issuer and subject are for a person the list lacks: reading alone gives a person no record.</p>
          </>
        )}
        <p>{choices !== undefined && "or "}<label>Issuer: <input value={iss} onChange={(e) => setIss(e.target.value)} autoComplete="off" /></label></p>
        <p><label>Subject: <input value={sub} onChange={(e) => setSub(e.target.value)} autoComplete="off" /></label></p>
        <p><label>Reason: <input value={reason} onChange={(e) => setReason(e.target.value)} autoComplete="off" /></label></p>
        {confirmation.line !== undefined && <ConfirmationLine line={confirmation.line} />}
        <p>
          <button type="submit" className="outline" disabled={why !== undefined || busy}>Revoke identity</button>
          {why !== undefined && ` ${why}`}
        </p>
        <Result w={w} done={(d) => revoked(d as components["schemas"]["RevocationBody"])} />
      </form>
    </Panel>
  );
}

const revoked = (x: components["schemas"]["RevocationBody"]): ReactNode =>
  <>Revoked <Who id={x.identity} />. auth.deniedSubjects lists it: {x.deniedSubjectsListed ? "yes" : "no, add it now, since a restore can erase this revocation"}. {x.note}</>;
