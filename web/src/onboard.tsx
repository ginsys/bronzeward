// The Connect a cluster page (ginsys/bronzeward#1001): choose a talosconfig and name the cluster, read the cluster
// the file names, confirm its Kubernetes endpoint, and let the steps of onboard.ts record it, supply the
// first key and import each machine. The file is read in the page, cut to one context in memory, and sent
// only as that cut: to the discovery and to the first key. It is never stored, logged or shown, and the
// page's copy ends with the first key's write (onboard.ts).

import { type FormEvent, useEffect, useRef, useState } from "react";
import type { components } from "./api/v1";
import { firstSentence, Note, PageHead, Panel } from "./layout.tsx";
import { useList, useReads, Ref, Scroll, useSettled } from "./list.tsx";
import { type Discovery, type Env, endpointNote, fileRefusal, isAddress, type Line, pressOnboarding, type Plan, discoverCluster, readable, type Reference,sender, stoppedSentence, undecided } from "./onboard.ts";
import { RequestRef } from "./problems.tsx";
import { Action, KEPT_PAGE, useGate, type Variant } from "./shell.tsx";
import { inSection } from "./where.tsx";
import { MachineById, Named } from "./titles.tsx";
import { safeText, safeWord } from "./safe.ts";
import { useUnsaved, useWrites } from "./forms.tsx";
import { CONNECT_A_CLUSTER, CONNECT_NOTE, CONNECT_STEP_ONE, CONNECT_STEP_TWO, CONNECT_THIS_CLUSTER, THIS_CLUSTER } from "./words.ts";

type Cluster = components["schemas"]["ClusterBody"];

const HELD = "the talosconfig chosen for onboarding";

// What a finished run says: the cluster's page shows where each machine stands (docs/design/console-pages.md §5.2, §5.3), so the
// sentence points there and claims nothing of what comes next: the page reads current state and may name no step. A run that
// recorded no cluster has no page to point at.
export function Onboarded({ draft, cluster }: { draft: string; cluster: string | undefined }) {
  return (
    <>
      Onboarded. {cluster !== undefined && <><Ref to={`/clusters/${encodeURIComponent(cluster)}`}>Open the cluster</Ref> to see where its machines stand. </>}
      Review what was imported in the draft <Named id={draft} />, or <Ref to="/machines">see the machines</Ref>.
    </>
  );
}

export const OnboardClusterAction = ({ variant }: { variant?: Variant } = {}) => {
  const { go } = useReads();
  return <Action label={CONNECT_A_CLUSTER} needs={["warden"]} scope="installation" onClick={() => go("/clusters/onboard")} {...(variant !== undefined && { variant })} />;
};

// The form of the confirm screen, which a member's address choice belongs to though the table sits beside it.
const RECORD_FORM = "onboard-record";

// One member of the discovered cluster. The address is not a server-set word (A8 rule 6 names it as not covered).
// A member whose own address the discovery could not tell from one the members share shows a select instead, with no
// address preselected: every listed address, and whether it answered as this member. `choose` records the person's
// choice, which the press then records the machine at.
export const MemberRow = ({ m, choose, chosen }: { m: Discovery["members"][number]; choose?: (nodeId: string, address: string) => void; chosen?: string | undefined }) => (
  <tr>
    <td>{safeWord(m.hostname)}</td><td>{safeWord(m.role)}</td>
    <td>
      {m.addressUncertain && choose !== undefined
        ? (
          <select aria-label={`Address of ${safeWord(m.hostname === "" ? m.nodeId : m.hostname)}`} data-testid="onboard-address" name={`address:${m.nodeId}`} form={RECORD_FORM} required defaultValue={chosen ?? ""} onChange={(e) => choose(m.nodeId, e.currentTarget.value)}>
            <option value="" disabled>Choose its address</option>
            {m.addresses.map((a) => <option key={a.address} value={a.address}>{a.address} ({a.answered ? "answered as this member" : "did not answer"})</option>)}
          </select>
        )
        : m.address}
    </td>
    <td>{safeWord(m.platform)}</td><td>{m.answered ? "yes" : "no"}</td>
  </tr>
);

// A Talos cluster ID as the server records it, in the standard base64 alphabet. A node of an older Talos reports the
// URL-safe one, and a discovery answers it as reported (internal/clusterid).
const recordedSpelling = (id: string) => id.replaceAll("-", "+").replaceAll("_", "/");

