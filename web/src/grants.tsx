// The Grants pages (console pages §5.26; persistence and API §10.6, "Stored grants"): the list, one grant with Revoke
// grant, and the form that grants a role. The server judges roles, scopes and refusals. The pages show people and
// clusters by name and say what a write will record before its one press.

import { type FormEvent, Fragment as Group, type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import type { components } from "./api/v1";
import { NO_ASSIST, Result, startsNew, useSend, useWrites } from "./forms.tsx";
import { PageHead, Panel } from "./layout.tsx";
import { inSection } from "./where.tsx";
import { EmptyList, Head, Ref, Scroll, useItem, useList, usePending } from "./list.tsx";
import { Filter, Restarted } from "./machines.tsx";
import { PageNote } from "./page-note.tsx";
import { REASON_MAX, reasonProblem } from "./plan.tsx";
import { Who } from "./principals.tsx";
import { codeOf } from "./problems.tsx";
import { ClusterName } from "./rules.tsx";
import { safeSentence, safeText, safeWord } from "./safe.ts";
import { Action, useFocusOn, useRoles } from "./shell.tsx";
import { Status, when } from "./states.tsx";
import { ADMIN_ON_INSTALLATION, GRANT_ENDED, GRANT_INCOMPLETE, GRANT_NOT_FOUND, GRANT_NOT_WRITTEN, GRANT_PERSON_MISSING, GRANTS_NEED_ADMIN, GRANTS_NOTE, NAME_NOT_SHOWN, NO_GRANT, NO_GRANT_MATCHES, notConfirmable, REVOKE_GRANT } from "./words.ts";

type S = components["schemas"];
type Grant = S["GrantBody"];
type Cluster = S["ClusterBody"];
type Role = S["GrantInput"]["role"];

const enc = encodeURIComponent;
const grantPath = (id: string) => `/grants/${enc(id)}`;

const STATES = [["active", "Active"], ["revoked", "Revoked"], ["subject-revoked", "Subject revoked"], ["earlier-epoch", "Earlier epoch"]] as const;
const stateText = (state: string) => STATES.find(([v]) => v === state)?.[1] ?? safeWord(state);
const ROLES: readonly Role[] = ["viewer", "author", "publisher", "warden", "admin"];
const CLUSTERS_MAX = 256;
// What the command line confirms (cmd/bronzewardctl, `confirmable`): printable ASCII with no space at either end, so
// that the sentence before the press names what is sent.
const CONFIRMABLE = /^[\x21-\x7e]([\x20-\x7e]*[\x21-\x7e])?$/;

// The route's floor is `viewer`, the page's `admin`: it names people and where each holds a role. The server's own
// check stays the boundary.
function AdminOnly({ heading, children }: { heading: string; children: ReactNode }) {
  if (useRoles().includes("admin")) return children;
  return <><PageHead heading={heading} /><Status role="alert">{GRANTS_NEED_ADMIN}</Status></>;
}

// Where a role is held, as the command line says it after "on".
const Scope = ({ installation, clusters }: { installation: boolean; clusters: readonly string[] }) =>
  installation ? <>the whole installation</> : (
    <>{clusters.length === 1 ? "cluster" : "clusters"} {clusters.map((c, i) => <Group key={c}>{i > 0 && ", "}<ClusterName id={c} /></Group>)}</>
  );
const scopeOf = (g: Grant) => <Scope installation={g.installation} clusters={g.clusters ?? []} />;

const StateBadge = ({ state }: { state: string }) => <span className={state === "active" ? "badge" : "badge ended"}>{stateText(state)}</span>;

const COLUMNS = ["State", "Role", "Person", "Scope", "Reason", "Granted"];

function GrantRow({ g }: { g: Grant }) {
  return (
    <tr>
      <th scope="row"><StateBadge state={g.state} /></th>
      <td>{safeWord(g.role)}</td>
      <td><Who id={g.principal} /></td>
      <td>{scopeOf(g)}</td>
      <td>{safeSentence(g.reason)}</td>
      <td>{when(g.at)} <Ref to={grantPath(g.id)} label={`Open the ${stateText(g.state)?.toLowerCase()} grant of ${safeWord(g.role)}`}>▸</Ref></td>
    </tr>
  );
}

const GrantRole = () => <Ref to="/grants/new" button="filled">Grant a role</Ref>;

// Every grant, every page of them in the server's order; the state filter is the page's own, in its query.
function List({ query, go }: { query: string; go: (to: string) => void }) {
  const state = STATES.find(([v]) => v === new URLSearchParams(query).get("state"))?.[0] ?? "";
  const [list] = useList<Grant>("/grants", "", true);
  let body = usePending(list, "grants");
  if (list.kind === "ok") {
    const all = list.data.items;
    const shown = state === "" ? all : all.filter((g) => g.state === state);
    body = all.length === 0 ? <EmptyList list={list.data} text={NO_GRANT} /> : (
      <>
        <Restarted list={list.data} />
        {shown.length === 0 ? <Status>{NO_GRANT_MATCHES}</Status> : (
          <Scroll label="Grants">
            <Head cols={COLUMNS} />
            <tbody>{shown.map((g) => <GrantRow key={g.id} g={g} />)}</tbody>
          </Scroll>
        )}
        <p>Showing {shown.length} of {all.length}.</p>
      </>
    );
  }
  return (
    <>
      <PageHead heading="Grants" actions={<GrantRole />} />
      <PageNote parts={[GRANTS_NOTE]} />
      <Panel title="Grants" label="The grant list">
        <div className="toolbar">
          <Filter label="State:" value={state} options={STATES} onChange={(v) => go(v === "" ? "/grants" : `/grants?${new URLSearchParams({ state: v })}`)} />
        </div>
        {body}
      </Panel>
    </>
  );
}

export const GrantList = (p: { query: string; go: (to: string) => void }) => <AdminOnly heading="Grants"><List {...p} /></AdminOnly>;

function Fields({ g }: { g: Grant }) {
  const e = g.end;
  const rows: readonly (readonly [string, ReactNode])[] = [
    ["State", g.state === "earlier-epoch" ? `${stateText(g.state)}: ended by a recovery entry of an earlier version` : stateText(g.state)], ["Person",<Who id={g.principal} />], ["Role", safeWord(g.role)], ["Scope", scopeOf(g)], ["Reason", safeSentence(g.reason)],
    ["Granted by", <><Who id={g.grantedBy} />{g.grantedRole === null ? ", with the server's grant-admin tool" : ` (${safeWord(g.grantedRole)})`}</>],
    ["Granted", when(g.at)],
    ["End", e === null ? "none" : <>by <Who id={e.revokedBy} /> ({safeWord(e.role)}), {when(e.at)}: {safeSentence(e.reason)}</>],
  ];
  return (
    <Panel title="Details">
      <dl>{rows.map(([k, v]) => <Group key={k}><dt>{k}</dt><dd>{v}</dd></Group>)}</dl>
    </Panel>
  );
}

// [Revoke grant]: offered while the grant can be revoked, that is while it reads active or subject-revoked; a required
// reason, what the press records, and one press. The answer keeps one place in the tree, so the reread that removes the
// form leaves it.
function Revoke({ g, current, reread }: { g: Grant; current: boolean; reread: () => void }) {
  const writes = useWrites()!;
  const [note, setNote] = useState<string | undefined>();
  const [w, send] = useSend();
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  const o = w?.outcome;
  const done = o?.kind === "done";
  const refused = o?.kind === "refused" ? o : undefined;
  // A 409 conflict that names a request is about the write's key, not about the grant.
  const ended = refused?.status === 409 && refused.problem !== null && codeOf(refused.problem) === "conflict" && refused.problem["request"] === undefined;
  useEffect(() => {
    if (done || ended) reread();
  }, [done, ended, reread]);
  const recorded = (data: unknown) => {
    const x = data as S["GrantRevocationBody"];
    return <>Revocation recorded by <Who id={x.revokedBy} /> ({safeWord(x.role)}).</>;
  };
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const reason = String(new FormData(e.currentTarget).get("reason") ?? "");
    const bad = reasonProblem(reason);
    setNote(bad);
    if (bad === undefined && !done) send({ method: "POST", path: `${grantPath(g.id)}/revocations`, body: { reason }, resource: grantPath(g.id) });
  };
  const busy = (w !== undefined && !startsNew(writes, w)) || done;
  return (
    <>
      {current && (g.state === "active" || g.state === "subject-revoked") && (
        <Panel title="Revoke" label="Revocation">
          <form onSubmit={submit} aria-label="Revoke grant">
            <p><label>Reason (at most {REASON_MAX} bytes) <input name="reason" autoComplete="off" disabled={busy} /></label></p>
            <p>{REVOKE_GRANT}</p>
            {/* A warden or admin grant takes its subject's standing approval rules with it (§10.6). */}
            {(g.role === "warden" || g.role === "admin") && (
              <p>Revoking this {g.role} grant also ends each standing approval rule this person wrote, unexpired and not yet ended, on {g.installation ? "every cluster" : scopeOf(g)}, even where a group mapping or another grant still gives the role.</p>
            )}
            <p><Action label="Revoke grant" variant="destructive" needs={["admin"]} scope="installation" submit busy={busy} /></p>
            {note !== undefined && <p role="alert" data-testid="revoke-input">{note}</p>}
          </form>
        </Panel>
      )}
      <div ref={answer} tabIndex={-1} data-testid="revoke-answer">
        {ended ? <Status testid="revoke-ended" role="alert">{GRANT_ENDED}</Status> : <Result w={w} done={recorded} />}
      </div>
    </>
  );
}

