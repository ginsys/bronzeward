// [Download talosconfig] and [Download kubeconfig] on the cluster page (persistence and API §3.4, ginsys/bronzeward#1481 and #1486): a
// warden presses once and the browser saves the file the server signed. The file holds a private key. It goes from the answer into the
// download and nowhere else: not into the page's text, the clipboard, storage, the address or a log, and the answer drops it as soon as
// the download is started, failed or not.

import { useRef, useSyncExternalStore } from "react";
import type { components } from "./api/v1";
import { Result, useSend, useWrites } from "./forms.tsx";
import { Panel } from "./layout.tsx";
import { RequestRef } from "./problems.tsx";
import type { Client, Problem } from "./request.ts";
import { Action, useApiRevision, useFocusOn } from "./shell.tsx";
import { Refused, Status, when } from "./states.tsx";
import {
  HANDOUT_ASKING, HANDOUT_BUTTON, HANDOUT_HOURS, HANDOUT_HOURS_HINT, HANDOUT_NO_ENDPOINT, HANDOUT_NOT_SERVED, HANDOUT_PANEL, HANDOUT_STORE,
  HANDOUT_SUPPLY_KEY, HANDOUT_SUPPLY_KUBERNETES_CA, HANDOUT_WHAT, HANDOUT_WHERE, handoutAboveMaximum, handoutCaExpired, type HandoutKind,
  handoutNotReceived, handoutNotSaved, handoutOutlasts, handoutSaved, handoutServer,
} from "./words.ts";
import type { Outcome, Write } from "./write.ts";

type S = components["schemas"];

// The API revision that serves each handout.
export const HANDOUT_REVISION: Readonly<Record<HandoutKind, number>> = { talosconfig: 40, kubeconfig: 42 };
const KINDS: readonly HandoutKind[] = ["talosconfig", "kubeconfig"];
// How long a browser has to take the file from its object URL: revoked in the click's own tick, some browsers save nothing.
export const KEEP_URL_MS = 40_000;

// The handouts this page received and could not save, until dismissed: the file's kind, the cluster's name and the expiry, never the file.
interface Lost { key: string; kind: HandoutKind; cluster: string; until: string | undefined }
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
export const handoutSettled = (kind: HandoutKind, cluster: string) => (o: Outcome, w: Write): void => {
  if (o.kind !== "done") return;
  const d = typeof o.data === "object" && o.data !== null ? (o.data as Record<string, unknown>) : undefined;
  const ended = w.released || w.sentThrough?.writesEnded === true;
  let saved = false;
  // Whether the answer held the file: a repeat's notice says "not received" only where it did not.
  const received = typeof d?.[kind] === "string" && d[kind] !== "";
  try {
    const file = d?.[kind];
    if (!ended && typeof file === "string" && file !== "") {
      saveFile(file, `${kind}-${cluster}`, w.sentThrough);
      saved = true;
    }
  } catch {
    // Said below: the file is out and this page did not save it.
  } finally {
    if (d !== undefined) {
      delete d[kind];
      d["saved"] = saved;
      d["received"] = received;
    }
  }
  if (saved || ended) return;
  const until = typeof d?.["notAfter"] === "string" ? when(d["notAfter"]) : undefined;
  setLost([...lost, { key: w.key, kind, cluster, until }]);
  w.sentThrough?.onWritesEnded?.(() => setLost([]));
};

// Beside the write notices, on every page: a person who moved on while the request ran still learns that a file is out.
export function HandoutNotices() {
  return useSyncExternalStore(subscribe, snapshot, snapshot).map((l) => (
    <Status key={l.key} testid="handout-notice" role="alert" actions={<button type="button" className="outline" onClick={() => setLost(lost.filter((x) => x.key !== l.key))}>Dismiss</button>}>
      {handoutNotSaved(l.kind, l.cluster, l.until)}
    </Status>
  ));
}

// What a refusal of either route means for the person; undefined where the problem's own words are all there is.
export function handoutAdvice(kind: HandoutKind, p: Problem | null): string | undefined {
  const code = p?.type.split(":").pop();
  if (code === "validation-failed") {
    const max = p!["maximumSeconds"];
    if (typeof max !== "number") return undefined;
    if (p!["rule"] === "handout-lifetime-above-maximum") return handoutAboveMaximum(max);
    return p!["rule"] === "handout-lifetime-outlasts-authority" ? handoutOutlasts(kind, max) : undefined;
  }
  if (code !== "talos-access-unavailable") return undefined;
  switch (p!["cause"]) {
    case "absent":
    case "version-gone":
    case "version-changed":
    case "malformed":
      return HANDOUT_SUPPLY_KEY;
    case "no-kubernetes-ca":
      return HANDOUT_SUPPLY_KUBERNETES_CA;
    case "denied":
    case "provider-unavailable":
      return HANDOUT_STORE;
    case "authority-expired":
      return handoutCaExpired(kind);
    default:
      return undefined;
  }
}

