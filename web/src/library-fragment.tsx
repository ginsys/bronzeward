// A fragment of the library (persistence and API §3.1.3, ginsys/bronzeward#1732): New fragment and the Save of a fragment's own
// page. Neither goes through a draft and neither asks for a layer: Save is PUT /library/fragments/{name}, with the revision
// whose text the page read as its precondition.

import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { components } from "./api/v1";
import { ConfigFields, type Places } from "./config-fields.tsx";
import { NewDocument } from "./config-new-document.tsx";
import { doneOnce, EMPTY, formEdits, type Held, NO_SETTINGS, WriteResult } from "./drafts.tsx";
import { NO_ASSIST, startsNew, useSend, useUnsaved, useWrites } from "./forms.tsx";
import { Note, PageHead, Panel } from "./layout.tsx";
import { Ref, useSettled } from "./list.tsx";
import { useParsed } from "./parsed-document.ts";
import { isStaleBase } from "./published.tsx";
import { safeText } from "./safe.ts";
import { useGate, useRolesFor, useServerRevision } from "./shell.tsx";
import { Status } from "./states.tsx";
import { contractsWithForm } from "./talos-schema.ts";
import { ClusterLink } from "./titles.tsx";
import { inSection } from "./where.tsx";
import {
  libraryBase, libraryNeedsRevision, libraryProfileKeeps, librarySaved, LIBRARY_BAD_NAME, LIBRARY_FIRST_NAME, LIBRARY_FIRST_SETTING,
  LIBRARY_NAME_EXISTS, LIBRARY_NO_SECRET, LIBRARY_NOT_USED, LIBRARY_STORED_NOTHING, LIBRARY_TAKEN_OUT, LIBRARY_TEXT_NOT_READ,
  LIBRARY_THEIR_TEXT, LIBRARY_UNCHANGED, LIBRARY_USED, NAME_NOT_SHOWN, NEW_FRAGMENT_HEADING, NEW_FRAGMENT_NAME,
  NEW_FRAGMENT_NO_VERSION, NEW_FRAGMENT_NOTE, NEW_FRAGMENT_VERSION, NONE_YOU_MAY_SEE,
} from "./words.ts";

type S = components["schemas"];
type Fragment = S["FragmentBody"];
const enc = encodeURIComponent;

// The first API revision with PUT /library/fragments/{name}.
const SAVE_REVISION = 57;

// A source name as the server takes it (internal/api): a name it would refuse goes into no request address.
export const validName = (name: string) => name.length <= 63 && /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/.test(name);

// The versions this console can list documents for, newest last by their numbers (v1.9 before v1.14), never by their text.
export const sortVersions = (list: readonly string[]) =>
  [...list].sort((a, b) => {
    const [ax = 0, ay = 0] = /^v(\d+)\.(\d+)$/.exec(a)?.slice(1).map(Number) ?? [];
    const [bx = 0, by = 0] = /^v(\d+)\.(\d+)$/.exec(b)?.slice(1).map(Number) ?? [];
    return ax - bx || ay - by;
  });

export const called = (name: string) => safeText(name) ?? NAME_NOT_SHOWN;

// What the head holds now, read after a Save was refused as stale.
type Theirs = { base: string | undefined; number: number | null; document: string };

