// The equivalence check on a machine's rendered review (persistence and API §3.2.3, compilation §6.2;
// ginsys/bronzeward#1373): one button asks whether the release composes the same configuration as the one applied
// to the machine, and the answer is shown under it, saved nowhere. The request only reads, so it is sent as a read:
// no idempotency key, no epoch header, once, with bounds that outlast the server's own 60 s deadline. Nothing here is a
// confirmation. No identifier is shown: documents are named by kind and name, places by the keys that lead to them.

import { type ReactNode, useEffect, useRef, useState } from "react";
import type { components } from "./api/v1";
import { type Load, settledPost, useReads, usePending } from "./list.tsx";
import { Action } from "./shell.tsx";
import { Panel } from "./layout.tsx";
import { safeWord } from "./safe.ts";

type S = components["schemas"];
type Equivalence = S["EquivalenceBody"];
type Difference = S["DifferenceBody"];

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

export function ComparePanel({ release, machine, cluster }: { release: string; machine: string; cluster: string }) {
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

// The same check for every machine of a release (ginsys/bronzeward#1541): one press asks the per-machine check once for each machine,
// at most CHECK_AT_ONCE at a time, and a table says each machine's answer. A machine whose read fails says it was not read, and the
// summary never says all are the same unless every answer was read.
const CHECK_AT_ONCE = 3;

// Asks each id once, at most `limit` at a time; `answer` gets each id's answer, or undefined where the ask threw. Once `live` says no
// (the page was left), no further id is asked and no answer is handed on.
export async function checkAll<T>(ids: readonly string[], ask: (id: string) => Promise<T | undefined>, limit: number, answer: (id: string, got: T | undefined) => void, live: () => boolean = () => true): Promise<void> {
  let next = 0;
  const lane = async () => {
    while (next < ids.length && live()) {
      const id = ids[next++]!;
      let got: T | undefined;
      try {
        got = await ask(id);
      } catch {
        got = undefined;
      }
      if (live()) answer(id, got);
    }
  };
  await Promise.all(Array.from({ length: Math.min(limit, ids.length) }, lane));
}

type Answer = Load<Equivalence> | undefined;
const read = (a: Answer): Equivalence | undefined => (a?.kind === "ok" ? a.data : undefined);
const count = (n: number, one: string, many: string) => (n === 1 ? one : many);

// "2 of 3 machines are the same as the applied configuration. 1 is not the same. 1 could not be told. 1 was not read."
export function checkSummary(answers: readonly Answer[]): string {
  const got = answers.map(read);
  const same = got.filter((b) => b?.verdict === "same").length;
  const differ = got.filter((b) => b?.verdict === "not-same").length;
  const unsure = got.filter((b) => b?.verdict === "cannot-decide").length;
  const unread = got.filter((b) => b === undefined).length;
  return [
    `${same} of ${answers.length} machines are the same as the applied configuration.`,
    differ > 0 && `${differ} ${count(differ, "is", "are")} not the same.`,
    unsure > 0 && `${unsure} could not be told.`,
    unread > 0 && `${unread} ${count(unread, "was", "were")} not read.`,
  ].filter((s) => s !== false).join(" ");
}

function Row({ name, answer, failure }: { name: ReactNode; answer: Answer | "waiting"; failure: (res: never) => ReactNode }) {
  const b = answer === "waiting" ? undefined : read(answer);
  let cell: ReactNode;
  if (answer === "waiting") cell = "Checking";
  else if (b === undefined) {
    const failed = answer !== undefined && answer.kind !== "loading" && answer.kind !== "discarded";
    cell = <><strong>Not read</strong>{failed ? failure(answer as never) : <p>No answer was received.</p>}</>;
  }
  else if (b.verdict === "same") cell = "Same";
  else if (b.verdict === "not-same") {
    const places = (b.differences ?? []).map((d) => safeWord(`${documentWords(d)}, ${placeWords(d.path)}`));
    cell = `Not the same: ${places.length} ${count(places.length, "place", "places")}. ${places.join("; ")}.`;
  } else cell = `Cannot tell: ${b.reason === undefined ? "no reason was given." : (REASON_WORDS[b.reason] ?? "the server gave a reason this console does not know.")}`;
  return <tr><th scope="row">{name}</th><td>{cell}</td></tr>;
}

// `machines` are the release's machines; `name` words one of them, never by identifier.
export function ReleaseCheck({ release, machines, cluster, name }: { release: string; machines: readonly string[]; cluster: string; name: (machine: string) => ReactNode }) {
  const reads = useReads();
  const [answers, setAnswers] = useState<Record<string, Answer>>();
  const [running, setRunning] = useState(false);
  const run = useRef(0);
  // Leaving the page ends the run: no further machine is asked and no answer is kept.
  useEffect(() => () => void ++run.current, []);
  if (machines.length === 0) return null;
  const ask = () => {
    const mine = ++run.current;
    setAnswers({});
    setRunning(true);
    void checkAll(machines, (m) => settledPost<Equivalence>(reads, `/releases/${enc(release)}/machines/${enc(m)}/equivalence-checks`), CHECK_AT_ONCE, (m, got) => {
      setAnswers((was) => ({ ...was, [m]: got }));
    }, () => run.current === mine).then(() => run.current === mine && setRunning(false));
  };
  const done = answers !== undefined && !running;
  return (
    <Panel title="Same as what is applied?">
      <p>Asks, for each machine of this release, whether the release composes the same configuration as the one applied to it. It reads the stored texts only and opens no secret.</p>
      <p><Action label={answers === undefined ? "Check every machine" : "Check again"} needs={["viewer"]} scope={{ cluster }} variant="secondary" busy={running} onClick={ask} /></p>
      {answers !== undefined && (
        <div data-testid="check-all">
          <table>
            <thead><tr><th scope="col">Machine</th><th scope="col">Answer</th></tr></thead>
            <tbody>{machines.map((m) => <Row key={m} name={name(m)} answer={m in answers ? answers[m] : "waiting"} failure={reads.failure as never} />)}</tbody>
          </table>
        </div>
      )}
      {done && (
        <>
          <p data-testid="check-all-summary">{checkSummary(machines.map((m) => answers[m]))}</p>
          <p data-testid="compare-note">{SAME_IS_ABOUT_TEXTS}</p>
        </>
      )}
    </Panel>
  );
}
