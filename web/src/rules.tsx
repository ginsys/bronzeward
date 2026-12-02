// A cluster's standing approval rules and one rule's page (operator experience §5.10, wireframe W12; client contracts
// §3.2, "Writing, reading and revoking rules"). Everything a person reads is by name; where a read gives no name, the
// identifier is shown and the failure said. A state, plan kind or end cause the client does not know is shown as
// received. Writing a rule is its own page (rule-new.tsx), which the list opens.

import { type FormEvent, Fragment as Group, type ReactNode, useCallback, useEffect, useId, useRef, useState } from "react";
import type { components } from "./api/v1";
import { Result, startsNew, useSend, useWrites } from "./forms.tsx";
import { PageHead, Panel } from "./layout.tsx";
import { PageNote } from "./page-note.tsx";
import { Detail, EmptyList, Head, Id, IdentifierText, Ref, Scroll, short, useItem, useList, usePending, viewOf } from "./list.tsx";
import { Filter, Restarted } from "./machines.tsx";
import { REASON_MAX, reasonProblem } from "./plan.tsx";
import { Who } from "./principals.tsx";
import { codeOf } from "./problems.tsx";
import { rulePath, ruleListPath, ruleNewPath } from "./rule-paths.ts";
import { safeSentence, safeText, safeWord } from "./safe.ts";
import { Action, useFocusOn, useGate, useRecoveryState } from "./shell.tsx";
import { Status, when } from "./states.tsx";
import { savedTitle } from "./titles.ts";
import { MachineById, useBody } from "./titles.tsx";
import { NAME_NOT_READ, NAME_NOT_SHOWN, NO_RULE, NO_RULE_MATCHES, REVOKE_RULE, RULE_ENDED, RULE_NOT_FOUND, RULE_NOT_WRITTEN, RULE_RECOVERY_START, RULES_NOTE, revisionWords, WRITE_A_RULE } from "./words.ts";

type S = components["schemas"];
type Rule = S["ApprovalRuleBody"];
type Revision = { cluster: string | null; name: string; number?: number; author: string; createdAt: string };

const enc = encodeURIComponent;

const STATES = [["active", "Active"], ["expired", "Expired"], ["revoked", "Revoked"], ["earlier-epoch", "Earlier epoch"]] as const;
const stateText = (state: string) => STATES.find(([v]) => v === state)?.[1] ?? safeWord(state);
const planKind = (operation: string) => (operation === "adopt" ? "Adopt a machine" : operation === "apply-config" ? "Apply without a reboot" : safeWord(operation));

const Unread = ({ id }: { id: string }) => <><IdentifierText id={id} /> {NAME_NOT_READ}</>;
// A name a read gave, or the identifier where the name is not safe to show.
const given = (id: string, name: string): ReactNode => safeText(name) ?? <><IdentifierText id={id} /> {NAME_NOT_SHOWN}</>;

function ClusterName({ id }: { id: string }) {
  const c = useBody<S["ClusterBody"]>(`/clusters/${enc(id)}`);
  if (c === null) return <Unread id={id} />;
  return c === undefined ? <IdentifierText id={id} /> : <span title={id}>{given(id, c.name)}</span>;
}

// A name that is a link stays that one link whatever its read answers, so a person's focus on it stays: a failure is
// said after it, never in its place.
const unread = (body: unknown) => body === null && ` ${NAME_NOT_READ}`;

function MachineName({ id }: { id: string }) {
  const body = useBody<S["MachineBody"]>(`/machines/${enc(id)}`);
  return <><MachineById id={id} held={{ body }} />{unread(body)}</>;
}

const Person = ({ id }: { id: string }) => <Who id={id} said />;

const REVISIONS: Record<string, string> = { "profile-revisions": "profile", "fragment-revisions": "fragment" };
const kindOf = (id: string) => REVISIONS[viewOf(id) ?? ""] ?? "revision";
const useRevision = (id: string) => useBody<Revision>(REVISIONS[viewOf(id) ?? ""] === undefined ? undefined : `/${viewOf(id)}/${enc(id)}`);

