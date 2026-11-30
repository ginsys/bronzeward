// The rendered review of one machine of a release (ginsys/bronzeward#342; journeys §5.5, W6, T6, T7).
// It reads GET /releases/{id}/machines/{m}/review and shows the redacted configuration with every
// redaction token as a badge whose kind is spelled out, a withheld review as its own state, the
// provenance records exactly as served, and what the machine needs next (B18). It sends no write.

import { Fragment as Group, type ReactNode, useState } from "react";
import type { components } from "./api/v1";
import { Head, Id, type Load, Ref, Scroll, short, useItem, usePending, useReads, viewOf } from "./list.tsx";
import { NO_KEEP, positionShown } from "./machine.tsx";
import { NextStep, type Position } from "./nextstep.tsx";
import { planFor, planPath } from "./plan.tsx";
import { Action } from "./shell.tsx";
import { type MachineLike, machineText } from "./machines.tsx";
import { HIDDEN, Status, Withheld } from "./states.tsx";
import { Named, useBody, useReleaseNames, useReleaseTitle } from "./titles.tsx";
import { type Applied, HostnameLines } from "./hostname.tsx";
import { safeWord } from "./safe.ts";
import { firstSentence, Note, PageHead, Panel } from "./layout.tsx";
import { DIFFERS_IN_FORM_ONLY, FORM_ONLY_NOTE, REVIEW_NOTE, THE_MACHINE } from "./words.ts";

type S = components["schemas"];
type Review = S["ReviewBody"];
type Machine = S["MachineBody"];
type Prov = S["ProvenanceRecord"];

const enc = encodeURIComponent;

// A rendered review's path, or undefined when either identifier is not of its kind (a release `rel_…`, a machine
// `mch_…`). That also refuses a dot-only identifier, which a browser would read as a path step. Each identifier
// is one encoded segment, so no identifier can change the path.
export function reviewPath(release: string, machine: string): string | undefined {
  if (viewOf(release) !== "releases" || viewOf(machine) !== "machines") return undefined;
  return `/releases/${enc(release)}/machines/${enc(machine)}`;
}

// The release and the machine a path names, decoded; undefined when it is no review path, a segment is not valid
// encoding, or an identifier is not of its kind.
export function reviewIds(path: string): [release: string, machine: string] | undefined {
  const m = /^\/releases\/([^/]+)\/machines\/([^/]+)$/.exec(path);
  if (m === null) return undefined;
  try {
    const ids: [string, string] = [decodeURIComponent(m[1]!), decodeURIComponent(m[2]!)];
    return reviewPath(...ids) === undefined ? undefined : ids;
  } catch {
    return undefined;
  }
}

// compilation §8.3: `<redacted:REF@VERSION>`, `<redacted:REF@VERSION#N>`, `<redacted:schema>`, `<redacted:value>`,
// `<redacted:paired>` and `<redacted>`. A name is segments of lowercase letters, digits and hyphens joined by `/`
// (compilation §5.1), so text outside that grammar stays text. A token inside embedded JSON has its angle brackets
// written as Unicode escapes (§8.3); the page cannot tell that from a YAML value that spells the same characters,
// so it shows the escaped form as the text it is and never as a badge.
const SEGMENT = "[a-z0-9](?:[a-z0-9-]*[a-z0-9])?";
const TOKEN = new RegExp(`<redacted(?::(?:(schema|value|paired)|(${SEGMENT}(?:/${SEGMENT})*)@([1-9][0-9]*)(?:#([0-9]+))?))?>`, "g");

export type Part = { text: string } | { token: string; label: string };

// What a token says in words, so no reader takes it for a literal value.
export function tokenLabel(ref: string | undefined, version: string | undefined, member: string | undefined): string {
  if (ref === undefined) return "redacted";
  if (version !== undefined) return `secret ${ref}, version ${version}${member === undefined ? "" : `, member ${member}`}`;
  if (ref === "schema") return "secret, marked by the pinned machinery";
  if (ref === "value") return "secret, a copy of a resolved value";
  if (ref === "paired") return "redacted, paired with a secret";
  return "redacted";
}

// The configuration split into its text and its tokens, in order. Concatenating the text and the tokens
// gives the configuration back.
export function parts(configuration: string): Part[] {
  const out: Part[] = [];
  let at = 0;
  for (const m of configuration.matchAll(TOKEN)) {
    const i = m.index as number;
    if (i > at) out.push({ text: configuration.slice(at, i) });
    out.push({ token: m[0], label: tokenLabel(m[1] ?? m[2], m[3], m[4]) });
    at = i + m[0].length;
  }
  if (at < configuration.length) out.push({ text: configuration.slice(at) });
  return out;
}

// The steps of the machine's position that name a plan or an operation open on it. For the machine's Desired
// release the page draws the position's own line then (operator experience §2.3) and nothing from `releaseNote`:
// one function words a machine with a plan or an operation open, the other words the rest. A plan or an operation
// open for a machine whose Desired is another release is not about this release, so that page keeps its sentence.
const OPEN_STEPS = ["operation-in-flight", "operation-unresolved", "awaiting-approval", "awaiting-dispatch"];
export const positionOwns = (p: Position, release: string): boolean => p.machine.desired === release && OPEN_STEPS.includes(p.step);