function Answer({ w, kind, cluster }: { w: Write | undefined; kind: HandoutKind; cluster: string }) {
  const o = w?.outcome;
  if (w === undefined) return null;
  if (o === undefined) return <Status testid="handout-answer">{HANDOUT_ASKING}</Status>;
  if (o.kind === "done") {
    const d = (typeof o.data === "object" && o.data !== null ? o.data : {}) as Partial<S["TalosconfigBody"] & S["KubeconfigBody"]> & { saved?: boolean };
    const defect = o.defect !== undefined && ` ${o.defect}`;
    if (d.saved !== true) return <Status testid="handout-answer" role="alert">{handoutNotSaved(kind, cluster, d.notAfter === undefined ? undefined : when(d.notAfter))}{defect}</Status>;
    return (
      <Status testid="handout-answer">
        {handoutSaved(kind, `${kind}-${cluster}`, when(d.notAfter))}{d.endpoints?.length === 0 && ` ${HANDOUT_NO_ENDPOINT}`}
        {d.server !== undefined && ` ${handoutServer(d.server)}`}{defect}
      </Status>
    );
  }
  // The key's stored answer: the request that committed was answered with the file.
  if (o.kind === "refused" && o.replayed && o.status === 409) {
    return <Status testid="handout-answer" role="alert" reference={o.problem === null ? undefined : <RequestRef problem={o.problem} status={o.status} />}>{handoutNotReceived(kind)}</Status>;
  }
  const advice = o.kind === "refused" || o.kind === "not-done" ? handoutAdvice(kind, o.problem) : undefined;
  return (
    <>
      {o.kind === "refused" ? <Refused testid="handout-answer" problem={o.problem} status={o.status} verb="saved" cut={o.cut === true} /> : <Result w={w} done={() => null} />}
      {advice !== undefined && <p data-testid="handout-advice">{advice}</p>}
    </>
  );
}

// One kind's answer, which takes the keyboard when it arrives (shell.tsx useFocusOn).
function Answered({ w, kind, cluster }: { w: Write | undefined; kind: HandoutKind; cluster: string }) {
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  return <div ref={answer} tabIndex={-1}><Answer w={w} kind={kind} cluster={cluster} /></div>;
}

// No form: HTML sends a form on Enter in a text field, and neither of the two files is the one Enter would mean.
function Handout({ cluster, name, kinds }: { cluster: string; name: string; kinds: readonly HandoutKind[] }) {
  const writes = useWrites()!;
  const sends = { talosconfig: useSend(), kubeconfig: useSend() };
  const hours = useRef<HTMLInputElement>(null);
  const press = (kind: HandoutKind) => {
    const input = hours.current!;
    if (!input.reportValidity()) return;
    const resource = `/clusters/${encodeURIComponent(cluster)}`;
    // The record to read where the outcome is unknown is the audit, which lists each handout.
    const body = input.value === "" ? {} : { lifetimeSeconds: Number(input.value) * 3600 };
    sends[kind][1]({ method: "POST", path: `${resource}/${kind}s`, resource: "/audit", body, settled: handoutSettled(kind, name) });
  };
  return (
    <div role="group" aria-label={HANDOUT_PANEL}>
      {kinds.map((k) => <p key={k}>{HANDOUT_WHAT[k]}</p>)}
      <p>{HANDOUT_WHERE}</p>
      <p><label>{HANDOUT_HOURS} <input ref={hours} name="hours" type="number" min="1" step="1" autoComplete="off" /></label> {HANDOUT_HOURS_HINT}</p>
      <p>
        {kinds.map((k) => {
          const w = sends[k][0];
          return <Action key={k} label={HANDOUT_BUTTON[k]} needs={["warden"]} scope={{ cluster }} onClick={() => press(k)} busy={w !== undefined && writes.open.includes(w)} variant="secondary" />;
        })}
      </p>
      {kinds.map((k) => <Answered key={k} w={sends[k][0]} kind={k} cluster={name} />)}
    </div>
  );
}

export function AdminAccess({ cluster, name }: { cluster: string; name: string }) {
  const revision = useApiRevision();
  if (revision === undefined) return null;
  const served = KINDS.filter((k) => revision >= HANDOUT_REVISION[k]);
  return (
    <Panel title={HANDOUT_PANEL}>
      {served.length > 0 && <Handout cluster={cluster} name={name} kinds={served} />}
      {KINDS.filter((k) => !served.includes(k)).map((k) => <Status key={k} testid="handout-not-served">{HANDOUT_NOT_SERVED[k]}</Status>)}
    </Panel>
  );
}