// A revision in a list: what it is, its name, its number and when it was saved, as the draft page names one.
function RevisionName({ id }: { id: string }) {
  const r = useRevision(id);
  return <><Id id={id} text={r == null ? revisionWords(undefined) : savedTitle(`${kindOf(id)} ${safeText(r.name) ?? NAME_NOT_SHOWN} ${revisionWords(r.number)}`, r.createdAt)} />{unread(r)}</>;
}

const MachineNames = ({ r }: { r: Rule }) =>
  r.allWorkers ? "every worker" : (r.machines ?? []).map((m, i) => <Group key={m}>{i > 0 && ", "}<MachineName id={m} /></Group>);

// How a rule ended (§5.10's table). An end recorded is shown whatever the state; a cause not known, as received.
function RuleEnd({ r }: { r: Rule }) {
  const e = r.end;
  if (e !== null) {
    const cause: string = e.cause;
    if (cause === "revocation") {
      return <>by {e.revokedBy === null ? "a warden" : <Person id={e.revokedBy} />}{e.role !== null && ` (${safeWord(e.role)})`}, {when(e.at)}{e.reason !== null && `: ${safeSentence(e.reason)}`}</>;
    }
    const said = cause === "author-role-lost" ? "its author no longer holds warden" : cause === "author-grant-revoked" ? "a grant to its author was revoked" : safeWord(cause);
    return <>{said}, {when(e.at)}</>;
  }
  const state: string = r.state;
  if (state === "expired") return <>expired {when(r.expiresAt)}</>;
  if (state === "revoked") return "its author's access was revoked or is denied";
  if (state === "earlier-epoch") return "written before the recovery; write a new rule";
  return "none";
}

// Only an active rule approves a plan: every other state, one not known included, is drawn apart from it.
const StateBadge = ({ state }: { state: string }) => <span className={state === "active" ? "badge" : "badge ended"}>{stateText(state)}</span>;

// [Write a rule]: a link to the form, or, where the role or the server's start does not allow it, the same words as a
// disabled button with the reason. The server's refusal stays authoritative.
function WriteRule({ cluster }: { cluster: string }) {
  const gate = useGate(["warden"]);
  const { mode } = useRecoveryState();
  const reason = mode === "recovery" ? RULE_RECOVERY_START : gate;
  const why = useId();
  if (reason === undefined) return <Ref to={ruleNewPath(cluster)} id={cluster} button="filled">{WRITE_A_RULE}</Ref>;
  return <span><button type="button" disabled aria-describedby={why}>{WRITE_A_RULE}</button><span id={why}> {reason}</span></span>;
}

const COLUMNS = ["State", "Plan kind", "Machines", "Approved content", "Author", "Expires", "End"];

function RuleRow({ r }: { r: Rule }) {
  return (
    <tr>
      <th scope="row"><StateBadge state={r.state} /></th>
      <td>{planKind(r.operation)}</td>
      <td><MachineNames r={r} /></td>
      <td>
        {r.content.map((c, i) => <Group key={c}>{i > 0 && "; "}<RevisionName id={c} /></Group>)}{" "}
        <Ref to={rulePath(r.id)} id={r.id} label={`Open rule ${short(r.id)}`}>▸</Ref>
      </td>
      <td><Person id={r.author} /></td>
      <td>{when(r.expiresAt)}</td>
      <td><RuleEnd r={r} /></td>
    </tr>
  );
}

const NotFound = ({ status }: { status: number | undefined }) => (status === 404 ? <Status role="alert">{RULE_NOT_FOUND}</Status> : null);