// What this release is to the machine (B18), from its Desired, Applied and pendingConvergence. It says nothing of
// what was sent: the machine record cannot show that, and a plan or an operation open on it is the position's line.
export function releaseNote(release: string, m: Pick<Machine, "desired" | "applied" | "pendingConvergence"> & Partial<Pick<Machine, "openDrift" | "formOnly">>, name: (release: string) => string = short): string {
  if (m.desired !== release) {
    return `This release is not the Desired release of this machine${m.desired === null ? "" : ` (Desired is ${name(m.desired)})`}, so it needs no step for this release.`;
  }
  if (m.applied === null) return "This machine has no Applied configuration. Adopt it first (an adopt plan): an apply-config plan is refused until then. Nothing has been sent to it.";
  // An open drift means the node differs from what Bronzeward recorded, whatever Desired and Applied say: the machine page
  // gives the next step (adopt the node's configuration, or revert it), so this page claims neither "nothing left to send" nor a send.
  if (m.openDrift != null) return "The node differs from what Bronzeward recorded for this machine. The machine page says what to do next.";
  // The server's pendingConvergence says whether the node's configuration differs from this release's (operator-experience §2.4).
  // After an adoption Applied can equal Desired while it does; after a publication Applied can name another release while it does not.
  const same = m.applied.release === release;
  if (m.formOnly === true) return `${DIFFERS_IN_FORM_ONLY}: ${same ? "this release is Desired and Applied on this machine" : `this release is Desired on this machine, whose Applied configuration is release ${name(m.applied.release)}`}. ${FORM_ONLY_NOTE} An apply-config plan sends this release to it.`;
  if (m.pendingConvergence) {
    return `${same ? `This release is Desired and Applied on this machine, but its configuration differs from what Bronzeward applied.` : `This machine has an Applied configuration (release ${name(m.applied.release)}) that differs from this release.`} An apply-config plan sends this release to it.`;
  }
  return same
    ? "This release is the one Applied on this machine. Nothing is left to send."
    : `This release carries this machine's Applied configuration (release ${name(m.applied.release)}) unchanged. Nothing is left to send.`;
}

export const EMPTY_NOTE = "A field that shows as empty is empty in the rendered review. A redacted field shows as a badge, so an empty one was not redacted.";
export const PROVENANCE_LIMIT = "Provenance covers secret references only; other fields are not traced.";
export const NO_PROVENANCE = "No secret reference was rendered into this configuration.";

// Text with each redaction token as a badge, so a path with a redacted segment reads as the document does.
function Marked({ text }: { text: string }) {
  return <>{parts(text).map((p, i) => ("text" in p ? <Group key={i}>{p.text}</Group> : <span key={i} className="badge" title={p.token}>[{p.label}]</span>))}</>;
}

const outcome = (r: Prov): ReactNode =>
  r.overriddenBy == null ? (r.output == null ? "none" : <Marked text={r.output} />) : <>overridden by <Id id={r.overriddenBy.revision} /></>;

const COLS = ["Reference", "Version", "Source revision", "Path in the source revision", "Output path or overriding revision"] as const;
const keyOf = (r: Prov) => `${r.reference}@${r.version}:${r.member ?? ""}:${r.source.revision}:${r.source.occurrence}`;

function Provenance({ records }: { records: readonly Prov[] }) {
  return (
    <Panel title="Provenance (secret references only)">
      {records.length === 0 ? <p>{NO_PROVENANCE}</p> : (
        <Scroll label="Provenance" testid="provenance">
          <Head cols={COLS} />
          <tbody>
            {records.map((r) => (
              <tr key={keyOf(r)}>
                <th scope="row">{r.reference}{r.member == null ? "" : ` (member ${r.member})`}</th>
                <td>{r.version}</td>
                <td><Id id={r.source.revision} /></td>
                <td><Marked text={r.source.path} /></td>
                <td>{outcome(r)}</td>
              </tr>
            ))}
          </tbody>
        </Scroll>
      )}
      <p>{PROVENANCE_LIMIT}</p>
    </Panel>
  );
}

export function Document({ configuration }: { configuration: string }) {
  return (
    <section aria-label="Rendered configuration, redacted">
      <pre data-testid="document">
        <Marked text={configuration} />
      </pre>
    </section>
  );
}

// What the machine's last applied release recorded for its hostname, from the position and that release's read. Only a
// hostname taken from the machine's name is compared, so any other source reads nothing: a position not read yet is
// pending, and one that failed, or a release that gave no body or no entry for the machine, is unread.
export function appliedHostname(pos: Load<Position>, release: S["ReleaseBody"] | null | undefined, machine: string): Applied {
  if (pos.kind === "loading" || pos.kind === "discarded") return { state: "pending" };
  if (pos.kind !== "ok") return { state: "unread" };
  if (pos.data.machine.applied == null) return { state: "none" };
  if (release === undefined) return { state: "pending" };
  if (release === null) return { state: "unread" };
  const entry = release.machines.find((x) => x.machine === machine);
  return entry === undefined ? { state: "unread" } : { state: "known", hostname: entry.hostname };
}

