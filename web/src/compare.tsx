// The equivalence check on a machine's rendered review (persistence and API §3.2.3, compilation §6.2;
// ginsys/bronzeward#1373): one button asks whether the release composes the same configuration as the one applied
// to the machine, and the answer is shown under it, saved nowhere. The request only reads, so it is sent as a read:
// no idempotency key, no epoch header, once, with bounds that outlast the server's own 60 s deadline. Nothing here is a
// confirmation. No identifier is shown: documents are named by kind and name, places by the keys that lead to them.

import { useState } from "react";
import type { components } from "./api/v1";
import { type Load, settledPost, useReads, usePending } from "./list.tsx";
import { Action } from "./shell.tsx";
import { Panel } from "./layout.tsx";
import { useBody } from "./titles.tsx";
import { safeWord } from "./safe.ts";

type S = components["schemas"];
type Equivalence = S["EquivalenceBody"];
type Difference = S["DifferenceBody"];

// The API revision that serves the check; a server below it has no such route, so the panel is not drawn.
export const COMPARE_REVISION = 34;

const enc = encodeURIComponent;

// The sentence every client shows beside a verdict (persistence and API §3.2.3).
export const SAME_IS_ABOUT_TEXTS = "Same means the two configuration texts compose alike. It says nothing about what the machine receives or runs.";

// Why the check could not tell, in words; never the code alone.
export const REASON_WORDS: Record<NonNullable<Equivalence["reason"]>, string> = {
  "no-applied": "nothing has been applied to this machine yet.",
  "import-base": "the release was built on another imported configuration than the applied one.",
  renderer: "a release records a Talos machinery version or contract that this server does not compose.",
  "unsupported-reference": "a secret stands where the check cannot stand in for it, or where a patch could reach it.",
  "not-composed": "a configuration does not compose from its texts alone, the two cannot be compared, or the check ran out of time.",
  "key-differs": "the two configurations differ where a secret stands, and the check never reads its value.",
};

// A document by what it is: the v1alpha1 document has neither kind nor name.
export function documentWords(d: Pick<Difference, "kind" | "name">): string {
  if (d.kind === "" && d.name === "") return "the machine configuration document";
  return d.name === "" ? d.kind : `${d.kind} ${d.name}`;
}

// A JSON Pointer as a person reads it: the keys that lead to the place; "" is the whole document.
export function placeWords(path: string): string {
  if (path === "") return "the whole document";
  return path.slice(1).split("/").map((t) => t.replace(/~1/g, "/").replace(/~0/g, "~")).join(" › ");
}

export function Verdict({ b }: { b: Equivalence }) {
  const diffs = b.differences ?? [];
  const headline =
    b.verdict === "same" ? "Same as the applied configuration."
    : b.verdict === "not-same" ? "Not the same as the applied configuration. They differ at:"
    : `Cannot tell whether it is the same as the applied configuration: ${b.reason === undefined ? "no reason was given." : (REASON_WORDS[b.reason] ?? "the server gave a reason this console does not know.")}`;
  return (
    <div data-testid="compare-answer">
      <p data-testid="compare-verdict"><strong>{headline}</strong></p>
      {diffs.length > 0 && (
        <>
          {b.verdict === "cannot-decide" && <p>Places that differ (some hold a secret, whose value the check never reads):</p>}
          <table data-testid="compare-differences">
            <thead><tr><th scope="col">Document</th><th scope="col">Place</th></tr></thead>
            <tbody>
              {diffs.map((d, i) => (
                <tr key={i}><td>{safeWord(documentWords(d))}</td><td>{safeWord(placeWords(d.path))}</td></tr>
              ))}
            </tbody>
          </table>
        </>
      )}
      <p data-testid="compare-note">{SAME_IS_ABOUT_TEXTS}</p>
    </div>
  );
}

// Whether a server serves the check: its API revision is read, never assumed.
export const serves = (server: Pick<S["ServerBody"], "apiRevision"> | null | undefined): boolean => server != null && server.apiRevision >= COMPARE_REVISION;

export function ComparePanel({ release, machine, cluster }: { release: string; machine: string; cluster: string }) {
  const server = useBody<S["ServerBody"]>("/server");
  return serves(server) ? <CompareBox release={release} machine={machine} cluster={cluster} /> : null;
}

export function CompareBox({ release, machine, cluster }: { release: string; machine: string; cluster: string }) {
  const reads = useReads();
  const [load, setLoad] = useState<Load<Equivalence> | undefined>(undefined);
  const pending = usePending(load ?? { kind: "discarded" }, "the comparison");
  const running = load?.kind === "loading";
  const ask = () => {
    setLoad({ kind: "loading" });
    // The answer is settled through the shell as every read is: a refusal of the sign-in ends the page, and an answer
    // read under another view is dropped.
    void settledPost<Equivalence>(reads, `/releases/${enc(release)}/machines/${enc(machine)}/equivalence-checks`).then((res) => setLoad(res ?? undefined));
  };
  return (
    <Panel title="Same as what is applied?">
      <p>Asks whether this release composes the same configuration as the one applied to the machine. It reads the stored texts only and opens no secret.</p>
      <p><Action label={load === undefined ? "Compare with the applied configuration" : "Compare again"} needs={["viewer"]} scope={{ cluster }} variant="secondary" busy={running} onClick={ask} /></p>
      {load?.kind === "ok" ? <Verdict b={load.data} /> : <div data-testid="compare-pending">{pending}</div>}
    </Panel>
  );
}