// The second screen: what the read found, the Kubernetes endpoint, and the one press that records the cluster.
export const ConfirmScreen = ({ p, busy, onSubmit }: { p: Plan; busy: boolean; onSubmit: (e: FormEvent<HTMLFormElement>) => void }) => {
  // Whether the cluster is recorded already (ginsys/bronzeward#1302). The list only changes the words: until it
  // answers, or where it fails, the screen is the one for a new cluster, and the press's own lines say what it found.
  // The link takes its name from the list too, so it never depends on a second read.
  const [clusters] = useList<Cluster>("/clusters", "", true);
  const recorded = clusters.kind === "ok" ? clusters.data.items.find((c) => c.talosClusterId === recordedSpelling(p.found.clusterId)) : undefined;
  return (
    <Panel title={CONNECT_STEP_TWO}>
      <p data-testid="onboard-found">
        Talos {p.found.version}, contract {p.found.contract}, {p.found.members.length} {p.found.members.length === 1 ? "member" : "members"}, read at {p.found.endpoint}.
        {!isAddress(p.endpoint) && ` The server resolved ${p.endpoint} to that address.`}
        {!p.found.complete && " The read ended at its deadline: a member listed as not answering may be reachable."}
      </p>
      <Scroll label="Members">
        <thead><tr><th>Hostname</th><th>Role</th><th>Address</th><th>Platform</th><th>Answered</th></tr></thead>
        <tbody>
          {p.found.members.map((m) => <MemberRow key={m.nodeId} m={m} choose={(id, a) => void (p.chosen[id] = a)} chosen={p.chosen[m.nodeId]} />)}
        </tbody>
      </Scroll>
      {p.found.members.some((m) => m.addressUncertain) && (
        <p role="status" data-testid="onboard-uncertain">A member whose own address cannot be told from a shared one is shown with a choice: Bronzeward cannot tell its own address from one that other members share, so it records nothing for it until you choose. Choose for every such member before pressing the button.</p>
      )}
      <form id={RECORD_FORM} onSubmit={onSubmit} aria-label="Record the cluster">
        {recorded === undefined
          ? <p>The cluster will be named <strong data-testid="onboard-name">{p.name}</strong> in Bronzeward.</p>
          : <p role="status" data-testid="onboard-recorded">This cluster is already recorded in Bronzeward: <Ref to={`/clusters/${encodeURIComponent(recorded.id)}`}>{safeText(recorded.name) ?? THIS_CLUSTER}</Ref>. The name <strong>{p.name}</strong> does not replace the recorded one: the cluster keeps its recorded name and Kubernetes endpoint. The endpoint below changes nothing, but the press still needs a valid one.</p>}
        <p><label>Kubernetes endpoint: <input name="kube" required defaultValue={p.kube} autoComplete="off" /></label> https://host or https://host:port, the cluster's own where its control-plane members agree on one, else the first control-plane member's address</p>
        <p>{recorded === undefined
          ? "Pressing the button records the cluster and each member that answered and reported a platform, supplies the cluster's first key, and imports each machine into one draft."
          : "Pressing the button supplies the cluster's first key again, replacing any key stored before, records each member not yet recorded that answered and reported a platform, and imports each machine into one draft; an import already in that open draft is not made again."}</p>
        <p><Action label={CONNECT_THIS_CLUSTER} needs={["warden"]} scope="installation" submit busy={busy} /></p>
      </form>
    </Panel>
  );
};

