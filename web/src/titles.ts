// The titles of releases, plans and operations (client contracts A8, gap G26): each built from fields
// the bodies carry, with the identifier kept as the stable reference. The bodies a title names, the draft,
// release, plan, ingestion and machine, are read by the store in bodies.ts.

import type { components } from "./api/v1";
import { SAFE, safeText, safeWord } from "./safe.ts";
import { when } from "./states.tsx";
import { ACT_WORDS, NAME_NOT_READ, NAME_NOT_SHOWN, revisionWords, UNTITLED_DRAFT } from "./words.ts";

type S = components["schemas"];

// A draft's title is an author's text: shown only when safe (A8 rule 3), else undefined.
export const draftText = (d: Pick<S["DraftBody"], "title"> | null | undefined): string | undefined =>
  d != null && SAFE.test(d.title) ? d.title : undefined;

// A draft's name: its title where safe, else "Untitled draft" (A8 rule 3); undefined where the draft is not read.
export const draftName = (d: Pick<S["DraftBody"], "title"> | null | undefined): string | undefined =>
  d == null ? undefined : draftText(d) ?? UNTITLED_DRAFT;


// A draft in a sentence: its title in quotes where the title is safe text, else "Untitled draft".
export const draftCalled = (d: Pick<S["DraftBody"], "title">): string => {
  const title = draftText(d);
  return title === undefined ? UNTITLED_DRAFT : `"${title}"`;
};

// An act's action in words; one this client has no words for (or whose name is one of an object's own, such as
// "constructor") is the server's own word, as safe text.
export const actWords = (action: string): string => (Object.hasOwn(ACT_WORDS, action) ? ACT_WORDS[action]! : safeWord(action));

// Labels that read alike are numbered so a choice can still tell them apart, with nothing of an identifier: the second of three
// "Untitled draft (revision 2)" reads "Untitled draft (revision 2), 2 of 3". A label that is alone stays as it is.
// Labels are alike as an option shows them: a run of HTML's white space is one space, and none stands at either end.
const asOption = (label: string) => label.replace(/[\t\n\f\r ]+/g, " ").replace(/^ | $/g, "");
export const distinct = (labels: readonly string[]): string[] => {
  const total = new Map<string, number>();
  for (const l of labels) total.set(asOption(l), (total.get(asOption(l)) ?? 0) + 1);
  const seen = new Map<string, number>();
  return labels.map((l) => {
    const key = asOption(l);
    if (total.get(key) === 1) return l;
    const n = (seen.get(key) ?? 0) + 1;
    seen.set(key, n);
    return `${l}, ${n} of ${total.get(key)}`;
  });
};

// An assignment has no name: it is named by the machine it covers (a list row and a revision's heading both use this).
export const assignmentName = (machine: string): string => `Assignment of ${machine}`;

// A source revision named by what it belongs to, as a provenance row shows it (ginsys/bronzeward#1409): "Fragment office-labels,
// revision 3", "Profile base, revision 2", "Assignment of cp1, revision 2". `name` is the fragment's or profile's name as its revision
// body gives it, or, for an assignment, the machine's text; undefined where it was not read says "(name not read)", and a fragment's or
// profile's name that is not safe text says "(name not shown)". The number reads "a revision" where it was not read.
export function revisionSource(kind: "Fragment" | "Profile" | "Assignment", name: string | undefined, number: number | null | undefined): string {
  const what = kind === "Assignment" ? (name === undefined ? `Assignment ${NAME_NOT_READ}` : assignmentName(name)) : `${kind} ${name === undefined ? NAME_NOT_READ : safeText(name) ?? NAME_NOT_SHOWN}`;
  return `${what}, ${revisionWords(number)}`;
}

// A dependency by its object and version, in its page's heading and in its list row; an object that is not safe
// text (A8 rule 3) leaves the kind alone: no identifier is shown (design console-pages §6).
export const dependencyName = (d: Pick<S["DependencyBody"], "id" | "object" | "version">): string => {
  const object = safeText(d.object);
  return object === undefined ? "Dependency" : `Dependency ${object}, version ${d.version}`;
};

