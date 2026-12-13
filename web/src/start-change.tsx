// Starting a change from the object a person reads (ginsys/bronzeward#1355): which draft takes it is chosen and seen
// before anything is made, and the draft's page then opens that editor. A draft is made only on the press that says so.

import { type ComponentProps, useEffect, useState } from "react";
import type { components } from "./api/v1";
import { createdId, isShared, isSource, keepOnDone } from "./drafts.tsx";
import { field, Result, Text, useSend, useWrites } from "./forms.tsx";
import { useList, usePending, useReads } from "./list.tsx";
import { Panel } from "./layout.tsx";
import { safeText } from "./safe.ts";
import { Action } from "./shell.tsx";
import { distinct, draftName } from "./titles.ts";
import { ALREADY_CHANGES, DRAFT_MADE, EDIT_IN_DRAFT, MAKE_AND_EDIT, NAME_NOT_SHOWN, NEW_DRAFT_CHOICE, SHARED_MOVES_ONE, STARTS_IN_A_DRAFT, WHICH_DRAFT } from "./words.ts";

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

const changes = (d: Draft, t: Target) => d.entries.some((e) => isSource(e) && e.kind === t.kind && (e.name ?? e.machine) === t.name && isShared(e) === t.shared);

/** The button on an object's page, and the choice it opens. `cluster` is the object's, null where any cluster's draft can
 *  take the change (a shared name, a new one); `what` names the object in the new draft's title; `opened` shows the choice
 *  at once, for a link that asked for it. */
export function StartChange({ target, cluster, what, label, opened = false, variant = "primary" }: { target: Target; cluster: string | null; what: string; label: string; opened?: boolean | undefined; variant?: ComponentProps<typeof Action>["variant"] }) {
  const [open, setOpen] = useState(opened);
  return open ? <Choice target={target} cluster={cluster} what={what} label={label} /> : <Action label={label} needs={["author"]} variant={variant} onClick={() => setOpen(true)} />;
}

function Choice({ target, cluster, what, label }: { target: Target; cluster: string | null; what: string; label: string }) {
  const { go } = useReads();
  const writes = useWrites();
  const [drafts] = useList<Draft>("/drafts", "", true);
  const [clusters] = useList<S["ClusterBody"]>("/clusters", "", true);
  const [picked, pick] = useState<string>();
  const [w, send] = useSend();
  const outcome = w?.outcome;
  useEffect(() => {
    const id = outcome?.kind === "done" ? createdId(outcome.data) : undefined;
    if (id !== undefined) go(editLink(id, target));
  }, [outcome]);
  const pending = usePending(drafts, "drafts");
  const title = `${label}: ${WHICH_DRAFT}`;
  if (drafts.kind !== "ok") return <Panel title={title}>{pending}</Panel>;
  const open = drafts.data.items.filter((d) => d.state === "open" && (cluster === null || d.cluster === cluster));
  // One open draft is shown already chosen; of several the person picks; with none only a new one is left.
  const chosen = picked ?? (open.length === 0 ? NEW : open.length === 1 ? open[0]!.id : undefined);
  const known = clusters.kind === "ok" ? clusters.data.items : [];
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
                <label>Cluster:{" "}
                  <select name="cluster" required defaultValue={known.length === 1 ? known[0]!.id : ""} key={known.length}>
                    <option value="" disabled>{clusters.kind === "ok" ? "choose" : "clusters not read"}</option>
                    {known.map((c) => <option key={c.id} value={c.id}>{clusterName(c.id)}</option>)}
                  </select>
                </label>
              </p>
            )}
            <Text label="Title:" name="title" value={what} />
          </>
        )}
        <p><Action label={chosen === NEW ? MAKE_AND_EDIT : EDIT_IN_DRAFT} needs={["author"]} submit busy={w !== undefined && writes?.open.includes(w) === true} /></p>
        <Result w={w} done={() => DRAFT_MADE} />
      </form>
    </Panel>
  );
}