// A cluster's rules, every page of them in the server's order; the state filter is the page's own, in its query.
export function RuleList({ id, query, go }: { id: string; query: string; go: (to: string) => void }) {
  const state = STATES.find(([v]) => v === new URLSearchParams(query).get("state"))?.[0] ?? "";
  const [list] = useList<Rule>("/approval-rules", new URLSearchParams({ cluster: id }).toString(), true);
  let body = usePending(list, "standing approval rules");
  if (list.kind === "ok") {
    const all = list.data.items;
    const shown = state === "" ? all : all.filter((r) => r.state === state);
    body = all.length === 0 ? <><EmptyList list={list.data} text={NO_RULE} /><p><WriteRule cluster={id} /></p></> : (
      <>
        <Restarted list={list.data} />
        {shown.length === 0 ? <Status>{NO_RULE_MATCHES}</Status> : (
          <Scroll label="Standing approval rules">
            <Head cols={COLUMNS} />
            <tbody>{shown.map((r) => <RuleRow key={r.id} r={r} />)}</tbody>
          </Scroll>
        )}
        <p>Showing {shown.length} of {all.length}.</p>
      </>
    );
  }
  return (
    <>
      <PageHead heading={<>Standing approval rules · cluster <ClusterName id={id} /></>} actions={<WriteRule cluster={id} />} />
      {/* Shown whole: both of its sentences are what the page must say (§5.10), so neither goes behind a disclosure. */}
      <PageNote parts={[RULES_NOTE]} />
      <p><Ref to={`/clusters/${enc(id)}`} id={id}>Back to the cluster</Ref></p>
      <Panel title="Rules" label="The rule list">
        <div className="toolbar">
          <Filter label="State:" value={state} options={STATES} onChange={(v) => go(v === "" ? ruleListPath(id) : `${ruleListPath(id)}?${new URLSearchParams({ state: v })}`)} />
        </div>
        {body}
        <NotFound status={list.kind === "refused" ? list.status : undefined} />
      </Panel>
    </>
  );
}

function ContentRow({ id }: { id: string }) {
  const r = useRevision(id);
  const without = r === null ? "not read" : "being read";
  return (
    <tr>
      <th scope="row">{kindOf(id)}</th>
      <td><Id id={id} text={r == null ? revisionWords(undefined) : <>{safeText(r.name) ?? NAME_NOT_SHOWN} {revisionWords(r.number)}</>} />{unread(r)}</td>
      <td>{r == null ? without : r.cluster === null ? "shared" : "cluster's own"}</td>
      <td>{r == null ? without : <>{when(r.createdAt)} by <Person id={r.author} /></>}</td>
    </tr>
  );
}

const codes = (ids: readonly string[]) => ids.map((i) => <Group key={i}><code>{i}</code> </Group>);

function RuleFields({ r }: { r: Rule }) {
  const rows: readonly (readonly [string, ReactNode])[] = [
    ["State", stateText(r.state)], ["Cluster", <ClusterName id={r.cluster} />], ["Plan kind", planKind(r.operation)], ["Machines", <MachineNames r={r} />],
    ["Expires", when(r.expiresAt)], ["Reason", safeSentence(r.reason)], ["Author", <><Person id={r.author} /> ({safeWord(r.role)})</>],
    ["Written", when(r.at)], ["Epoch", safeWord(r.epoch)], ["End", <RuleEnd r={r} />],
  ];
  return (
    <>
      <Panel title="Details">
        <dl>{rows.map(([k, v]) => <Group key={k}><dt>{k}</dt><dd>{v}</dd></Group>)}</dl>
      </Panel>
      <Panel title="Approved content" label="The approved content">
        <Scroll label="Approved revisions">
          <Head cols={["Kind", "Name", "Scope", "Saved"]} />
          <tbody>{r.content.map((c) => <ContentRow key={c} id={c} />)}</tbody>
        </Scroll>
        <details className="about identifiers">
          <summary>Identifiers</summary>
          <dl>
            <dt>Rule</dt><dd><code>{r.id}</code></dd>
            <dt>Cluster</dt><dd><code>{r.cluster}</code></dd>
            <dt>Content</dt><dd>{codes(r.content)}</dd>
            <dt>Machines</dt><dd>{r.machines === null ? "every worker" : codes(r.machines)}</dd>
            <dt>Author</dt><dd><code>{r.author}</code></dd>
            <dt>Act</dt><dd><code>{r.act}</code></dd>
            {r.end?.revokedBy != null && <><dt>Revoked by</dt><dd><code>{r.end.revokedBy}</code></dd></>}
            {r.end?.act != null && <><dt>Revocation act</dt><dd><code>{r.end.act}</code></dd></>}
          </dl>
        </details>
      </Panel>
    </>
  );
}