export function OnboardCluster() {
  const writes = useWrites()!;
  const settled = useSettled();
  const { go, undropped } = useReads();
  const plan = useRef<Plan>(undefined);
  const alive = useRef(true);
  // The open write that carries the document is kept per write layer, so it outlives this page.
  const send = useRef<Env["send"]>(sender(writes, () => alive.current));
  const [phase, setPhase] = useState<"file" | "confirm" | "run">("file");
  const [lines, setLines] = useState<Line[]>([]);
  const [held, setHeld] = useState(false);
  // The cluster's name, typed on the first screen and shown again there when the file is chosen again.
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  // The endpoint the read is on, with its place in the list, while it tries a list; Stop ends the list after the try in flight.
  const [trying, setTrying] = useState<string>();
  const [stopping, setStopping] = useState(false);
  const stop = useRef(false);
  const [ended, setEnded] = useState<boolean>();
  // The epoch changed after the plan's first press began: the plan cannot be run again, only chosen again.
  const [moved, setMoved] = useState(false);
  // The page's note, and the reference of the problem a refused read carried (its sentences point to it).
  const [note, setNote] = useState<{ text: string; reference?: Reference }>();
  // What the page says about the endpoint the read will use, from the file, the context and the endpoint
  // field. The file is read again at each change and only this sentence is kept, never its text.
  const [said, setSaid] = useState<string>();
  const latest = useRef(0);
  useUnsaved(HELD, held);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);

  // The page's own writes, reads and clock; nothing is sent once the page is left.
  const env: Env = {
    read: async <T,>(path: string) => {
      const r = await settled<T>(path, () => alive.current);
      return r === undefined || r.kind === "loading" ? { kind: "discarded" } : r;
    },
    send: (spec) => send.current(spec),
    wait: (ms) => new Promise((r) => setTimeout(r, ms)),
  };

  // Clearing the note also drops every answer still being read, so none can bring an old note back.
  const unsay = () => {
    latest.current++;
    setSaid(undefined);
  };

  const say = async (form: HTMLFormElement) => {
    const mine = ++latest.current;
    const d = new FormData(form);
    // Read from the input itself: while the cluster is read the input is disabled, and the form's data leaves it out.
    const file = (form.elements.namedItem("file") as HTMLInputElement).files?.[0];
    const refusal = file === undefined ? undefined : fileRefusal(file);
    const text = file !== undefined && readable(file) ? await file.text().catch(() => undefined) : undefined;
    const s = refusal ?? endpointNote(text, String(d.get("context") ?? ""), String(d.get("endpoint") ?? ""));
    if (alive.current && mine === latest.current) setSaid(s);
  };

  const read = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const d = new FormData(e.currentTarget);
    const file = d.get("file");
    if (busy || !(file instanceof File) || file.name === "") return;
    const refusal = fileRefusal(file);
    if (refusal !== undefined) {
      unsay();
      return setNote({ text: `Nothing was recorded. ${refusal}` });
    }
    setBusy(true);
    setNote(undefined);
    stop.current = false;
    setStopping(false);
    setTrying(undefined);
    // The read's own answer says what is wrong; a note for the previous text, or a preview still being read,
    // must not stand beside it.
    unsay();
    const text = await file.text().catch(() => undefined);
    // Several endpoints are tried in order: the page says which one it is on, and Stop ends the list after the try in flight.
    const tries = { onTry: (endpoint: string, n: number, of: number) => alive.current && setTrying(of > 1 ? `Trying ${endpoint} (${n} of ${of}).` : undefined), stopped: () => stop.current };
    const r = text === undefined ? ({ ok: false, why: "The file could not be read." } as const) : await discoverCluster(env, text, { ...tries, context: String(d.get("context") ?? ""), endpoint: String(d.get("endpoint") ?? "") });
    if (!alive.current) return;
    setBusy(false);
    setTrying(undefined);
    // A discovery only reads, so this lead is true; its reasons are whole sentences with none of their own.
    if (!r.ok) return setNote({ text: `Nothing was recorded. ${r.why}`, ...("reference" in r && r.reference !== undefined && { reference: r.reference }) });
    unsay();
    // The name was typed beside the file; it is kept for the plan and for choosing the file again.
    const typed = String(d.get("name") ?? "").trim();
    setName(typed);
    r.plan.name = typed;
    plan.current = r.plan;
    setHeld(r.plan.document !== undefined);
    setLines([]);
    setEnded(undefined);
    setMoved(false);
    setPhase("confirm");
  };

  const run = async () => {
    const p = plan.current;
    if (p === undefined || busy) return;
    setBusy(true);
    setEnded(undefined);
    // The press goes on only while the shell has not invalidated the reads it began with, and every write of
    // the plan is sent under the epoch its first press began under (onboard.ts, pressOnboarding).
    const { ok, epochChanged } = await pressOnboarding(env, p, { current: () => writes.client?.currentEpoch, valid: undropped() }, (l) => {
      if (!alive.current) return;
      setLines(l);
      setHeld(p.document !== undefined);
    });
    if (!alive.current) return;
    setHeld(p.document !== undefined);
    setBusy(false);
    setMoved(epochChanged);
    setEnded(ok);
  };

  const confirm = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const p = plan.current;
    if (p === undefined) return;
    const d = new FormData(e.currentTarget);
    const kube = String(d.get("kube") ?? "").trim();
    if (!/^https:\/\/[^/\s]+$/.test(kube)) return setNote({ text: "Give the Kubernetes endpoint as https://host or https://host:port." });
    const waiting = undecided(p);
    if (waiting.length > 0) return setNote({ text: `Nothing was recorded. Choose the address of ${waiting.map((m) => safeWord(m.hostname === "" ? m.nodeId : m.hostname)).join(", ")}: its own address cannot be told from one that other members share.` });
    setNote(undefined);
    p.kube = kube;
    setPhase("run");
    void run();
  };

  const p = plan.current;
  const failed = lines.find((l) => l.state === "failed" || l.state === "unknown" || l.state === "stopped");
  // A first key that did not end well is released with its write, and nothing here holds the file then.
  const choose = moved || (failed?.key === "first-key" && p?.document === undefined);
  // The shell keeps this page, actions off, when it held the file as the epoch changed: only another page opens it afresh.
  // The gate's reason is the only sign of it here ("Offline" wins over it: an offline kept page still shows the button).
  const keptPage = useGate(["warden"], "installation") === KEPT_PAGE;
  return (
    <>
      <PageHead heading={CONNECT_A_CLUSTER} where={inSection("/clusters")} />
      <Note line={firstSentence(CONNECT_NOTE)} parts={[CONNECT_NOTE]} />
      {note !== undefined && <p role="alert" data-testid="onboard-note">{note.text}</p>}
      {note?.reference !== undefined && <RequestRef problem={note.reference.problem} status={note.reference.status} />}
      {phase === "file" && (
        <Panel title={CONNECT_STEP_ONE}>
          {/* What a press said of one file does not stay beside another; what it said of an endpoint stays while that is
              typed. The file cannot be changed while it is read, so no answer about it arrives beside another. */}
          <form onSubmit={(e) => void read(e)} onChange={(e) => { if ((e.target as Element).getAttribute("name") === "file") setNote(undefined); void say(e.currentTarget); }} aria-label="Read the cluster">
            <p>
              Choose the talosconfig of the cluster. It is read in this page and sent only as the one context it names, to the server, which uses it
              to read the cluster's nodes and to supply the cluster's first key. It is not stored here.
            </p>
            <p><label>Talosconfig file: <input type="file" name="file" required disabled={busy} /></label></p>
            <p><label>Name: <input name="name" required autoComplete="off" defaultValue={name} /></label> for the cluster in Bronzeward</p>
            <p><label>Talos context: <input name="context" autoComplete="off" /></label> the current one when empty</p>
            <p><label>Talos endpoint: <input name="endpoint" autoComplete="off" /></label> the context's endpoints, tried in order, when empty</p>
            {said !== undefined && <p role="status" data-testid="onboard-endpoint">{said}</p>}
            <p><Action label="Read cluster" needs={["warden"]} scope="installation" submit busy={busy} /></p>
            {busy && <p role="status" data-testid="onboard-trying">{stopping ? "Stopping: no other endpoint will be tried after this one." : (trying ?? "Reading the cluster's nodes")}</p>}
            {busy && trying !== undefined && !stopping && <p><button type="button" className="outline" onClick={() => { stop.current = true; setStopping(true); }}>Stop</button></p>}
          </form>
        </Panel>
      )}
      {phase === "confirm" && p !== undefined && <ConfirmScreen p={p} busy={busy} onSubmit={confirm} />}
      {phase === "run" && (
        <Panel title={CONNECT_THIS_CLUSTER}>
          <ul data-testid="onboard-lines">
            {lines.map((l) => (
              <li key={l.key} data-testid="onboard-line" data-state={l.state}>
                {l.label}: {l.state}{l.detail !== undefined && `, ${l.detail}`}{l.holder !== undefined && <> (that machine: <MachineById id={l.holder} />)</>}{l.to !== undefined && <> (<Ref to={l.to}>open</Ref>)</>}
                {l.reference !== undefined && <RequestRef problem={l.reference.problem} status={l.reference.status} />}
              </li>
            ))}
          </ul>
          {busy && <p role="status" data-testid="onboard-running">Running</p>}
          {ended === true && p?.draft !== undefined && (
            <p role="status" data-testid="onboard-result">
              <Onboarded draft={p.draft} cluster={p.cluster} />
            </p>
          )}
          {ended === false && (
            <p role="alert" data-testid="onboard-result">
              {stoppedSentence(failed?.label ?? "a step", moved, choose, p?.unsent, keptPage)}
            </p>
          )}
          {ended === false && (
            <p>
              {moved && keptPage
                ? <a href="/machines" onClick={(e) => { e.preventDefault(); go("/machines"); }}>Open the machines</a>
                : choose
                ? <Action label="Choose the file again" needs={["warden"]} scope="installation" onClick={() => { setPhase("file"); setNote(undefined); unsay(); }} />
                : <Action label="Run again" needs={["warden"]} scope="installation" onClick={() => void run()} busy={busy} />}
            </p>
          )}
        </Panel>
      )}
    </>
  );
}
