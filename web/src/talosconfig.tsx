// [Download talosconfig] on the cluster page (persistence and API §3.4, ginsys/bronzeward#1481): a warden presses once and the browser saves
// the file the server signed. The file holds a private key. It goes from the answer into the download and nowhere else: not into the page's
// text, the clipboard, storage, the address or a log, and the answer drops it as soon as the download is started, failed or not.

import { type FormEvent, useRef, useSyncExternalStore } from "react";
import type { components } from "./api/v1";
import { field, Result, useSend, useWrites } from "./forms.tsx";
import { Panel } from "./layout.tsx";
import { RequestRef } from "./problems.tsx";
import type { Client, Problem } from "./request.ts";
import { Action, useApiRevision, useFocusOn } from "./shell.tsx";
import { Refused, Status, when } from "./states.tsx";
import {
  HANDOUT_ASKING, HANDOUT_BUTTON, HANDOUT_CA_EXPIRED, HANDOUT_HOURS, HANDOUT_HOURS_HINT, HANDOUT_NO_ENDPOINT, HANDOUT_NOT_RECEIVED, HANDOUT_NOT_SERVED,
  HANDOUT_PANEL, HANDOUT_STORE, HANDOUT_SUPPLY_KEY, HANDOUT_WHAT, handoutAboveMaximum, handoutNotSaved, handoutOutlasts, handoutSaved,
} from "./words.ts";
import type { Outcome, Write } from "./write.ts";

type S = components["schemas"];

// The API revision that serves the handout.
export const HANDOUT_REVISION = 40;
// How long a browser has to take the file from its object URL: revoked in the click's own tick, some browsers save nothing.
export const KEEP_URL_MS = 40_000;

// The handouts this page received and could not save, until dismissed: the cluster's name and the expiry, never the file.
interface Lost { key: string; cluster: string; until: string | undefined }
let lost: readonly Lost[] = [];
const listeners = new Set<() => void>();
const subscribe = (f: () => void) => {
  listeners.add(f);
  return () => void listeners.delete(f);
};
const snapshot = () => lost;
const setLost = (next: readonly Lost[]) => {
  lost = next;
  for (const f of listeners) f();
};

// Saves text as a download. The object URL lives until the browser had time to take it, the page is hidden or the sign-in ends.
export function saveFile(text: string, name: string, client: Client | undefined): void {
  const url = URL.createObjectURL(new Blob([text], { type: "application/yaml" }));
  let off: (() => void) | undefined;
  const revoke = () => {
    clearTimeout(timer);
    removeEventListener("pagehide", revoke);
    off?.();
    URL.revokeObjectURL(url);
  };
  const timer = setTimeout(revoke, KEEP_URL_MS);
  addEventListener("pagehide", revoke);
  off = client?.onWritesEnded?.(revoke);
  try {
    const a = document.createElement("a");
    a.href = url;
    a.download = name;
    document.body.append(a);
    try {
      a.click();
    } finally {
      a.remove();
    }
  } catch (e) {
    revoke();
    throw e;
  }
}

// What the write settles with: the file is saved, or recorded as not saved, and leaves the answer either way. It runs inside the write
// layer's run, so it throws nothing. A page that was hidden or whose sign-in ended saves nothing and keeps nothing.
export const handoutSettled = (cluster: string) => (o: Outcome, w: Write): void => {
  if (o.kind !== "done") return;
  const d = typeof o.data === "object" && o.data !== null ? (o.data as Record<string, unknown>) : undefined;
  const ended = w.released || w.sentThrough?.writesEnded === true;
  let saved = false;
  try {
    const file = d?.["talosconfig"];
    if (!ended && typeof file === "string" && file !== "") {
      saveFile(file, `talosconfig-${cluster}`, w.sentThrough);
      saved = true;
    }
  } catch {
    // Said below: the file is out and this page did not save it.
  } finally {
    if (d !== undefined) {
      delete d["talosconfig"];
      d["saved"] = saved;
    }
  }
  if (saved || ended) return;
  const until = typeof d?.["notAfter"] === "string" ? when(d["notAfter"]) : undefined;
  setLost([...lost, { key: w.key, cluster, until }]);
  w.sentThrough?.onWritesEnded?.(() => setLost([]));
};

// Beside the write notices, on every page: a person who moved on while the request ran still learns that a file is out.
export function HandoutNotices() {
  return useSyncExternalStore(subscribe, snapshot, snapshot).map((l) => (
    <Status key={l.key} testid="handout-notice" role="alert" actions={<button type="button" className="outline" onClick={() => setLost(lost.filter((x) => x.key !== l.key))}>Dismiss</button>}>
      {handoutNotSaved(l.cluster, l.until)}
    </Status>
  ));
}

