// Hiding the stored copy of an imported configuration (persistence and API §3.2.1, choice §17.67): what a hidden copy
// says to everybody, and a warden's form that hides one. One press, with what it does read first and a reason; nothing is
// typed back. The server is given no value and refuses a copy already hidden.

import { type FormEvent, useState } from "react";
import type { components } from "./api/v1";
import { Result, startsNew, useSend, useWrites } from "./forms.tsx";
import { Id } from "./list.tsx";
import { Panel } from "./layout.tsx";
import { REASON_MAX, reasonProblem } from "./plan.tsx";
import { Who } from "./principals.tsx";
import { safeWord } from "./safe.ts";
import { Action, useRolesFor } from "./shell.tsx";
import { useBody } from "./titles.tsx";
import { HIDDEN, Status, when } from "./states.tsx";

export const HIDE_EFFECT = "Hiding this copy leaves its text, and the releases and plan changes compiled from it, to a warden or an admin only. The value stays stored. Nothing removes a hide.";
export const HIDE_REASON_NOTE = "The reason is stored and shown to wardens: it must never hold the value.";

type Hidden = components["schemas"]["ImportBaseSummary"]["hidden"];

export function HideCopy({ id, machine, hidden }: { id: string; machine?: string | null; hidden: Hidden }) {
  // The hide is judged on the cluster of the copy's machine; until that is read, on any cluster.
  const cluster = useBody<components["schemas"]["MachineBody"]>(machine == null ? undefined : `/machines/${encodeURIComponent(machine)}`)?.cluster ?? "";
  const roles = useRolesFor({ cluster });
  if (hidden != null) {
    return (
      <Panel title="Hidden">
        <Status testid="hidden-copy">{HIDDEN}</Status>
        <p>Hidden by <Who id={hidden.by} />, {when(hidden.at)}.</p>
        {hidden.reason !== undefined && <p>Reason: {safeWord(hidden.reason)}</p>}
      </Panel>
    );
  }
  return roles.includes("warden") ? <HideForm id={id} cluster={cluster} /> : null;
}

function HideForm({ id, cluster }: { id: string; cluster: string }) {
  const writes = useWrites();
  const [note, setNote] = useState<string | undefined>();
  const [w, send] = useSend();
  const done = w?.outcome?.kind === "done";
  const resource = `/import-base-revisions/${encodeURIComponent(id)}`;
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const reason = String(new FormData(e.currentTarget).get("reason") ?? "");
    const bad = reasonProblem(reason);
    setNote(bad);
    if (bad === undefined && !done) send({ method: "POST", path: `${resource}/hides`, body: { reason }, resource });
  };
  const busy = (w !== undefined && writes !== undefined && writes !== null && !startsNew(writes, w)) || done;
  return (
    <Panel title="Hide this copy">
      <form onSubmit={submit} aria-label="Hide this copy">
        <p>{HIDE_EFFECT}</p>
        <p>{HIDE_REASON_NOTE}</p>
        <p><label>Reason (at most {REASON_MAX} bytes) <input name="reason" autoComplete="off" disabled={busy} /></label></p>
        <p><Action label="Hide this copy" needs={["warden"]} scope={{ cluster }} variant="secondary" submit busy={busy} /></p>
        {note !== undefined && <p role="alert" data-testid="hide-input">{note}</p>}
      </form>
      <div data-testid="hide-answer">
        <Result w={w} done={(data) => <>{HIDDEN} Recorded.</>} />
      </div>
    </Panel>
  );
}
