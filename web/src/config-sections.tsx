// A release's redacted configuration as sections of key and value, with the text one press away (docs/design/console-pages.md §2.4,
// ginsys/bronzeward#1352 row 8). It is the parsed view of an imported configuration (parsed-document.ts, config-fields.tsx) over the
// text the release's review serves, so it adds no parser and no read of its own. Each redaction token is a badge in the fields and in the
// text, and nothing here knows which fragment set a field: the server does not say (client contracts L1).

import { useRef, useState } from "react";
import { ConfigFields } from "./config-fields.tsx";
import type { DocView } from "./config-tree.ts";
import { useParsedDocument } from "./parsed-document.ts";
import { Marked } from "./redaction.tsx";
import { Status } from "./states.tsx";

// The configuration as text, each redaction token as a badge.
export function Document({ configuration }: { configuration: string }) {
  return (
    <section aria-label="Rendered configuration, redacted">
      <pre data-testid="document">
        <Marked text={configuration} />
      </pre>
    </section>
  );
}

const show = (text: string) => <Marked text={text} />;

/**
 * The fields, with Fields and Text to choose between them, for the text of a machine's rendered review. The fields are read with the
 * schema of the machine's cluster's contract. Where there are none, one sentence says why and the text is shown, with nothing to choose.
 */
export function ConfigSections({ text, machine, label }: { text: string; machine: string | null | undefined; label: string }) {
  const parsed = useParsedDocument(text, machine);
  const [raw, setRaw] = useState(false);
  // The fields last drawn for this text and machine. A page's advance resets the bodies the contract is read from, so the parsed view
  // reads again for a moment; those fields, the chips and the focus on a chip stay as they were until it answers.
  const drawn = useRef<{ text: string; machine: string | null | undefined; docs: readonly DocView[] }>(undefined);
  const kept = drawn.current?.text === text && drawn.current.machine === machine ? drawn.current.docs : undefined;
  const docs = parsed?.state === "fields" ? parsed.docs : parsed?.state === "reading" ? kept : undefined;
  // A state that replaces the fields (none) ends them: a later read again must not bring them back.
  if (parsed?.state === "fields") drawn.current = { text, machine, docs: parsed.docs };
  else if (parsed?.state === "none") drawn.current = undefined;
  if (docs === undefined) {
    if (parsed?.state === "reading") return <Status testid="fields-status">Reading the fields.</Status>;
    return (
      <>
        {parsed?.state === "none" && <p data-testid="no-fields">{parsed.sentence}</p>}
        <Document configuration={text} />
      </>
    );
  }
  const chip = (word: string, pressed: boolean, to: boolean) => (
    <button type="button" className="outline chip" aria-pressed={pressed} onClick={() => setRaw(to)}>{word}</button>
  );
  return (
    <>
      <div className="chips" role="group" aria-label="Show the configuration as">
        {chip("Fields", !raw, false)}
        {chip("Text", raw, true)}
      </div>
      {raw ? <Document configuration={text} /> : <ConfigFields docs={docs} label={label} show={show} help={false} />}
    </>
  );
}