// What a release, plan or operation link says where the title cannot be built: the kind of thing with its date.
export const releaseFallback = (r: Pick<S["ReleaseBody"], "publishedAt">): string => `Release, published ${when(r.publishedAt)}`;
export const planFallback = (p: Pick<S["PlanBody"], "createdAt">): string => `Plan, created ${when(p.createdAt)}`;
export const operationFallback = (o: Pick<S["OperationBody"], "kind" | "createdAt">): string => `Operation (${safeWord(o.kind)}), ${when(o.createdAt)}`;

export const releaseTitle =(r: Pick<S["ReleaseBody"], "publishedAt">, d: Pick<S["DraftBody"], "title"> | null | undefined): string | undefined => {
  const text = draftName(d);
  return text === undefined ? undefined : `${text}, published ${when(r.publishedAt)}`;
};

export const planTitle = (p: Pick<S["PlanBody"], "operation">, machine: string, release: string | undefined): string | undefined =>
  release === undefined ? undefined : `${p.operation === "adopt" ? "Adopt" : "Apply"} of ${machine} to ${release}`;

// A machine's imported configuration, as a link and, with the date, as its page's title. An import base has
// no number a person could read, so the day it was imported is what tells two of one machine apart.
export const importedConfiguration = (machine: string | undefined): string => (machine === undefined ? "Imported configuration" : `Imported configuration of ${machine}`);
export const importedConfigurationTitle = (machine: string | undefined, createdAt: string): string => `${importedConfiguration(machine)}, imported ${when(createdAt)}`;
// A revision of a fragment, profile or assignment has no number either: what it revises and when it was saved.
export const savedTitle = (what: string, createdAt: string): string => `${what}, saved ${when(createdAt)}`;

// `parts` holds the text of what the operation's subject names, each undefined where the subject names
// nothing of the kind or the read gave none: a draft's title, a machine's text, a plan's title.
export function operationTitle(kind: string, parts: { draft?: string | undefined; machine?: string | undefined; plan?: string | undefined }): string | undefined {
  switch (kind) {
    case "publish": return parts.draft === undefined ? undefined : `Publish of ${parts.draft}`;
    case "ingest": return parts.machine === undefined ? "Import" : `Import of ${parts.machine}`;
    case "apply-config":
    case "adopt": return parts.plan;
    default: return undefined;
  }
}

// A dependency alert's sentence after its subject (the dependency, named once by the row), from its kind and reason
// (dependency monitor section 6.2). `unknown` covers every reason, so `regression` and `persistent` claim only that
// the version cannot be confirmed, and the deleted-or-restored caveat is the specification's own for an absent version.
// A kind of no dependency, or one this client does not know, is a whole sentence: `subject` is false for it.
export function alertSentence(a: Pick<S["AlertBody"], "kind" | "reason" | "deletion">): { subject: boolean; text: string } {
  switch (a.kind) {
    case "lost": return { subject: true, text: "is lost: the provider no longer has this version." };
    case "blocked": return { subject: true, text: "is blocked. The block can be undone; the Reason column says how." };
    case "regression":
      return { subject: true, text: `can no longer be confirmed. It was found before.${a.reason === "absent" ? " The provider may have deleted it, or been restored from a backup older than Bronzeward's database." : ""}` };
    case "persistent": return { subject: true, text: "still cannot be confirmed." };
    case "deletion-scheduled": return { subject: true, text: a.deletion == null || Number.isNaN(Date.parse(a.deletion)) ? "is scheduled for deletion." : `is scheduled for deletion on ${when(a.deletion)}.` };
    case "monitor-stalled": return { subject: false, text: "The dependency monitor has stopped making progress." };
    default: return { subject: false, text: safeText(a.kind) === undefined ? "Alert." : `Alert of kind ${a.kind}.` };
  }
}