// What the review says, from a body as the server serves it.
export function ReviewBody({ r, machine, applied = { state: "pending" } }: { r: Review; machine?: MachineLike; applied?: Applied }) {
  return (
    <>
      {r.configuration !== null && <Note line={firstSentence(REVIEW_NOTE)} parts={[REVIEW_NOTE]} />}
      <Panel title="Details">
        <dl>
          <dt>Release</dt><dd><Named id={r.release} /></dd>
          <dt>Machine</dt><dd>{viewOf(r.machine) !== "machines" ? <Id id={r.machine} /> : <Ref to={`/machines/${encodeURIComponent(r.machine)}`} id={r.machine}>{machine === undefined ? undefined : machineText(machine)}</Ref>}</dd>
          <dt>Validated in mode</dt><dd>{safeWord(r.mode)}</dd>
        </dl>
        <HostnameLines hostname={r.hostname} applied={applied} current={machine?.name === undefined ? undefined : typeof machine.name === "string" ? machine.name : null} />
      </Panel>
      <Panel title="Rendered configuration" label="The rendered configuration">
        {r.hidden === true ? <Status testid="hidden-copy">{HIDDEN}</Status> : r.configuration === null ? <Withheld /> : <><Document configuration={r.configuration} /><p>{EMPTY_NOTE}</p></>}
      </Panel>
      {r.hidden !== true && <Provenance records={r.provenance} />}
    </>
  );
}

// [Plan adopt] or [Plan apply]: opens the creation page for this release and machine. It sends nothing.
function PlanButton({ release, machine, m }: { release: string; machine: string; m: Machine }) {
  const { go } = useReads();
  const op = planFor(release, m);
  if (op === undefined) return null;
  return <p><Action label={op === "adopt" ? "Plan adopt" : "Plan apply"} needs={["publisher"]} onClick={() => go(planPath(release, machine, op))} /></p>;
}

// The page's next step. A position that was not read draws the failure and a way to read again, and no sentence, line or
// plan button: the button depends on the answer, so the page does not guess (the machine page removes its line instead,
// operator experience §2.3).
export function NextStepSection({ release, machine, pos, readAgain }: { release: string; machine: string; pos: Load<Position>; readAgain: () => void }) {
  const pending = usePending(pos, "the machine's position");
  const m = pos.kind === "ok" ? pos.data.machine : undefined;
  const name = useReleaseNames(m?.desired, m?.applied?.release);
  if (pos.kind !== "ok") {
    return <>{pending}{pos.kind !== "loading" && pos.kind !== "discarded" && <p><button type="button" onClick={readAgain}>Read again</button></p>}</>;
  }
  const { position, recovery } = positionShown(pos);
  if (position !== undefined && positionOwns(position, release)) return <NextStep position={position} recovery={recovery} />;
  return (
    <>
      <p data-testid="next-step">{releaseNote(release, pos.data.machine, name)}</p>
      <PlanButton release={release} machine={machine} m={pos.data.machine} />
    </>
  );
}

export function ReviewItem({ release, machine }: { release: string; machine: string }) {
  // [Read again] reads the whole page again: the review and the position share one counter.
  const [n, readAgain] = useState(0);
  const releaseTitle = useReleaseTitle(release) ?? short(release);
  const review = useItem<Review>(`/releases/${enc(release)}/machines/${enc(machine)}/review`, undefined, n);
  const pending = usePending(review, "the rendered review");
  // The position holds the machine record, so the page's name and address cost no further read.
  const pos = useItem<Position>(`/machines/${enc(machine)}/position`, NO_KEEP, n);
  const held = pos.kind === "ok" ? pos.data.machine : undefined;
  // Only a hostname taken from the machine's name is compared with the release last applied to the machine.
  const named = review.kind === "ok" && review.data.hostname?.source === "machine-name";
  const last = named ? held?.applied?.release : undefined;
  const was = useBody<S["ReleaseBody"]>(last === undefined ? undefined : `/releases/${enc(last)}`);
  const applied = named ? appliedHostname(pos, was, machine) : undefined;
  return (
    <>
      <PageHead heading={<>Rendered configuration of {held === undefined ? THE_MACHINE : machineText(held)} in release {releaseTitle}</>}
        actions={<Ref to={`/releases/${enc(release)}`} id={release} button="outline">Back to the release</Ref>} />
      {review.kind === "ok" ? <ReviewBody r={review.data} {...(held !== undefined && { machine: held })} {...(applied !== undefined && { applied })} /> : pending}
      <Panel title="Next step">
        <NextStepSection release={release} machine={machine} pos={pos} readAgain={() => readAgain((x) => x + 1)} />
      </Panel>
    </>
  );
}
