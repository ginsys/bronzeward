// A fragment of the library (persistence and API §3.1.3, ginsys/bronzeward#1732): New fragment and the Save of a fragment's own
// page. Neither goes through a draft and neither asks for a layer: Save is PUT /library/fragments/{name}, with the revision
// whose text the page read as its precondition.

import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { components } from "./api/v1";
import { ConfigFields, type Places } from "./config-fields.tsx";
import { NewDocument } from "./config-new-document.tsx";
import { settingName } from "./configuration-rows.ts";
import { doneOnce, EMPTY, formEdits, type Held, NO_SETTINGS, WriteResult } from "./drafts.tsx";
import { NO_ASSIST, startsNew, useSend, useUnsaved, useWrites } from "./forms.tsx";
import { Note, PageHead, Panel } from "./layout.tsx";
import { Ref, useList, useSettled } from "./list.tsx";
import { useParsed } from "./parsed-document.ts";
import { isStaleBase } from "./published.tsx";
import { safeText } from "./safe.ts";
import { useGate, useRolesFor, useServerRevision } from "./shell.tsx";
import { Status } from "./states.tsx";
import { contractsWithForm } from "./talos-schema.ts";
import { ClusterLink } from "./titles.tsx";
import { inSection } from "./where.tsx";
import {
  libraryBase, libraryNeedsRevision, libraryOneSetting, libraryProfileKeeps, libraryProfileSaved, libraryProfileTakes, librarySaved,
  LIBRARY_BAD_NAME, LIBRARY_CHANGE_OR_CLEAR, LIBRARY_FIRST_NAME, LIBRARY_FIRST_SETTING, LIBRARY_HOLDERS, LIBRARY_NAME_EXISTS, LIBRARY_NAMED_HERE,
  LIBRARY_NO_SECRET, LIBRARY_NONE_TICKED, LIBRARY_NOT_USED, LIBRARY_STORED_NOTHING, LIBRARY_TAKEN_OUT, LIBRARY_TEXT_NOT_READ,
  LIBRARY_THEIR_TEXT, LIBRARY_TOO_MANY, LIBRARY_UNCHANGED, LIBRARY_USED, NAME_NOT_SHOWN, NEW_FRAGMENT_HEADING, NEW_FRAGMENT_NAME,
  NEW_FRAGMENT_CHOOSE_VERSION, NEW_FRAGMENT_NO_VERSION, NEW_FRAGMENT_NOTE, NEW_FRAGMENT_VERSION, NONE_YOU_MAY_SEE,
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

// The version a shared fragment with none of its own starts on: the only one the console knows, else the one version
// every cluster the reader sees has, and "" where there is no such version. `inUse` is undefined until the clusters are read.
export function startVersion(known: readonly string[], inUse: readonly string[] | undefined): string {
  if (known.length === 1) return known[0]!;
  const [only = "", other] = new Set(inUse);
  return other === undefined && known.includes(only) ? only : "";
}

// The choice of that version. The clusters are read only where there is something to choose; the first answer decides
// the start, and no later one replaces it or what the person chose.
function useVersionChoice(needed: boolean) {
  const known = sortVersions(contractsWithForm());
  const [found, setFound] = useState<string>();
  const [picked, pick] = useState<string>();
  const unsettled = found === undefined && picked === undefined;
  const [clusters] = useList<S["ClusterBody"]>(needed && known.length > 1 && unsettled ? "/clusters" : "", "", true);
  useEffect(() => {
    if (clusters.kind === "ok") setFound((f) => f ?? startVersion(known, clusters.data.items.map((c) => c.contract)));
  }, [clusters]);
  return { known, version: picked ?? found ?? startVersion(known, undefined), pick };
}

function VersionChoice({ choice: { known, version, pick }, disabled }: { choice: ReturnType<typeof useVersionChoice>; disabled?: boolean }) {
  const id = useId();
  const gate = useGate(["author"], "installation");
  // Without a version there is no editor, whose Save says why nothing can be saved: the choice says it then.
  const reason = version === "" ? gate : undefined;
  return (
    <p>
      <label htmlFor={id}>{NEW_FRAGMENT_VERSION}</label>{" "}
      <select id={id} value={version} disabled={disabled} onChange={(e) => pick(e.target.value)} aria-describedby={reason !== undefined ? `${id}-why` : undefined}>
        {version === "" && <option value="" disabled>{NEW_FRAGMENT_CHOOSE_VERSION}</option>}
        {known.map((v) => <option key={v} value={v}>{v}</option>)}
      </select>
      {reason !== undefined && <span id={`${id}-why`}> {reason}</span>}
    </p>
  );
}

export const called = (name: string) => safeText(name) ?? NAME_NOT_SHOWN;

export const strings = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : []);

