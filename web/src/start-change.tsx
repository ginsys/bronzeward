// Starting a change from the object a person reads (ginsys/bronzeward#1355): which draft takes it is chosen and seen
// before anything is made, and the draft's page then opens that editor. A draft is made only on the press that says so.

import { type ComponentProps, useEffect, useState } from "react";
import type { components } from "./api/v1";
import { createdId, isShared, isSource, keepOnDone } from "./drafts.tsx";
import { field, Result, Text, useSend, useWrites } from "./forms.tsx";
import { ReadsProvider, Ref, useList, usePending, useReads } from "./list.tsx";
import { Panel } from "./layout.tsx";
import { safeText } from "./safe.ts";
import { Action, type Scope, useRolesFor } from "./shell.tsx";
import { distinct, draftName } from "./titles.ts";
import { ALREADY_CHANGES, DRAFT_MADE, DRAFTS_AND_RELEASES,EDIT_IN_DRAFT, MAKE_AND_EDIT, OPEN_ITS_EDITOR, NAME_NOT_SHOWN, NEW_DRAFT_CHOICE, NEW_FRAGMENT_CLUSTER, SHARED_MOVES_ONE, STARTS_IN_A_DRAFT, WHICH_DRAFT } from "./words.ts";

type S = components["schemas"];
type Draft = S["DraftBody"];

/** The editor a change starts in: a name (a machine's identifier for an assignment), "" for a new fragment or profile. */
export interface Target { kind: "fragment" | "profile" | "assignment"; name: string; shared: boolean }

export const editLink = (draft: string, t: Target) =>
  `/drafts/${encodeURIComponent(draft)}?${new URLSearchParams({ edit: t.kind, ...(t.name !== "" && { name: t.name }), ...(t.shared && { shared: "1" }) })}`;

/** The editor a draft page's address asks for, if it asks for one. */
export function targetOf(query: string): Target | undefined {
  const q = new URLSearchParams(query);
  const kind = q.get("edit");
  return kind === "fragment" || kind === "profile" || kind === "assignment" ? { kind, name: q.get("name") ?? "", shared: q.get("shared") === "1" } : undefined;
}

const NEW = "new";

// The server takes a title of at most 256 bytes; a machine's name alone can be 253.
const bounded = (title: string) => {
  let out = "";
  for (const c of title) {
    if (new TextEncoder().encode(out + c).length > 256) break;
    out += c;
  }
  return out;
};

const changes = (d: Draft, t: Target) => d.entries.some((e) => isSource(e) && e.kind === t.kind && (e.name ?? e.machine) === t.name && isShared(e) === t.shared);

/** The button on an object's page, and the choice it opens. `cluster` is the object's, null where any cluster's draft can
 *  take the change (a shared name, a new one); `except` is left out of the drafts offered; `what` names the object in the new draft's title; `opened` shows the choice
 *  at once, for a link that asked for it. */
export function StartChange({ target, cluster, what, label, except, opened = false, variant = "primary" }: { target: Target; cluster: string | null; what: string; label: string; except?: string; opened?: boolean | undefined; variant?: ComponentProps<typeof Action>["variant"] }) {
  const [open, setOpen] = useState(opened);
  const reads = useReads();
  // Also a link that asks for the choice opens it for an author only.
  // A known library object is written by an author of the whole installation; a new one, or any draft to start in, has no cluster yet.
  const scope: Scope = cluster !== null ? { cluster } : target.shared && target.name !== "" ? "installation" : "anywhere";
  const author = useRolesFor(scope).includes("author");
  if (!open || !author) return <Action label={label} needs={["author"]} scope={scope} variant={variant} onClick={() => setOpen(true)} />;
  // The choice's reads settle as the shell's own, so a page that counts its reads (a machine's) does not count these.
  return <ReadsProvider value={{ ...reads, settle: reads.shell ?? reads.settle }}><Choice target={target} cluster={cluster} what={what} label={label} except={except} /></ReadsProvider>;
}

