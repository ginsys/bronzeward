// Thinning an import base (persistence and API §3.2.2, ginsys/bronzeward#1374): a warden chooses what to remove from the imported
// configuration applied to a machine, and one press writes the thinner copy into a draft. The choice is made on the stored keys, never
// on a value. One press after reading what it does; nothing is typed back. The chosen places are protected input: held in this
// panel's memory only, sent once, never put in an address, an id, a title or a notice, and dropped with the text they came from.
// No identifier is shown to a person.

import { useMemo, useRef, useState } from "react";
import type { components } from "./api/v1";
import { keepOnDone } from "./drafts.tsx";
import { Form, field, useSend, useWrites } from "./forms.tsx";
import { Ref, useList, useReads, useSettled } from "./list.tsx";
import { refuseStale, reviewFirst, startETag } from "./imports.tsx";
import { Panel } from "./layout.tsx";
import { Action, useRolesFor } from "./shell.tsx";
import { Status } from "./states.tsx";
import { chosen, MAX_PATHS, pickProblem, pickWords, placesOf, type Place, under } from "./thin-tree.ts";
import { ImportBaseRef, useBody } from "./titles.tsx";
import { distinct, draftName } from "./titles.ts";

type S = components["schemas"];
type Draft = S["DraftBody"];
const enc = encodeURIComponent;

export const THIN_EFFECT = "Thinning writes a thinner copy of this configuration into the draft you choose, less the places you pick. Nothing is sent to the machine. The copy takes effect when a release that carries it is applied; if another configuration is applied to the machine first, publishing the draft is refused and you thin again.";
export const THIN_REFERENCES = "A place that holds a secret reference stays: the secret stays in the base, so it shows no choice.";
export const THIN_ONLY_APPLIED = "Only the imported configuration applied to a machine can be thinned.";
export const THIN_NOTHING_APPLIED = "Nothing has been applied to this machine, so it has no applied configuration to thin.";
/** The API revision that serves the thinning route; the web client's own minimum is lower, so the panel reads the server's revision. */
export const THIN_REVISION = 37;
export const THIN_NOT_SERVED = `This server does not serve thinning: it needs API revision ${THIN_REVISION} or later.`;
export const THIN_NOT_READ = "Whether this is the configuration applied to its machine was not read, so it cannot be thinned from here.";

/** What the picks say, in words: how many places, and that none is named. */
export const picksWords = (n: number): string => (n === 0 ? "Nothing chosen yet." : n === 1 ? "1 place chosen." : `${n} places chosen.`);

function Row({ p, picked, covered, toggle, full }: { p: Place; picked: ReadonlySet<string>; covered: boolean; toggle: (path: string) => void; full: boolean }) {
  const [open, setOpen] = useState(false);
  const mine = picked.has(p.path);
  const inside = covered || mine;
  const offered = !p.holdsRef;
  return (
    <li>
      {offered ? (
        <label>
          <input type="checkbox" checked={mine || covered} disabled={covered || (full && !mine)} onChange={() => toggle(p.path)} /> {p.label}
          {covered && <span className="muted"> (goes with what holds it)</span>}
        </label>
      ) : (
        <span>{p.label} <span className="muted">(holds a secret reference, stays)</span></span>
      )}
      {p.children.length > 0 && (
        <details onToggle={(e) => setOpen((e.currentTarget as HTMLDetailsElement).open)}>
          <summary>{p.children.length === 1 ? "1 key" : `${p.children.length} keys`}</summary>
          {open && <ul>{p.children.map((c) => <Row key={c.path} p={c} picked={picked} covered={inside} toggle={toggle} full={full} />)}</ul>}
        </details>
      )}
    </li>
  );
}

