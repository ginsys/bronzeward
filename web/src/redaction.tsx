// A redaction token as a badge (docs/spec/compilation.md §8.3), for every page that shows a release's redacted configuration: the
// rendered review and the machine page. The page has no value to show for a secret, so each token reads as what it is in words.

import { Fragment as Group } from "react";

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

// Text with each redaction token as a badge, so a path with a redacted segment reads as the document does.
export function Marked({ text }: { text: string }) {
  return <>{parts(text).map((p, i) => ("text" in p ? <Group key={i}>{p.text}</Group> : <span key={i} className="badge ended" title={p.token}>[{p.label}]</span>))}</>;
}
