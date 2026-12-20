// The Write a rule page (operator experience §5.10 "Writing a rule", wireframe W12; client contracts §3.2). Nothing
// is chosen at first except the release and the expiry. What one press sends is exactly the revisions that are listed
// and ticked: a tick on a revision no longer listed is not sent.

import { type FormEvent, Fragment as Group, type ReactNode, useEffect, useReducer, useRef, useState, useSyncExternalStore } from "react";
import type { components } from "./api/v1";
import { bodiesOf, genOf } from "./bodies.ts";
import { Result, startsNew, useSend, useWrites } from "./forms.tsx";
import { PageHead, Panel } from "./layout.tsx";
import { inRules } from "./where.tsx";
import { Head, Ref, Scroll, useList, usePending, useReads } from "./list.tsx";
import { type Machine, machineText, sharedAddresses } from "./machines.tsx";
import { PageNote } from "./page-note.tsx";
import { REASON_MAX } from "./plan.tsx";
import { useName, Who } from "./principals.tsx";
import { codeOf } from "./problems.tsx";
import { composition, coverageLine, type Listing, listed, releasesOf, revisionPath, ruleSentence, utcMinute } from "./rule-compose.ts";
import { ruleListPath, rulePath } from "./rule-paths.ts";
import { safeText, safeWord } from "./safe.ts";
import { Action, useFocusOn, useRecoveryState, useServerRevision } from "./shell.tsx";
import { Status, when } from "./states.tsx";
import { draftName } from "./titles.ts";
import { useBody } from "./titles.tsx";
import { RULE_WINDOW_CHANGE, ruleWindowOf } from "./window.ts";
import { NAME_NOT_READ, NAME_NOT_SHOWN, PERSON_NOT_NAMED, RULE_NO_RELEASE, RULE_NOT_FOUND, RULE_NOT_WRITTEN, RULE_RECOVERY_START, RULE_ROLE_NOTE, RULE_SENTENCE_LATER, revisionWords, WRITE_RULE_NOTE } from "./words.ts";

type S = components["schemas"];
type Release = S["ReleaseBody"];
type Operation = "adopt" | "apply-config";
type Revision = { cluster: string | null; name: string; number?: number; author: string; createdAt: string };

const enc = encodeURIComponent;
export const CONTENT_MAX = 256;

// The time zones this browser knows, for the zone field to offer. The server judges the name it is sent, in its own database.
const ZONES: readonly string[] = (Intl as { supportedValuesOf?: (key: string) => string[] }).supportedValuesOf?.("timeZone") ?? [];

// The bodies at `paths`, through the page's store: each is undefined until its read answers, null when it failed.
function useBodies(): { body: (path: string) => unknown; want: (paths: readonly string[]) => void } {
  const { client, view, again, settle, undropped } = useReads();
  const bodies = bodiesOf(client);
  const gen = genOf(view, again);
  const [, changed] = useReducer((n: number) => n + 1, 0);
  useEffect(() => bodies.subscribe(changed), [bodies]);
  return {
    body: (path) => bodies.get(gen, path),
    want: (paths) => {
      const live = undropped();
      bodies.want(gen, paths, (res) => void settle(res, () => {}, live, () => false));
    },
  };
}

// A release in the list: when it was published, by whom and the title of the draft it came from. An option holds
// text alone, so each name is a string.
function ReleaseOption({ r, newest }: { r: Release; newest: boolean }) {
  const who = useName(r.publishedBy.principal);
  const draft = useBody<S["DraftBody"]>(`/drafts/${enc(r.draft)}`);
  const from = draft === undefined ? "a draft" : draft === null ? `a draft ${NAME_NOT_READ}` : `draft "${draftName(draft)}"`;
  const by = who.text ?? `${PERSON_NOT_NAMED}${who.answered ? ` ${who.unsafe ? NAME_NOT_SHOWN : NAME_NOT_READ}` : ""}`;
  return <option value={r.id}>{`published ${when(r.publishedAt)} by ${by}, from ${from}${newest ? " (newest)" : ""}`}</option>;
}