/** The panel under an opened imported configuration: the tree of its places, the draft to write into and the one press. */
export function ThinImport({ id, machine, text }: { id: string; machine: string; text: string }) {
  const read = useSettled();
  const { go } = useReads();
  const writes = useWrites();
  const [w, send] = useSend();
  const m = useBody<S["MachineBody"]>(`/machines/${enc(machine)}`);
  const server = useBody<S["ServerBody"]>("/server");
  const [drafts] = useList<Draft>("/drafts", "", true);
  const places = useMemo(() => placesOf(text), [text]);
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const [note, setNote] = useState<string>();
  const sentDraft = useRef<string>(undefined);
  const sending = useRef(false);
  const cluster = m?.cluster ?? "";
  // undefined: the machine was not read; null: it was read and has nothing applied.
  const applied = m === undefined || m === null ? undefined : (m.applied?.importBase ?? null);
  const roles = useRolesFor({ cluster });
  const open = drafts.kind === "ok" && m !== undefined && m !== null ? drafts.data.items.filter((d) => d.cluster === m.cluster && d.state === "open") : [];
  const paths = chosen(places, picked);
  const full = paths.length >= MAX_PATHS;
  const toggle = (path: string) =>
    setPicked((now) => {
      const next = new Set(now);
      if (next.has(path)) next.delete(path);
      else {
        // A place that holds another goes with it: the server refuses both in one request.
        for (const p of now) if (under(p, path)) next.delete(p);
        next.add(path);
      }
      return next;
    });
  // Like the hide of a copy, the panel is a warden's: nobody else is shown a control that would be refused.
  if (m === undefined || !roles.includes("warden")) return null;
  // Like the revision check of compare.tsx: a server that was not read shows nothing, one below the revision says so.
  if (server == null) return null;
  if (server.apiRevision < THIN_REVISION) return <Panel title="Thin this configuration"><Status testid="thin-not-served">{THIN_NOT_SERVED}</Status></Panel>;
  if (m === null || applied === undefined) return <Panel title="Thin this configuration"><Status testid="thin-unread">{THIN_NOT_READ}</Status></Panel>;
  if (applied !== id) {
    return (
      <Panel title="Thin this configuration">
        <Status testid="thin-not-applied">{THIN_ONLY_APPLIED}{applied === null ? <> {THIN_NOTHING_APPLIED}</> : <> Open the <ImportBaseRef id={applied} /> applied to this machine.</>}</Status>
      </Panel>
    );
  }
  const submit = async (d: FormData) => {
    if (sending.current) return;
    const draft = field(d, "draft");
    const problem = pickProblem(places, paths);
    if (problem !== undefined) return setNote(problem);
    setNote(undefined);
    sending.current = true;
    try {
      const keep = keepOnDone(draft, () => writes?.client?.currentEpoch);
      const why = await startETag(read<Draft>, () => writes?.client?.currentEpoch, draft, (ifMatch) => {
        sentDraft.current = draft;
        send({
          method: "PUT", path: `/drafts/${enc(draft)}/import-bases/${enc(machine)}`, resource: `/drafts/${draft}`, ifMatch, body: { remove: paths },
          settled: (o, wr) => {
            keep(o, wr);
            // A refused tag is held back until the draft's page has been read: another write changed the draft, and sending again would
            // replace that write's entry unseen.
            refuseStale(o, draft, ifMatch, wr.epoch);
            if (o.kind === "done") setPicked(new Set());
          },
        });
      });
      if (why !== undefined) setNote(why);
    } finally {
      sending.current = false;
    }
  };
  return (
    <Panel title="Thin this configuration">
      <p>{THIN_EFFECT}</p>
      <p className="muted">{THIN_REFERENCES}</p>
      {places.length === 0 ? <Status testid="thin-no-places">The keys of this configuration could not be listed.</Status> : (
        <ul data-testid="thin-places">{places.map((p) => <Row key={p.path} p={p} picked={picked} covered={false} toggle={toggle} full={full} />)}</ul>
      )}
      <Form label="Thin this configuration" title="Thin this configuration" needs={["warden"]} scope={{ cluster }} onSubmit={(d) => void submit(d)} w={w}
        done={(data) => <>{data !== undefined && <>Thinned. The draft now holds the thinner configuration. <Ref to={`/drafts/${sentDraft.current ?? ""}`}>Open the draft</Ref>.</>}</>}>
        <p data-testid="thin-count">{picksWords(paths.length)}</p>
        {paths.length > 0 && <ul data-testid="thin-picks">{paths.map((p) => <li key={p}>{pickWords(p)}</li>)}</ul>}
        <p>
          <label>Draft:{" "}
            <select name="draft" required defaultValue="" key={`${machine}:${open.length}`}>
              <option value="" disabled>{open.length === 0 ? "no open draft in this machine's cluster" : "choose"}</option>
              {distinct(open.map((d) => `${draftName(d)} (revision ${d.revision})`)).map((label, i) => <option key={open[i]!.id} value={open[i]!.id}>{label}</option>)}
            </select>
          </label>{" "}
          <Action label="Create draft" needs={["author"]} scope={{ cluster }} variant="secondary" onClick={() => go("/drafts/new")} />
        </p>
        {note !== undefined && <Status testid="thin-note">{note}</Status>}
      </Form>
      {reviewFirst(w?.outcome, sentDraft.current)}
    </Panel>
  );
}