// The settings a refused overlap names, each as its sheet and its name there, with the fragments that speak of it. No value
// comes with it.
export function overlaps(settings: unknown, then: string): string[] {
  if (!Array.isArray(settings)) return [];
  return (settings as { document?: unknown; pointer?: unknown; fragments?: unknown }[]).map((s) => {
    const at = settingName(String(s.document ?? ""), String(s.pointer ?? ""));
    return libraryOneSetting(strings(s.fragments).map(called), called(at.title), called(at.name), then);
  });
}

type Holder = NonNullable<Fragment["heldBy"]>[number];

// The most profiles one save takes with it (persistence and API §3.1.3).
const MOST_PROFILES = 64;

// The profiles that hold a revision of the fragment (`heldBy`, API revision 61). Given `ticks`, a library profile can be saved
// with the fragment; a cluster's own cannot, and keeps its version.
function Holders({ holders, ticks }: { holders: readonly Holder[]; ticks?: { on: (p: Holder) => boolean; set: (p: Holder, on: boolean) => void; disabled: boolean; named: unknown } | undefined }) {
  if (holders.length === 0) return <p>{NONE_YOU_MAY_SEE}.</p>;
  return (
    <ul aria-label="Profiles that hold it">
      {holders.map((p) => {
        const tick = p.cluster === null ? ticks : undefined;
        return (
          <li key={p.profile}>
            {tick !== undefined && <><input type="checkbox" aria-label={`Save ${called(p.name)} with it`} checked={tick.on(p)} disabled={tick.disabled} onChange={(e) => tick.set(p, e.target.checked)} />{" "}</>}
            <Ref to={`/profiles/${enc(p.profile)}`}>{called(p.name)}</Ref>
            {p.cluster !== null && <> of <ClusterLink id={p.cluster} /></>} {tick?.on(p) ? libraryProfileTakes(p.number) : libraryProfileKeeps(p.number)}
            {tick !== undefined && tick.named === p.name && ` ${LIBRARY_NAMED_HERE}`}
          </li>
        );
      })}
    </ul>
  );
}

// What the head holds now, read after a Save was refused as stale.
type Theirs = { base: string | undefined; number: number | null; document: string };

