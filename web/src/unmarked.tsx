// The list before Save (docs/spec/configuration-editing.md §3 part 3; ginsys/bronzeward#1271, build item 5b): every text value of
// the held document that no mark takes in whole and that is not a reference, for the person to mark. A row is the value's path alone,
// never the value, so that a likely secret is shown in no second place. A listed secret field that still holds a plain value is
// flagged. The list takes no press of its own: it stands above Save, and Save is the one press. It claims no more than it
// reads: text values only, and no list finds every secret.

import { useId, useMemo } from "react";
import { parseAllDocuments } from "yaml";
import { covers, takesWhole } from "./mark-follow.ts";
import { candidates, markLines } from "./marks.tsx";

// The values that name what a document is: a mark on one refuses the whole input, so they are not offered.
const DISCRIMINATOR = /^doc\[\d+\]\/(apiVersion|kind|version)$/;
export const CANNOT_LIST = "The values cannot be listed: the text does not parse as YAML.";
export const MARKED_IN_PART = "marked in part: its other parts are stored as written";

function read(text: string) {
  return parseAllDocuments(text).some((d) => d.errors.length > 0) ? undefined : candidates(text, Number.POSITIVE_INFINITY);
}

export function Unmarked({ document, marks, listed, shared, mark, disabled }: {
  document: string; marks: string; listed: ((path: string) => boolean) | undefined; shared: boolean; mark: (path: string) => void; disabled: boolean;
}) {
  const id = useId();
  const found = useMemo(() => read(document), [document]);
  const lines = markLines(marks);
  const paths = found?.paths.filter((p) => !DISCRIMINATOR.test(p) && !takesWhole(lines, p)) ?? [];
  const left = (found?.unaddressable ?? 0) + (found?.piped ?? 0);
  return (
    <section data-testid="unmarked" aria-labelledby={`${id}-h`}>
      <h4 id={`${id}-h`}>Text values not marked as secret</h4>
      {found === undefined ? <p>{CANNOT_LIST}</p> : (
        <>
          <p>
            {paths.length === 0 ? "There is no unmarked text value to list." : `Save stores these ${paths.length} text values as written unless you mark them.`}
            {" "}Numbers and yes or no values are not listed. The page's list of secret fields does not find every secret.
          </p>
          {left > 0 && <p>{`Values under a key with a line break or "|" cannot be marked here: ${left}.`}</p>}
          {paths.length > 0 && (
            <div className="unmarked" tabIndex={0} role="group" aria-labelledby={`${id}-h`}>
              <ul>
                {paths.map((p, i) => {
                  // Only a mark for a document embedded in it takes this string in: the marks box is the route for the rest.
                  const partly = covers(lines, p);
                  return (
                    <li key={p}>
                      <code id={`${id}-${i}`}>{p}</code>
                      {listed?.(p) === true && <strong> listed secret field</strong>}
                      {partly && <em> {MARKED_IN_PART}</em>}
                      {!shared && !partly && <> <button type="button" className="outline" aria-describedby={`${id}-${i}`} disabled={disabled} onClick={() => mark(p)}>Mark as secret</button></>}
                    </li>
                  );
                })}
              </ul>
            </div>
          )}
        </>
      )}
    </section>
  );
}