// [Revoke rule]: offered while no end is recorded, whatever the state; a required reason, the sentence that says what
// it records, and one press. The answer keeps one place in the tree, so the reread that removes the form leaves it.
function Revoke({ r, reread }: { r: Rule; reread: () => void }) {
  const writes = useWrites()!;
  const [note, setNote] = useState<string | undefined>();
  const [w, send] = useSend();
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  const o = w?.outcome;
  const done = o?.kind === "done";
  const refused = o?.kind === "refused" ? o : undefined;
  // A 409 conflict that names a request is about the write's key, not about the rule.
  const ended = refused?.status === 409 && refused.problem !== null && codeOf(refused.problem) === "conflict" && refused.problem["request"] === undefined;
  useEffect(() => {
    if (done || ended) reread();
  }, [done, ended, reread]);
  const recorded = (data: unknown) => {
    const x = data as S["ApprovalRuleRevocationBody"];
    return <>Revocation recorded by <Person id={x.revokedBy} /> ({safeWord(x.role)}).</>;
  };
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const reason = String(new FormData(e.currentTarget).get("reason") ?? "");
    const bad = reasonProblem(reason);
    setNote(bad);
    if (bad === undefined && !done) send({ method: "POST", path: `/approval-rules/${enc(r.id)}/revocations`, body: { reason }, resource: rulePath(r.id) });
  };
  const busy = (w !== undefined && !startsNew(writes, w)) || done;
  return (
    <>
      {r.end === null && (
        <Panel title="Revoke" label="Revocation">
          <form onSubmit={submit} aria-label="Revoke rule">
            <p><label>Reason (at most {REASON_MAX} bytes) <input name="reason" autoComplete="off" disabled={busy} /></label></p>
            <p>{REVOKE_RULE}</p>
            <p><Action label="Revoke rule" variant="destructive" needs={["warden"]} submit busy={busy} /></p>
            {note !== undefined && <p role="alert" data-testid="revoke-input">{note}</p>}
          </form>
        </Panel>
      )}
      <div ref={answer} tabIndex={-1} data-testid="revoke-answer">
        {ended ? <Status testid="revoke-ended" role="alert">{RULE_ENDED}</Status> : <Result w={w} done={recorded} />}
        {refused?.status === 422 && <Status role="alert">{RULE_NOT_WRITTEN}</Status>}
        <NotFound status={refused?.status} />
      </div>
    </>
  );
}

export function RuleItem({ id }: { id: string }) {
  const [n, setN] = useState(0);
  const reread = useCallback(() => setN((x) => x + 1), []);
  const item = useItem<Rule>(`/approval-rules/${enc(id)}`, undefined, n);
  const pending = usePending(item, "the rule");
  const r = item.kind === "ok" ? item.data : undefined;
  return (
    <>
      <PageHead heading={r === undefined ? `Standing approval rule ${short(id)}` : <>Standing approval rule · cluster <ClusterName id={r.cluster} /></>}>
        {r !== undefined && (
          <p><StateBadge state={r.state} />{r.state === "active" && <> approves fitting plans until {when(r.expiresAt)}</>}</p>
        )}
        <Detail id={id} secondary />
      </PageHead>
      {r === undefined ? (
        <>
          {pending}
          <NotFound status={item.kind === "refused" ? item.status : undefined} />
        </>
      ) : (
        <>
          <p><Ref to={ruleListPath(r.cluster)} id={r.cluster}>Rules of this cluster</Ref></p>
          <RuleFields r={r} />
          <Revoke r={r} reread={reread} />
        </>
      )}
    </>
  );
}