// What a refusal of the route means for the person; undefined where the problem's own words are all there is.
export function handoutAdvice(p: Problem | null): string | undefined {
  const code = p?.type.split(":").pop();
  if (code === "validation-failed") {
    const max = p!["maximumSeconds"];
    if (typeof max !== "number") return undefined;
    if (p!["rule"] === "handout-lifetime-above-maximum") return handoutAboveMaximum(max);
    return p!["rule"] === "handout-lifetime-outlasts-authority" ? handoutOutlasts(max) : undefined;
  }
  if (code !== "talos-access-unavailable") return undefined;
  switch (p!["cause"]) {
    case "absent":
    case "version-gone":
    case "version-changed":
    case "malformed":
      return HANDOUT_SUPPLY_KEY;
    case "denied":
    case "provider-unavailable":
      return HANDOUT_STORE;
    case "authority-expired":
      return HANDOUT_CA_EXPIRED;
    default:
      return undefined;
  }
}

function Answer({ w, cluster }: { w: Write | undefined; cluster: string }) {
  const o = w?.outcome;
  if (w === undefined) return null;
  if (o === undefined) return <Status testid="handout-answer">{HANDOUT_ASKING}</Status>;
  if (o.kind === "done") {
    const d = (typeof o.data === "object" && o.data !== null ? o.data : {}) as Partial<S["TalosconfigBody"]> & { saved?: boolean };
    const defect = o.defect !== undefined && ` ${o.defect}`;
    if (d.saved !== true) return <Status testid="handout-answer" role="alert">{handoutNotSaved(cluster, d.notAfter === undefined ? undefined : when(d.notAfter))}{defect}</Status>;
    return (
      <Status testid="handout-answer">
        {handoutSaved(`talosconfig-${cluster}`, when(d.notAfter))}{d.endpoints?.length === 0 && ` ${HANDOUT_NO_ENDPOINT}`}{defect}
      </Status>
    );
  }
  // The key's stored answer: the request that committed was answered with the file.
  if (o.kind === "refused" && o.replayed && o.status === 409) {
    return <Status testid="handout-answer" role="alert" reference={o.problem === null ? undefined : <RequestRef problem={o.problem} status={o.status} />}>{HANDOUT_NOT_RECEIVED}</Status>;
  }
  const advice = o.kind === "refused" || o.kind === "not-done" ? handoutAdvice(o.problem) : undefined;
  return (
    <>
      {o.kind === "refused" ? <Refused testid="handout-answer" problem={o.problem} status={o.status} verb="saved" cut={o.cut === true} /> : <Result w={w} done={() => null} />}
      {advice !== undefined && <p data-testid="handout-advice">{advice}</p>}
    </>
  );
}

function Handout({ cluster, name }: { cluster: string; name: string }) {
  const writes = useWrites()!;
  const [w, send] = useSend();
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const hours = field(new FormData(e.currentTarget), "hours");
    const resource = `/clusters/${encodeURIComponent(cluster)}`;
    // The record to read where the outcome is unknown is the audit, which lists each handout.
    send({ method: "POST", path: `${resource}/talosconfigs`, resource: "/audit", body: hours === "" ? {} : { lifetimeSeconds: Number(hours) * 3600 }, settled: handoutSettled(name) });
  };
  return (
    <form onSubmit={submit} aria-label={HANDOUT_BUTTON}>
      <p>{HANDOUT_WHAT}</p>
      <p><label>{HANDOUT_HOURS} <input name="hours" type="number" min="1" step="1" autoComplete="off" /></label> {HANDOUT_HOURS_HINT}</p>
      <p><Action label={HANDOUT_BUTTON} needs={["warden"]} scope={{ cluster }} submit busy={w !== undefined && writes.open.includes(w)} variant="secondary" /></p>
      <div ref={answer} tabIndex={-1}><Answer w={w} cluster={name} /></div>
    </form>
  );
}

export function AdminTalosconfig({ cluster, name }: { cluster: string; name: string }) {
  const revision = useApiRevision();
  if (revision === undefined) return null;
  return (
    <Panel title={HANDOUT_PANEL}>
      {revision < HANDOUT_REVISION ? <Status testid="handout-not-served">{HANDOUT_NOT_SERVED}</Status> : <Handout cluster={cluster} name={name} />}
    </Panel>
  );
}