const revisionText = (id: string, r: Revision | null | undefined) =>
  r == null ? revisionWords(undefined) : `${id.startsWith("prv_") ? "profile" : "fragment"} ${safeText(r.name) ?? NAME_NOT_SHOWN} ${revisionWords(r.number)}`;

function ContentRow({ row, r, pin, machines, ticked, toggle, disabled }: {
  row: Listing; r: Revision | null | undefined; pin: Revision | null | undefined; machines: string; ticked: boolean; toggle: () => void; disabled: boolean;
}) {
  const kind = row.id.startsWith("prv_") ? "profile" : "fragment";
  const name = r == null ? revisionWords(undefined) : `${safeText(r.name) ?? NAME_NOT_SHOWN} ${revisionWords(r.number)}`;
  return (
    <tr>
      <td><input type="checkbox" name="content" value={row.id} checked={ticked} onChange={toggle} disabled={disabled} aria-label={`Tick ${revisionText(row.id, r)}`} /></td>
      <th scope="row">{kind}</th>
      <td>{name}{row.pinnedBy !== undefined && ` (pinned by ${pin == null ? revisionWords(undefined) : safeWord(pin.name)})`}</td>
      <td>{r == null ? "not read" : r.cluster === null ? "shared" : "cluster's own"}</td>
      <td>{r == null ? "not read" : <>{when(r.createdAt)} by <Who id={r.author} /></>}</td>
      <td>{machines}</td>
    </tr>
  );
}

// What the server's refusal names, where the page knows its name: a machine or a revision of the answer's detail.
function namedIn(detail: string, name: (id: string) => string | undefined): string[] {
  return [...new Set(detail.match(/\b(?:mch|prv|frv)_[a-z2-7]{26}\b/g) ?? [])].flatMap((id) => name(id) ?? []);
}

// The cluster's name as the heading and the sentence show it: "this cluster" until its read answers, and then, where
// the read gave no name to show, with that said (client contracts §3.2).
function useClusterShown(id: string): string {
  const c = useBody<S["ClusterBody"]>(`/clusters/${enc(id)}`);
  if (c === undefined) return "this cluster";
  return c === null ? `this cluster ${NAME_NOT_READ}` : safeText(c.name) ?? `this cluster ${NAME_NOT_SHOWN}`;
}