function Choice({ target, cluster, what, label, except }: { target: Target; cluster: string | null; what: string; label: string; except: string | undefined }) {
  const { go } = useReads();
  const writes = useWrites();
  const [drafts] = useList<Draft>("/drafts", "", true);
  const [clusters] = useList<S["ClusterBody"]>("/clusters", "", true);
  const [picked, pick] = useState<string>();
  // The cluster chosen for a new draft, which the submit's role is judged on.
  const [newCluster, chooseCluster] = useState<string>();
  const [w, send] = useSend();
  const outcome = w?.outcome;
  // The draft this choice made: once there is one, it is offered and no second one is made, also where leaving was declined.
  const made = outcome?.kind === "done" ? createdId(outcome.data) : undefined;
  useEffect(() => {
    if (made !== undefined) go(editLink(made, target));
  }, [made]);
  const draftsPending = usePending(drafts, "drafts");
  const clustersPending = usePending(clusters, "clusters");
  const title = `${label}: ${WHICH_DRAFT}`;
  // A create the server answered as done ends the choice, whatever the answer held: what is left is what it made.
  if (outcome?.kind === "done") return <Panel title={title}><Result w={w} done={() => <>{DRAFT_MADE} {made === undefined ? <Ref to="/changes">{DRAFTS_AND_RELEASES}</Ref> : <Ref to={editLink(made, target)}>{OPEN_ITS_EDITOR}</Ref>}</>} /></Panel>;
  if (drafts.kind !== "ok" || clusters.kind !== "ok") return <Panel title={title}>{draftsPending ?? clustersPending}</Panel>;
  // `except` is a draft that cannot take the change: the one that was overtaken.
  const open = drafts.data.items.filter((d) => d.state === "open" && d.id !== except && (cluster === null || d.cluster === cluster));
  // One open draft is shown already chosen; of several the person picks; with none only a new one is left.
  const chosen = picked ?? (open.length === 0 ? NEW : open.length === 1 ? open[0]!.id : undefined);
  const known = clusters.data.items;
  const newOn = newCluster ?? (known.length === 1 ? known[0]!.id : "");
  // A new draft is made on the cluster of the object, or the one chosen below; an existing one is opened on its own cluster.
  const scope: Scope = { cluster: chosen === NEW ? cluster ?? newOn : open.find((d) => d.id === chosen)?.cluster ?? "" };
  const clusterName = (id: string) => safeText(known.find((c) => c.id === id)?.name ?? "") || NAME_NOT_SHOWN;
  const labels = distinct(open.map((d) => `${draftName(d)}, cluster ${clusterName(d.cluster)}${changes(d, target) ? ` (${ALREADY_CHANGES})` : ""}`));
  const submit = (data: FormData) => {
    if (chosen === undefined) return;
    if (chosen !== NEW) return go(editLink(chosen, target));
    const settled = keepOnDone((o) => createdId(o.kind === "done" ? o.data : null), () => writes?.client?.currentEpoch);
    send({ method: "POST", path: "/drafts", resource: "/changes", body: { cluster: cluster ?? field(data, "cluster"), title: field(data, "title") }, settled });
  };
  const radio = (value: string, words: string) => (
    <p key={value}><label><input type="radio" name="draft" value={value} required checked={chosen === value} onChange={() => pick(value)} /> {words}</label></p>
  );
  return (
    <Panel title={title}>
      <p>{STARTS_IN_A_DRAFT}</p>
      {target.shared && <p>{SHARED_MOVES_ONE}</p>}
      <form aria-label={title} onSubmit={(e) => { e.preventDefault(); submit(new FormData(e.currentTarget)); }}>
        {open.map((d, i) => radio(d.id, labels[i]!))}
        {radio(NEW, NEW_DRAFT_CHOICE)}
        {chosen === NEW && (
          <>
            {cluster === null && (
              <p>
                <label>{target.kind === "fragment" ? NEW_FRAGMENT_CLUSTER : "Cluster:"}{" "}
                  <select name="cluster" required value={newOn} onChange={(e) => chooseCluster(e.target.value)}>
                    <option value="" disabled>choose</option>
                    {known.map((c) => <option key={c.id} value={c.id}>{clusterName(c.id)}</option>)}
                  </select>
                </label>
              </p>
            )}
            <Text label="Title:" name="title" value={bounded(what)} />
          </>
        )}
        <p><Action label={chosen === NEW ? MAKE_AND_EDIT : EDIT_IN_DRAFT} needs={["author"]} scope={scope} submit busy={w !== undefined && writes?.open.includes(w) === true} /></p>
        {/* A done create left this form above, so only its other outcomes show here. */}
        <Result w={w} done={() => DRAFT_MADE} />
      </form>
    </Panel>
  );
}