// The editor of one library fragment. It holds its own text from the first read, and no later answer replaces it.
// `head` is the fragment's identifier, undefined for a new name. `opened` is the revision whose text `initial` is. `onSaved`
// is told of every save the server took, with its answer where that was readable; `onOpen` whether a save is still open.
function Editor({ name, head, contract, opened, initial, onSaved, onOpen }: { name: string; head?: string | undefined; contract: string; opened?: string | undefined; initial: string; onSaved: (saved?: Fragment) => void; onOpen?: (open: boolean) => void }) {
  const revision = useServerRevision();
  const read = useSettled();
  const gate = useGate(["author"], "installation");
  const locked = !useRolesFor("installation").includes("author");
  const writes = useWrites()!;
  const [held, hold] = useState<Held>({ ...EMPTY, document: initial });
  const [saved, setSaved] = useState(initial);
  const [base, setBase] = useState(opened);
  const [note, say] = useState<string>();
  const setNote = (text?: string) => say(text);
  const [theirs, setTheirs] = useState<Theirs>();
  const [asText, setAsText] = useState(false);
  const [w, send] = useSend();
  const places = useRef<Places>(new WeakMap());
  // The text of the open write: a press while it is open sends nothing, so it does not change this.
  const sent = useRef("");
  const reason = useId();
  const parsed = useParsed(held.document, contract, true, "");
  const docs = parsed?.state === "fields" ? parsed.docs : [];
  const hasForm = docs.length > 0;
  const kinds = useMemo(() => (parsed?.state === "fields" ? parsed.kinds?.(true) : undefined), [parsed]);
  const starting = kinds !== undefined && !hasForm && !asText;
  const why = parsed?.state === "none" ? parsed.sentence : parsed?.state === "fields" && !hasForm && !starting ? NO_SETTINGS : undefined;
  const { edited, rowsEdited, added, secrets, addedDocument } = formEdits({ held, hold, setNote, shared: true, parsed });
  const label = name === "" ? "(new)" : called(name);
  useUnsaved(`fragment ${label} of the library`, held.document !== saved);

  const o = w?.outcome;
  const open = !startsNew(writes, w);
  useEffect(() => onOpen?.(open), [open]);
  useEffect(() => {
    const done = doneOnce(w);
    const body = done?.data as Partial<Fragment> | null | undefined;
    if (done !== undefined) {
      setSaved(sent.current);
      const named = typeof body?.revision === "string" ? (body as Fragment) : undefined;
      if (named !== undefined) setBase(named.revision!);
      onSaved(named);
    }
    if (isStaleBase(o) && head !== undefined) void readTheirs();
  }, [o]);

  async function readTheirs() {
    const f = await read<Fragment>(`/fragments/${enc(head!)}`);
    if (f?.kind !== "ok") return setNote(LIBRARY_TEXT_NOT_READ);
    if (f.data.revision === null) return setTheirs({ base: undefined, number: null, document: "" });
    const r = await read<S["FragmentRevisionBody"]>(`/fragment-revisions/${enc(f.data.revision)}`);
    if (r?.kind !== "ok") return setNote(LIBRARY_TEXT_NOT_READ);
    setTheirs({ base: f.data.revision, number: r.data.number, document: r.data.document });
  }

  const blocked = revision !== undefined && revision < SAVE_REVISION ? libraryNeedsRevision(revision, SAVE_REVISION)
    : name === "" ? LIBRARY_FIRST_NAME
    : head === undefined && !validName(name) ? LIBRARY_BAD_NAME
    : held.document.trim() === "" ? LIBRARY_FIRST_SETTING
    : head !== undefined && base !== undefined && held.document === saved ? LIBRARY_UNCHANGED
    : undefined;
  const sending = w !== undefined && w.outcome === undefined;
  const save = () => {
    setNote();
    setTheirs(undefined);
    if (startsNew(writes, w)) sent.current = held.document;
    send({
      method: "PUT", path: `/library/fragments/${enc(name)}`, ingests: true, resource: head === undefined ? "/sources" : `/fragments/${head}`,
      body: { document: held.document, contract, ...(base !== undefined && { baseRevision: base }) },
    });
  };

  return (
    <>
      <p>{LIBRARY_NO_SECRET}</p>
      {(hasForm || kinds !== undefined) && <p><button type="button" className="outline" onClick={() => setAsText((t) => !t)}>{(hasForm && !asText) || starting ? "Edit as text" : "Edit as fields"}</button></p>}
      {hasForm && !asText ? (
        <>
          <ConfigFields docs={docs} label={`Fields of fragment ${label}`} change={edited} rows={rowsEdited} secrets={secrets} add={added} places={places.current} disabled={locked} />
          {kinds !== undefined && <NewDocument kinds={kinds} contract={contract} shared secrets={secrets} disabled={locked} first={false} onAdd={addedDocument} onText={() => setAsText(true)} />}
        </>
      ) : starting ? (
        <NewDocument kinds={kinds} contract={contract} shared secrets={secrets} disabled={locked} first onAdd={addedDocument} onText={() => setAsText(true)} />
      ) : (
        <>
          {why !== undefined && <p data-testid="no-form">{why}</p>}
          <p><label>Document <textarea value={held.document} onChange={(e) => { setAsText(true); hold({ ...held, document: e.target.value }); }} readOnly={locked} rows={16} cols={80} {...NO_ASSIST} /></label></p>
        </>
      )}
      <p className="after-form">
        <button type="button" onClick={save} disabled={gate !== undefined || blocked !== undefined || sending} aria-describedby={gate !== undefined || blocked !== undefined ? reason : undefined}>Save</button>
        {(gate ?? blocked) !== undefined && <span id={reason}> {gate ?? blocked}</span>}
      </p>
      {note !== undefined && <Status testid="editor-note">{note}</Status>}
      <div data-testid="library-write">
        <WriteResult w={w} done={(data) => <Saved kind="fragments" name={name} body={data as Fragment} />} />
        {o?.kind === "refused" && <p>{LIBRARY_STORED_NOTHING}</p>}
        {isStaleBase(o) && head === undefined && <p>{LIBRARY_NAME_EXISTS} <Ref to="/sources">Open the Library</Ref>.</p>}
      </div>
      {theirs !== undefined && (
        <div>
          {theirs.number === null ? <p>{LIBRARY_TAKEN_OUT}</p> : <p><label>{LIBRARY_THEIR_TEXT} <textarea readOnly value={theirs.document} rows={8} cols={80} {...NO_ASSIST} /></label></p>}
          <p><button type="button" onClick={() => { setBase(theirs.base); setSaved(theirs.document); setTheirs(undefined); }}>{libraryBase(theirs.number)}</button></p>
        </div>
      )}
    </>
  );
}