function Item({ id }: { id: string }) {
  const [n, setN] = useState(0);
  const reread = useCallback(() => setN((x) => x + 1), []);
  const item = useItem<Grant>(grantPath(id), undefined, n);
  const pending = usePending(item, "the grant");
  // A grant's role and person never change, so the heading and a write's receipt stand on the last read where the read
  // after the write is refused. Its state, details and form do not: the write made them untrue.
  const last = useRef<Grant>(undefined);
  const now = item.kind === "ok" ? item.data : undefined;
  if (now !== undefined) last.current = now;
  const g = now ?? (n > 0 ? last.current : undefined);
  return (
    <>
      <PageHead heading={g === undefined ? "Grant" : <>Grant of {safeWord(g.role)} to <Who id={g.principal} /></>} where={inSection("/grants")}>
        {now !== undefined && <p><StateBadge state={now.state} /></p>}
      </PageHead>
      <p><Ref to="/grants">All grants</Ref></p>
      {pending}
      {item.kind === "refused" && item.status === 404 && <Status role="alert">{GRANT_NOT_FOUND}</Status>}
      {now !== undefined && <Fields g={now} />}
      {g !== undefined && <Revoke g={g} current={now !== undefined} reread={reread} />}
    </>
  );
}

export const GrantItem = ({ id }: { id: string }) => <AdminOnly heading="Grant"><Item id={id} /></AdminOnly>;