function Form({ cluster, clusterName, machines, releases }: { cluster: string; clusterName: string; machines: readonly Machine[]; releases: readonly Release[] }) {
  const writes = useWrites()!;
  const { mode } = useRecoveryState();
  const [operation, setOperation] = useState<Operation | "">("");
  const [who, setWho] = useState<"all" | "some" | "">("");
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const [releaseChoice, setRelease] = useState("");
  const [ticked, setTicked] = useState<ReadonlySet<string>>(new Set());
  const [days, setDays] = useState("7");
  const [reason, setReason] = useState("");
  // The rule's daily window: off unless ticked, and the zone starts as this browser's own.
  const [windowOn, setWindowOn] = useState(false);
  const [windowFrom, setWindowFrom] = useState("");
  const [windowUntil, setWindowUntil] = useState("");
  const [windowZone, setWindowZone] = useState(() => Intl.DateTimeFormat().resolvedOptions().timeZone ?? "");
  const serverRevision = useServerRevision();
  const [w, send] = useSend();
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);

  const shared = sharedAddresses(machines);
  const byId = new Map(machines.map((m) => [m.id, m]));
  const label = (id: string) => (byId.has(id) ? machineText(byId.get(id)!, shared) : "a machine");
  const workers = machines.filter((m) => m.role === "worker");
  const release = releases.find((r) => r.id === releaseChoice) ?? releases[0];
  // For every worker, the content is that of the release's machines that read worker.
  const chosen = who === "all" ? (release?.machines ?? []).map((m) => m.machine).filter((m) => workers.some((x) => x.id === m))
    : who === "some" ? workers.filter((m) => picked.has(m.id)).map((m) => m.id) : [];

  const { body, want } = useBodies();
  const composed = release === undefined ? undefined : composition(release, chosen, body);
  const rows = composed === undefined ? [] : listed(composed, chosen, body);
  const needed = [...(composed?.paths ?? []), ...rows.map((r) => revisionPath(r.id))].join("\n");
  useEffect(() => {
    want(needed === "" ? [] : needed.split("\n"));
  });
  const revision = (id: string) => body(revisionPath(id)) as Revision | null | undefined;

  const listedIds = rows.map((r) => r.id);
  // Profiles first, then fragments: the order the command sends.
  const content = [...listedIds.filter((id) => id.startsWith("prv_")), ...listedIds.filter((id) => !id.startsWith("prv_"))].filter((id) => ticked.has(id));
  const chosenContent = new Set(content);
  const failed = chosen.filter((m) => (composed?.of.get(m)?.failed.length ?? 0) > 0);
  const count = Number(days);
  const lasts = /^\d+$/.test(days) && count >= 1 && count <= 30 ? count : undefined;
  const until = lasts === undefined ? undefined : new Date(Date.now() + lasts * 86_400_000);
  // A window belongs to an apply-config rule: an adoption sends nothing to the machine.
  const windowed = ruleWindowOf(windowOn && operation === "apply-config", windowFrom, windowUntil, windowZone, serverRevision);
  const missing = operation === "" ? "choose a plan kind"
    : who === "" || (who === "some" && chosen.length === 0) ? "choose a machine"
    : composed?.pending === true ? "wait while what the release composes is read"
    : failed.length > 0 ? `what the release composes cannot be read for ${failed.map(label).join(", ")}. Open the page again to read it again`
    : content.length === 0 ? "tick at least one revision"
    : content.length > CONTENT_MAX ? `tick at most ${CONTENT_MAX} revisions (${content.length} are ticked)`
    : lasts === undefined ? "give 1 to 30 days"
    : windowed.kind === "problem" ? windowed.text.replace(/\.$/, "").replace(/^./, (c) => c.toLowerCase())
    : reason.trim() === "" ? "write a reason"
    : new TextEncoder().encode(reason).length > REASON_MAX ? `the reason must be at most ${REASON_MAX} bytes`
    : undefined;
  const reasonOff = mode === "recovery" ? RULE_RECOVERY_START : missing === undefined ? undefined : `To write the rule: ${missing}.`;

  const o = w?.outcome;
  const done = o?.kind === "done";
  const busy = (w !== undefined && !startsNew(writes, w)) || done;
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (reasonOff !== undefined || operation === "" || lasts === undefined || done) return;
    const body = { cluster, operation, ...(who === "all" ? { allWorkers: true } : { machines: chosen }), content, expiresInSeconds: lasts * 86_400, reason, ...(windowed.kind === "window" ? { window: windowed.window } : {}) };
    send({ method: "POST", path: "/approval-rules", body, resource: ruleListPath(cluster) });
  };
  const toggle = (set: (f: (was: ReadonlySet<string>) => ReadonlySet<string>) => void, id: string) =>
    set((was) => {
      const next = new Set(was);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  const tick = (ids: readonly string[]) => setTicked((was) => new Set([...was, ...ids]));
  const sentence = operation !== "" && lasts !== undefined && until !== undefined && composed?.pending === false && chosen.length > 0 && content.length > 0
    ? ruleSentence({ days: lasts, until, operation, machines: who === "all" ? null : chosen.map(label), cluster: clusterName, count: content.length, ...(windowed.kind === "window" ? { window: windowed.window } : {}) })
    : undefined;
  const refused = o?.kind === "refused" ? o : undefined;
  const notNames = refused?.status === 422 && refused.problem !== null
    ? namedIn(refused.problem.detail ?? "", (id) => (id.startsWith("mch_") ? (byId.has(id) ? label(id) : undefined) : revision(id) == null ? undefined : revisionText(id, revision(id))))
    : [];
  const radio = (name: string, value: string, checked: boolean, choose: () => void, text: ReactNode) => (
    <label><input type="radio" name={name} value={value} checked={checked} onChange={choose} disabled={busy} /> {text}</label>
  );
  return (
    <form onSubmit={submit} aria-label="Write a standing approval rule">
      <Panel title="1. Plan kind" label="Plan kind">
        <p>
          {radio("operation", "adopt", operation === "adopt", () => setOperation("adopt"), "Adopt a machine")}{" "}
          {radio("operation", "apply-config", operation === "apply-config", () => setOperation("apply-config"), "Apply without a reboot")}
        </p>
      </Panel>
      <Panel title="2. Machines" label="Machines">
        <p>
          {radio("machines", "all", who === "all", () => setWho("all"), "Every worker, one added later included")}{" "}
          {radio("machines", "some", who === "some", () => setWho("some"), "These workers:")}
        </p>
        {who === "some" && (
          <p>
            {workers.length === 0 ? "No machine of this cluster reads worker." : workers.map((m) => (
              <Group key={m.id}><label><input type="checkbox" name="machine" value={m.id} checked={picked.has(m.id)} onChange={() => toggle(setPicked, m.id)} disabled={busy} /> {label(m.id)}</label>{" "}</Group>
            ))}
          </p>
        )}
        <p>{RULE_ROLE_NOTE}</p>
      </Panel>
      <Panel title="3. Content, from release" label="Content">
        {release === undefined ? <Status>{RULE_NO_RELEASE}</Status> : (
          <p>
            <label>Release{" "}
              <select name="release" value={release.id} onChange={(e) => setRelease(e.target.value)} disabled={busy}>
                {releases.map((r, i) => <ReleaseOption key={r.id} r={r} newest={i === 0} />)}
              </select>
            </label>
          </p>
        )}
        {composed?.pending === true && <Status>Reading what the release composes.</Status>}
        {rows.length > 0 && (
          <Scroll label="Content offered">
            <Head cols={["Tick", "Kind", "Name", "Scope", "Saved", "Composed for"]} />
            <tbody>
              {rows.map((row) => (
                <ContentRow key={row.id} row={row} r={revision(row.id)} pin={row.pinnedBy === undefined ? undefined : revision(row.pinnedBy)}
                  machines={row.machines.map(label).join(", ")} ticked={ticked.has(row.id)} toggle={() => toggle(setTicked, row.id)} disabled={busy} />
              ))}
            </tbody>
          </Scroll>
        )}
        {chosen.length > 0 && composed !== undefined && (
          <>
            <p className="actions">
              {chosen.map((m) => (
                <Group key={m}><button type="button" className="outline" disabled={busy || composed.pending || composed.of.get(m)!.composed.length === 0} onClick={() => tick(composed.of.get(m)!.composed)}>Tick all that {label(m)} composes</button>{" "}</Group>
              ))}
              {/* While a read is in flight the list may be short: nothing is ticked in one press until it is whole. */}
              <button type="button" className="outline" disabled={busy || composed.pending || rows.length === 0} onClick={() => tick(listedIds)}>Tick all listed</button>
            </p>
            {!composed.pending && (
              <ul data-testid="rule-coverage">
                {chosen.map((m) => (
                  <li key={m}>{coverageLine(label(m), composed.of.get(m)!, chosenContent, (id) => {
                    const r = revision(id);
                    return r == null ? revisionWords(undefined) : `${revisionText(id, r)} (saved ${when(r.createdAt)})`;
                  })}</li>
                ))}
              </ul>
            )}
          </>
        )}
      </Panel>
      <Panel title="4. Expiry and reason" label="Expiry and reason">
        <p className="expiry-row">
          <label>Ends <input name="days" inputMode="numeric" autoComplete="off" size={3} value={days} onChange={(e) => setDays(e.target.value)} disabled={busy} /> days (1 to 30) after it is recorded</label>
          {until !== undefined && `: about ${utcMinute(until)}`}
        </p>
        {operation === "apply-config" && (
          <>
            <p><label><input type="checkbox" name="window-on" checked={windowOn} onChange={(e) => setWindowOn(e.target.checked)} disabled={busy} /> Commit the plans it approves only inside a daily window</label></p>
            {windowOn && (
              <p className="window-row">
                <label>From <input type="time" name="window-from" value={windowFrom} onChange={(e) => setWindowFrom(e.target.value)} disabled={busy} /></label>{" "}
                <label>until <input type="time" name="window-until" value={windowUntil} onChange={(e) => setWindowUntil(e.target.value)} disabled={busy} /></label>{" "}
                <label>in time zone <input name="window-zone" list="window-zones" autoComplete="off" value={windowZone} onChange={(e) => setWindowZone(e.target.value)} disabled={busy} /></label>
                <datalist id="window-zones">{ZONES.map((z) => <option key={z} value={z} />)}</datalist>
              </p>
            )}
            {windowOn && <p>An until before the from crosses midnight. {RULE_WINDOW_CHANGE}</p>}
          </>
        )}
        <p><label>Reason <input name="reason" autoComplete="off" value={reason} onChange={(e) => setReason(e.target.value)} disabled={busy} /></label></p>
      </Panel>
      <Panel title="5. What this records" label="What this records">
        {sentence === undefined ? <p>{RULE_SENTENCE_LATER}</p> : <p data-testid="rule-sentence">{sentence}</p>}
        <p><Action label="Write rule" needs={["warden"]} scope={{ cluster }} submit busy={busy || reasonOff !== undefined} /></p>
        {reasonOff !== undefined && !done && <p data-testid="rule-off">{reasonOff}</p>}
        <div ref={answer} tabIndex={-1} data-testid="rule-answer">
          <Result w={w} done={(data) => {
            const r = data as S["ApprovalRuleBody"];
            return <>Rule written. It ends {when(r.expiresAt)}. <Ref to={rulePath(r.id)}>Read the rule</Ref>.</>;
          }} />
          {refused?.status === 422 && <Status role="alert">{RULE_NOT_WRITTEN}</Status>}
          {notNames.length > 0 && <p data-testid="rule-refused-names">Named by the answer: {notNames.join(", ")}.</p>}
          {refused?.status === 404 && <Status role="alert">{RULE_NOT_FOUND}</Status>}
          {refused?.problem != null && codeOf(refused.problem) === "recovery-mode-active" && <Status role="alert">{RULE_RECOVERY_START}</Status>}
        </div>
      </Panel>
    </form>
  );
}

export function RuleNew({ id }: { id: string }) {
  const clusterName = useClusterShown(id);
  const [machines] = useList<Machine>("/machines", new URLSearchParams({ cluster: id }).toString(), true);
  const [releases] = useList<Release>("/releases", "", true);
  const noMachines = usePending(machines, "the cluster's machines");
  const noReleases = usePending(releases, "the releases");
  return (
    <>
      <PageHead heading={`Write a standing approval rule · cluster ${clusterName}`} where={inRules(id)} />
      <PageNote parts={[WRITE_RULE_NOTE]} />
      <p><Ref to={ruleListPath(id)}>Rules of this cluster</Ref></p>
      {machines.kind === "ok" && releases.kind === "ok"
        ? <Form cluster={id} clusterName={clusterName} machines={machines.data.items} releases={releasesOf(releases.data.items, id)} />
        : <>{noMachines}{noReleases}</>}
    </>
  );
}