// What a Save says: the version the answer names, and whether a cluster uses the name. The adoptions are read after the save,
// because a name brought back to the library may still be adopted; where they are not read, nothing is said of them.
export function Saved({ kind, name, body }: { kind: "fragments" | "profiles"; name: string; body: Fragment | S["ProfileBody"] }) {
  const read = useSettled();
  const [used, setUsed] = useState<boolean>();
  useEffect(() => {
    let live = true;
    void read<{ items: S["ClusterAdoptionBody"][] }>(`/${kind}/${enc(body.id)}/adoptions`, () => live).then((r) => live && r?.kind === "ok" && setUsed(r.data.items.length > 0));
    return () => void (live = false);
  }, [read, kind, body.id, body.revision]);
  return <>{librarySaved(called(name), body.revisionNumber)}{used !== undefined && ` ${used ? LIBRARY_USED : LIBRARY_NOT_USED}`}</>;
}

// The profiles that hold a revision of the fragment (`heldBy`, API revision 61): each keeps its version when the fragment is saved.
function Holders({ holders }: { holders: NonNullable<Fragment["heldBy"]> }) {
  return (
    <Panel title="Profiles that hold it">
      {holders.length === 0 ? <p>{NONE_YOU_MAY_SEE}.</p> : (
        <ul>
          {holders.map((p) => (
            <li key={p.profile}>
              <Ref to={`/profiles/${enc(p.profile)}`}>{called(p.name)}</Ref>
              {p.cluster !== null && <> of <ClusterLink id={p.cluster} /></>} {libraryProfileKeeps(p.number)}
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

// A library fragment's own page, above its other panels: its text to change, and the profiles that hold it.
export function LibraryFragment({ head, onSaved }: { head: Fragment; onSaved?: () => void }) {
  const read = useSettled();
  // The revision the page opened: the item's later reads do not replace the text the editor holds.
  const [opened] = useState(head.revision);
  const [text, setText] = useState<string | null>();
  const [attempt, retry] = useState(0);
  useEffect(() => {
    if (opened === null) return;
    let live = true;
    setText(undefined);
    void read<S["FragmentRevisionBody"]>(`/fragment-revisions/${enc(opened)}`, () => live).then((r) => live && setText(r?.kind === "ok" ? r.data.document : null));
    return () => void (live = false);
  }, [read, opened, attempt]);
  const versions = sortVersions(contractsWithForm());
  const [chosen, choose] = useState(versions.at(-1) ?? "");
  const contract = head.contract ?? chosen;
  const id = useId();
  // The last read of the head, never a save's answer: it names what the reader may see now.
  const holders = head.heldBy;
  return (
    <>
      <Panel title="Settings">
        {opened === null ? <p>{LIBRARY_TAKEN_OUT}</p>
          : text === undefined ? <p role="status">Reading the text.</p>
          : text === null ? <p role="status">{LIBRARY_TEXT_NOT_READ} <button type="button" onClick={() => retry((n) => n + 1)}>Read it again</button></p>
          : (
            <>
              {head.contract === null && <p><label htmlFor={`${id}-v`}>{NEW_FRAGMENT_VERSION}</label>{" "}<select id={`${id}-v`} value={chosen} onChange={(e) => choose(e.target.value)}>{versions.map((v) => <option key={v} value={v}>{v}</option>)}</select></p>}
              <Editor name={head.name} head={head.id} contract={contract} opened={opened} initial={text} onSaved={() => onSaved?.()} />
            </>
          )}
      </Panel>
      {holders !== undefined && holders !== null && <Holders holders={holders} />}
    </>
  );
}

export function NewFragment() {
  const id = useId();
  const known = sortVersions(contractsWithForm());
  const [version, setVersion] = useState(known.at(-1) ?? "");
  const [name, setName] = useState("");
  const [saved, setSaved] = useState<Fragment>();
  // The name and the version stay as sent while a save is open, and for good once one is answered with the fragment.
  const [open, setOpen] = useState(false);
  const fixed = !useRolesFor("installation").includes("author") || open || saved !== undefined;
  return (
    <>
      <PageHead heading={NEW_FRAGMENT_HEADING} where={inSection("/sources")} />
      <Note line={NEW_FRAGMENT_NOTE} parts={[NEW_FRAGMENT_NOTE]} />
      <Panel title={NEW_FRAGMENT_HEADING}>
        {known.length === 0 ? <p role="status">{NEW_FRAGMENT_NO_VERSION}</p> : (
          <>
            <p><label htmlFor={`${id}-n`}>{NEW_FRAGMENT_NAME}</label>{" "}<input id={`${id}-n`} type="text" value={name} readOnly={fixed} onChange={(e) => setName(e.target.value.trim())} {...NO_ASSIST} /></p>
            <p><label htmlFor={`${id}-v`}>{NEW_FRAGMENT_VERSION}</label>{" "}<select id={`${id}-v`} value={version} disabled={fixed} onChange={(e) => setVersion(e.target.value)}>{known.map((v) => <option key={v} value={v}>{v}</option>)}</select></p>
            {/* A later save whose answer cannot be read names no fragment: the one already saved stays. */}
            <Editor name={name} head={saved?.id} contract={version} initial="" onSaved={(f) => f !== undefined && setSaved(f)} onOpen={setOpen} />
            {saved !== undefined && <p><Ref to={`/fragments/${enc(saved.id)}`}>Open {called(saved.name)}</Ref></p>}
          </>
        )}
      </Panel>
    </>
  );
}