// The form that grants a role (POST /grants). The person is named by issuer and subject, the one form the route takes.
function New() {
  const writes = useWrites()!;
  const identity = useItem<S["IdentityBody"]>("/identity");
  const [clusters] = useList<Cluster>("/clusters", "", true);
  const unreadClusters = usePending(clusters, "clusters");
  // Undefined until typed: the signed-in person's own issuer, which is the configured one, stands until then.
  const [typedIssuer, setIssuer] = useState<string | undefined>();
  const issuer = typedIssuer ?? (identity.kind === "ok" ? identity.data.issuer ?? "" : "");
  const [subject, setSubject] = useState("");
  const [role, setRole] = useState<Role | "">("");
  const [scope, setScope] = useState<"installation" | "clusters" | "">("");
  const [chosen, setChosen] = useState<readonly string[]>([]);
  const [reason, setReason] = useState("");
  const [note, setNote] = useState<string | undefined>();
  const [w, send] = useSend();
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  const listed = clusters.kind === "ok" ? clusters.data.items : [];
  // The chosen rows of the list: what is sent and what the sentence says come from the same ones.
  const rows = listed.filter((c) => chosen.includes(c.id));
  const named = rows.map((c) => c.id);
  // Cluster names are not unique, so the endpoint tells two of one name apart.
  const label = (c: Cluster) => <span className="exact">{safeText(c.name) ?? <>a cluster {NAME_NOT_SHOWN}</>} ({safeText(c.endpoint) ?? NAME_NOT_SHOWN})</span>;
  const problem = (): string | undefined => {
    if (issuer === "" || subject === "") return GRANT_PERSON_MISSING;
    if (!CONFIRMABLE.test(issuer)) return notConfirmable("issuer");
    if (!CONFIRMABLE.test(subject)) return notConfirmable("subject");
    if (role === "") return "Choose a role.";
    if (scope === "") return "Choose a scope.";
    if (scope === "clusters" && named.length === 0) return "Choose at least one cluster.";
    if (scope === "clusters" && named.length > CLUSTERS_MAX) return `Choose at most ${CLUSTERS_MAX} clusters.`;
    return reasonProblem(reason);
  };
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const bad = problem();
    setNote(bad);
    if (bad !== undefined) return;
    const where = scope === "installation" ? { installation: true } : { clusters: named };
    send({ method: "POST", path: "/grants", body: { subject: { issuer, subject }, role, ...where, reason }, resource: "/grants" });
  };
  const chooseRole = (r: Role | "") => {
    setRole(r);
    if (r === "admin" && scope === "clusters") setScope("");
  };
  const busy = w !== undefined && !startsNew(writes, w);
  const done = (data: unknown) => {
    const g = data as Grant;
    return <>Granted: <Who id={g.principal} /> holds {safeWord(g.role)} on {scopeOf(g)}. <Ref to={grantPath(g.id)}>Read the grant</Ref>.</>;
  };
  const complete = problem() === undefined;
  return (
    <>
      <PageHead heading="Grant a role" where={inSection("/grants")} />
      <p><Ref to="/grants">All grants</Ref></p>
      <Panel title="The grant">
        <form onSubmit={submit} aria-label="Grant a role">
          <p><label>Issuer <input name="issuer" type="text" {...NO_ASSIST} value={issuer} disabled={busy} onChange={(e) => setIssuer(e.target.value)} /></label></p>
          <p><label>Subject <input name="subject" type="text" {...NO_ASSIST} value={subject} disabled={busy} onChange={(e) => setSubject(e.target.value)} /></label></p>
          <p>As the identity provider names the person; they need not have signed in.</p>
          <p>
            <label>Role{" "}
              <select name="role" value={role} disabled={busy} onChange={(e) => chooseRole(e.target.value as Role | "")}>
                <option value="">choose a role</option>
                {ROLES.map((r) => <option key={r} value={r}>{r}</option>)}
              </select>
            </label>
          </p>
          <fieldset disabled={busy}>
            <legend>Scope</legend>
            <p><label><input type="radio" name="scope" value="installation" checked={scope === "installation"} onChange={() => setScope("installation")} /> The whole installation</label></p>
            <p><label><input type="radio" name="scope" value="clusters" checked={scope === "clusters"} disabled={role === "admin"} onChange={() => setScope("clusters")} /> Named clusters</label></p>
            {role === "admin" && <p>{ADMIN_ON_INSTALLATION}</p>}
            {scope === "clusters" && (
              <>
                {unreadClusters}
                {listed.map((c) => (
                  <p key={c.id}>
                    <label>
                      <input type="checkbox" name="cluster" value={c.id} checked={chosen.includes(c.id)} onChange={(e) => setChosen(e.target.checked ? [...chosen, c.id] : chosen.filter((x) => x !== c.id))} />{" "}
                      {label(c)}
                    </label>
                  </p>
                ))}
              </>
            )}
          </fieldset>
          <p><label>Reason (at most {REASON_MAX} bytes) <input name="reason" type="text" autoComplete="off" value={reason} disabled={busy} onChange={(e) => setReason(e.target.value)} /></label></p>
          {complete ? (
            <p data-testid="grant-sentence">
              Grant {role} to the subject <span className="exact">{subject}</span> of the issuer <span className="exact">{issuer}</span> on{" "}
              {scope === "installation" ? "the whole installation" : <>{rows.length === 1 ? "cluster" : "clusters"} {rows.map((c, i) => <Group key={c.id}>{i > 0 && ", "}{label(c)}</Group>)}</>}.<br />
              {/* The operator's own text, whole and as typed, so that it is what is recorded. */}
              Reason: <span className="exact">{reason}</span>
            </p>
          ) : <p>{GRANT_INCOMPLETE}</p>}
          <p><Action label="Grant role" needs={["admin"]} scope="installation" submit busy={busy} /></p>
          {note !== undefined && <p role="alert" data-testid="grant-input">{note}</p>}
        </form>
        <div ref={answer} tabIndex={-1} data-testid="grant-answer">
          <Result w={w} done={done} />
          {w?.outcome?.kind === "refused" && <Status>{GRANT_NOT_WRITTEN}</Status>}
        </div>
      </Panel>
    </>
  );
}

export const GrantNew = () => <AdminOnly heading="Grant a role"><New /></AdminOnly>;
