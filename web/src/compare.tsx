// The equivalence check on a machine's rendered review (persistence and API §3.2.3, compilation §6.2;
// ginsys/bronzeward#1373): one button asks whether the release composes the same configuration as the one applied
// to the machine, and the answer is shown under it, saved nowhere. The request only reads, so it is sent once,
// and nothing here is a confirmation. No identifier is shown: documents are named by kind and name, places by
// the keys that lead to them.

import type { components } from "./api/v1";
import { useSend, useWrites, startsNew } from "./forms.tsx";
import { Action } from "./shell.tsx";
import { Panel } from "./layout.tsx";
import { Refused, Status } from "./states.tsx";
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
  renderer: "a release was composed by another version of the Talos machinery than this server runs.",
  "unsupported-reference": "a secret stands where a setting could change it, so the texts cannot stand in for it.",
  "not-composed": "a configuration does not compose from its texts alone, or the check ran out of time.",
  "key-differs": "the two use different secrets, whose values the check never reads.",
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
          {b.verdict === "cannot-decide" && <p>They also differ at, between plain texts:</p>}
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
  const writes = useWrites();
  const [w, send] = useSend();
  const path = `/releases/${enc(release)}/machines/${enc(machine)}`;
  const o = w?.outcome;
  const running = w !== undefined && o === undefined;
  const ask = () => send({ method: "POST", path: `${path}/equivalence-checks`, body: undefined, resource: path, once: true, released: () => {} });
  const busy = running || (w !== undefined && writes !== undefined && !startsNew(writes, w));
  return (
    <Panel title="Same as what is applied?">
      <p>Asks whether this release composes the same configuration as the one applied to the machine. It reads the stored texts only and opens no secret.</p>
      <p><Action label={w === undefined ? "Compare with the applied configuration" : "Compare again"} needs={["viewer"]} scope={{ cluster }} variant="secondary" busy={busy} onClick={ask} /></p>
      {running && <Status testid="compare-running">Comparing</Status>}
      {o?.kind === "done" && typeof o.data === "object" && o.data !== null && <Verdict b={o.data as Equivalence} />}
      {o?.kind === "done" && (typeof o.data !== "object" || o.data === null) && <Status testid="compare-unreadable">The server answered {o.status}, but its answer could not be read.</Status>}
      {o?.kind === "refused" && <Refused testid="compare-refused" problem={o.problem} status={o.status} verb="read" cut={o.cut === true} />}
      {(o?.kind === "not-done" || o?.kind === "unknown" || o?.kind === "set-aside") && <Status testid="compare-failed" role="alert">Not compared: {o.why}.</Status>}
    </Panel>
  );
}
