// The New fragment page (ginsys/bronzeward#1543, step 2; operator experience §5.4): a shared fragment starts from a Talos version
// and a name, not from a cluster. The draft that collects it still belongs to a cluster, so the page ends in the choice of that
// draft (start-change.tsx), and the editor it opens carries the version (draft-paths.ts), keeps it, and sends it with the first Save.

import { useId, useState } from "react";
import type { components } from "./api/v1";
import { Note, PageHead, Panel } from "./layout.tsx";
import { usePublished } from "./published.tsx";
import { StartChange } from "./start-change.tsx";
import { contractsWithForm } from "./talos-schema.ts";
import { inSection } from "./where.tsx";
import { CONTRACT_REVISION } from "./shared-writes.ts";
import { useServerRevision } from "./shell.tsx";
import { contractRefused, NEW_FRAGMENT_CHANGE, NEW_FRAGMENT_CHECKING, NEW_FRAGMENT_HEADING, NEW_FRAGMENT_NAME, NEW_FRAGMENT_NAME_FIRST, NEW_FRAGMENT_NO_VERSION, NEW_FRAGMENT_NOT_CHECKED, NEW_FRAGMENT_NOTE, NEW_FRAGMENT_TAKEN, NEW_FRAGMENT_VERSION } from "./words.ts";
import { NO_ASSIST } from "./forms.tsx";

type S = components["schemas"];

// The versions this console can list documents for, newest last by their numbers (v1.9 before v1.14), never by their text.
export const sortVersions = (list: readonly string[]) =>
  [...list].sort((a, b) => {
    const [ax = 0, ay = 0] = /^v(\d+)\.(\d+)$/.exec(a)?.slice(1).map(Number) ?? [];
    const [bx = 0, by = 0] = /^v(\d+)\.(\d+)$/.exec(b)?.slice(1).map(Number) ?? [];
    return ax - bx || ay - by;
  });
const versions = () => sortVersions(contractsWithForm());

export function NewFragment() {
  const id = useId();
  const revision = useServerRevision();
  const known = versions();
  const [version, setVersion] = useState(known.at(-1) ?? "");
  const [name, setName] = useState("");
  const trimmed = name.trim();
  // Once the choice of the draft is open the name and the version stay as they are, since a draft made for them opens their editor;
  // starting again is a press of its own, which drops that choice.
  const [locked, lock] = useState(false);
  const [making, make] = useState(false);
  const [attempt, again] = useState(0);
  // A new fragment takes a name no shared fragment holds: Save of an existing one would revise it, which is the editor's own way in.
  const library = usePublished<S["FragmentRevisionBody"]>("fragment", trimmed, true, "", 0);
  const free = library.state === "reading" ? NEW_FRAGMENT_CHECKING : library.state === "failed" ? NEW_FRAGMENT_NOT_CHECKED : library.state === "shown" ? NEW_FRAGMENT_TAKEN : undefined;
  return (
    <>
      <PageHead heading={NEW_FRAGMENT_HEADING} where={inSection("/sources")} />
      <Note line={NEW_FRAGMENT_NOTE} parts={[NEW_FRAGMENT_NOTE]} />
      <Panel title={NEW_FRAGMENT_HEADING}>
        {revision !== undefined && revision < CONTRACT_REVISION ? <p role="status">{contractRefused(revision)}</p> : known.length === 0 ? <p role="status">{NEW_FRAGMENT_NO_VERSION}</p> : (
          <>
            <p>
              <label htmlFor={`${id}-v`}>{NEW_FRAGMENT_VERSION}</label>{" "}
              <select id={`${id}-v`} value={version} disabled={locked} onChange={(e) => setVersion(e.target.value)}>
                {known.map((v) => <option key={v} value={v}>{v}</option>)}
              </select>
            </p>
            <p>
              <label htmlFor={`${id}-n`}>{NEW_FRAGMENT_NAME}</label>{" "}
              <input id={`${id}-n`} type="text" value={name} readOnly={locked} onChange={(e) => setName(e.target.value)} {...NO_ASSIST} />
              {locked && <>{" "}<button type="button" disabled={making} onClick={() => { lock(false); again((a) => a + 1); }}>{NEW_FRAGMENT_CHANGE}</button></>}
            </p>
            {trimmed === "" ? <p className="help" role="status">{NEW_FRAGMENT_NAME_FIRST}</p> : free !== undefined ? <p role="status">{free}</p> : (
              <StartChange
                key={attempt}
                onOpen={() => lock(true)}
                onBusy={make}
                target={{ kind: "fragment", name: trimmed, shared: true, contract: version }}
                cluster={null}
                what={`New fragment ${trimmed}`}
                label="Choose a draft"
              />
            )}
          </>
        )}
      </Panel>
    </>
  );
}