// The editor of one library fragment. It holds its own text from the first read, and no later answer replaces it.
// `head` is the fragment's identifier, undefined for a new name. `opened` is the revision whose text `initial` is. `onSaved`
// is told of every save the server took, with its answer where that was readable; `onOpen` whether a save is still open.
// `holders` are the profiles the last read names, offered to be saved with it; `onStale` is told that what was read of the
// fragment or of one of them is old.
function Editor({ name, head, contract, opened, initial, holders, onSaved, onStale, onOpen }: { name: string; head?: string | undefined; contract: string; opened?: string | undefined; initial: string; holders?: readonly Holder[] | null | undefined; onSaved: (saved?: Fragment) => void; onStale?: () => void; onOpen?: (open: boolean) => void }) {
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
  // A new fragment's typed name is work to lose too, until a save stores it.
  const [savedName, setSavedName] = useState("");
  const what = `fragment ${label} of the library`;
  useUnsaved(what, held.document !== saved || (head === undefined && name !== savedName));

  const o = w?.outcome;
  const open = !startsNew(writes, w);
  useEffect(() => onOpen?.(open), [open]);
  useEffect(() => {
    const done = doneOnce(w);
    const body = done?.data as Partial<Fragment> | null | undefined;
    if (done !== undefined) {
      setSaved(sent.current);
      setSavedName(name);
      const named = typeof body?.revision === "string" ? (body as Fragment) : undefined;
      if (named !== undefined) setBase(named.revision!);
      setChoice(new Map());
      setAsSent(false);
      onSaved(named);
    }
    const profile = o?.kind === "refused" ? o.problem?.["profile"] : undefined;
    if (isStaleBase(o) && head !== undefined && profile === undefined) void readTheirs();
    if (isStaleBase(o) || profile !== undefined) onStale?.();
  }, [o]);

  // What the person ticked or cleared. Else a library profile is ticked where it holds the revision whose text they read, and
  // none is where that would be more than one save takes.
  const [choice, setChoice] = useState<ReadonlyMap<string, boolean>>(new Map());
  // Set while a Save is not confirmed: a profile first seen after that press was not part of it, so it is not ticked.
  const [asSent, setAsSent] = useState(false);
  const offered = (holders ?? []).filter((p) => p.cluster === null);
  const many = offered.filter((p) => p.fragmentRevision === base).length > MOST_PROFILES;
  const on = (p: Holder) => choice.get(p.profile) ?? (!asSent && !many && p.fragmentRevision === base);
  const ticked = offered.filter(on);
  const problem = o?.kind === "refused" ? o.problem : null;
  const settings = overlaps(problem?.["settings"], LIBRARY_CHANGE_OR_CLEAR);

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
    : ticked.length > MOST_PROFILES ? LIBRARY_TOO_MANY
    : undefined;
  const sending = w !== undefined && w.outcome === undefined;
  const save = () => {
    setNote();
    setTheirs(undefined);
    if (startsNew(writes, w)) {
      sent.current = held.document;
      // What is ticked now stays ticked, though a refusal reads the profiles again.
      setChoice(new Map(offered.map((p) => [p.profile, on(p)])));
      setAsSent(true);
    }
    send({
      method: "PUT", path: `/library/fragments/${enc(name)}`, ingests: true, resource: head === undefined ? "/sources" : `/fragments/${head}`,
      body: {
        document: held.document, contract, ...(base !== undefined && { baseRevision: base }),
        ...(ticked.length > 0 && { profiles: ticked.map((p) => ({ name: p.name, baseRevision: p.revision })) }),
      },
    });
  };

  return (
    <>
      <p>{LIBRARY_NO_SECRET}</p>
      {(hasForm || kinds !== undefined) && <p><button type="button" className="outline" onClick={() => setAsText((t) => !t)}>{(hasForm && !asText) || starting ? "Edit as text" : "Edit as fields"}</button></p>}
      {hasForm && !asText ? (
        <>
          <ConfigFields docs={docs} label={`Fields of fragment ${label}`} change={edited} rows={rowsEdited} secrets={secrets} add={added} places={places.current} disabled={locked} />
          {kinds !== undefined && <NewDocument what={what} kinds={kinds} contract={contract} shared secrets={secrets} disabled={locked} first={false} onAdd={addedDocument} onText={() => setAsText(true)} />}
        </>
      ) : starting ? (
        <NewDocument what={what} kinds={kinds} contract={contract} shared secrets={secrets} disabled={locked} first onAdd={addedDocument} onText={() => setAsText(true)} />
      ) : (
        <>
          {why !== undefined && <p data-testid="no-form">{why}</p>}
          <p><label>Document <textarea value={held.document} onChange={(e) => { setAsText(true); hold({ ...held, document: e.target.value }); }} readOnly={locked} rows={16} cols={80} {...NO_ASSIST} /></label></p>
        </>
      )}
      {holders !== undefined && holders !== null && (
        <div>
          <h4 className="part">{LIBRARY_HOLDERS}</h4>
          {many && <p>{LIBRARY_NONE_TICKED}</p>}
          <Holders holders={holders} ticks={{ on, set: (p, yes) => setChoice((c) => new Map(c).set(p.profile, yes)), disabled: locked || open, named: problem?.["profile"] }} />
        </div>
      )}
      <p className="after-form">
        <button type="button" onClick={save} disabled={gate !== undefined || blocked !== undefined || sending} aria-describedby={gate !== undefined || blocked !== undefined ? reason : undefined}>Save</button>
        {(gate ?? blocked) !== undefined && <span id={reason}> {gate ?? blocked}</span>}
      </p>
      {note !== undefined && <Status testid="editor-note">{note}</Status>}
      <div data-testid="library-write">
        <WriteResult w={w} done={(data) => <Saved kind="fragments" name={name} body={data as Fragment} />} />
        {settings.length > 0 && <ul aria-label="Settings two fragments speak of">{settings.map((s) => <li key={s}>{s}</li>)}</ul>}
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
  const also = "profiles" in body ? body.profiles ?? [] : [];
  return <>{librarySaved(called(name), body.revisionNumber)}{also.map((p) => ` ${libraryProfileSaved(called(p.name), p.number)}`)}{used !== undefined && ` ${used ? LIBRARY_USED : LIBRARY_NOT_USED}`}</>;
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
  // The opened revision's version stays, as its text does: a later head of a fragment that was taken out names none.
  const [openedVersion] = useState(head.contract);
  const own = head.contract ?? openedVersion;
  const choice = useVersionChoice(opened !== null && own === null);
  const contract = own ?? choice.version;
  // The last read of the head, never a save's answer: it names what the reader may see now.
  const holders = head.heldBy;
  const editing = opened !== null && typeof text === "string" && contract !== "";
  return (
    <>
      <Panel title="Settings">
        {opened === null ? <p>{LIBRARY_TAKEN_OUT}</p>
          : text === undefined ? <p role="status">Reading the text.</p>
          : text === null ? <p role="status">{LIBRARY_TEXT_NOT_READ} <button type="button" onClick={() => retry((n) => n + 1)}>Read it again</button></p>
          : (
            <>
              {own === null && <VersionChoice choice={choice} />}
              {contract === ""
                ? <p><label>Document <textarea value={text} readOnly rows={16} cols={80} {...NO_ASSIST} /></label></p>
                : <Editor name={head.name} head={head.id} contract={contract} opened={opened} initial={text} holders={holders} onSaved={() => onSaved?.()} onStale={() => onSaved?.()} />}
            </>
          )}
      </Panel>
      {!editing && holders !== undefined && holders !== null && <Panel title={LIBRARY_HOLDERS}><Holders holders={holders} /></Panel>}
    </>
  );
}

export function NewFragment() {
  const id = useId();
  const choice = useVersionChoice(true);
  const { known, version } = choice;
  const [name, setName] = useState("");
  const [saved, setSaved] = useState<Fragment>();
  // The name and the version stay as sent while a save is open, and for good once one is answered with the fragment.
  const [open, setOpen] = useState(false);
  const fixed = !useRolesFor("installation").includes("author") || open || saved !== undefined;
  // Without a version there is no editor to hold the name as unsaved work.
  useUnsaved("fragment (new) of the library", version === "" && name !== "");
  return (
    <>
      <PageHead heading={NEW_FRAGMENT_HEADING} where={inSection("/sources")} />
      <Note line={NEW_FRAGMENT_NOTE} parts={[NEW_FRAGMENT_NOTE]} />
      <Panel title={NEW_FRAGMENT_HEADING}>
        {known.length === 0 ? <p role="status">{NEW_FRAGMENT_NO_VERSION}</p> : (
          <>
            <p><label htmlFor={`${id}-n`}>{NEW_FRAGMENT_NAME}</label>{" "}<input id={`${id}-n`} type="text" value={name} readOnly={fixed} onChange={(e) => setName(e.target.value.trim())} {...NO_ASSIST} /></p>
            <VersionChoice choice={choice} disabled={fixed} />
            {/* A later save whose answer cannot be read names no fragment: the one already saved stays. */}
            {version !== "" && <Editor name={name} head={saved?.id} contract={version} initial="" onSaved={(f) => f !== undefined && setSaved(f)} onOpen={setOpen} />}
            {saved !== undefined && <p><Ref to={`/fragments/${enc(saved.id)}`}>Open {called(saved.name)}</Ref></p>}
          </>
        )}
      </Panel>
    </>
  );
}
