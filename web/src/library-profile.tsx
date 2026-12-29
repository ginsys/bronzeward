// A profile of the library (persistence and API §3.1.3, ginsys/bronzeward#1732): New profile and the Save of a profile's own
// page. Neither goes through a draft: Save is PUT /library/profiles/{name}, with the revision whose list the page read as its
// precondition. The server holds the profile rule; the page copies none of it and names what a refusal names.

import { useEffect, useId, useRef, useState } from "react";
import type { components } from "./api/v1";
import { doneOnce } from "./drafts.tsx";
import { NO_ASSIST, Result, startsNew, useSend, useUnsaved, useWrites } from "./forms.tsx";
import { Note, PageHead, Panel } from "./layout.tsx";
import { called, overlaps, Saved, strings, validName } from "./library-fragment.tsx";
import { Ref, useList, useSettled } from "./list.tsx";
import { isStaleBase } from "./published.tsx";
import { useGate, useRolesFor, useServerRevision } from "./shell.tsx";
import { Status } from "./states.tsx";
import { inSection } from "./where.tsx";
import {
  libraryListBase, libraryNeedsRevision, LIBRARY_BAD_NAME, LIBRARY_FIRST_FRAGMENT, LIBRARY_FIRST_PROFILE_NAME,
  LIBRARY_LIST_NOT_READ, LIBRARY_NAMED_HERE, LIBRARY_MAKE_FIRST, LIBRARY_NONE_TO_ADD, LIBRARY_PIN_NOT_READ, LIBRARY_PROFILE_NAME_EXISTS, LIBRARY_TAKE_ONE_OUT,
  LIBRARY_PROFILE_STORED_NOTHING, LIBRARY_PROFILE_TAKEN_OUT, LIBRARY_THEIR_LIST, LIBRARY_UNCHANGED, NEW_FRAGMENT_NAME,
  NEW_PROFILE_HEADING, NEW_PROFILE_NOTE,
} from "./words.ts";

type S = components["schemas"];
type Fragment = S["FragmentBody"];
type Profile = S["ProfileBody"];
const enc = encodeURIComponent;

// The first API revision with PUT /library/profiles/{name}.
const SAVE_REVISION = 59;

// A pinned revision as a person reads it: its fragment's name and its version, null where its read failed.
type Pin = { name: string; number: number } | null;

// Each pinned revision's name and version: from the fragment head at it, else from the revision itself, each read once.
function usePins(revisions: readonly string[], library: readonly Fragment[] | undefined): [(revision: string) => Pin | undefined, () => void] {
  const read = useSettled();
  const [got, setGot] = useState<ReadonlyMap<string, Pin>>(new Map());
  const asked = useRef(new Set<string>());
  const [again, setAgain] = useState(0);
  const atHead = (revision: string): Pin | undefined => {
    const f = library?.find((x) => x.revision === revision);
    return f === undefined || f.revisionNumber === null ? undefined : { name: f.name, number: f.revisionNumber };
  };
  // Nothing is asked until the list is read: before that every pin looks unknown.
  const wanted = library === undefined ? "" : revisions.filter((r) => atHead(r) === undefined).join("\n");
  useEffect(() => {
    for (const r of wanted === "" ? [] : wanted.split("\n")) {
      if (asked.current.has(r)) continue;
      asked.current.add(r);
      void read<S["FragmentRevisionBody"]>(`/fragment-revisions/${enc(r)}`).then((x) => setGot((m) => new Map(m).set(r, x?.kind === "ok" ? { name: x.data.name, number: x.data.number } : null)));
    }
  }, [read, wanted, again]);
  const retry = () => {
    for (const [r, p] of got) if (p === null) asked.current.delete(r);
    setGot((m) => new Map([...m].filter(([, p]) => p !== null)));
    setAgain((n) => n + 1);
  };
  return [(r) => atHead(r) ?? got.get(r), retry];
}

const same = (a: readonly string[], b: readonly string[]) => a.length === b.length && a.every((x, i) => x === b[i]);
// What the head holds now, read after a Save was refused as stale.
type Theirs = { base: string | undefined; number: number | null; pins: string[] };

// The editor of one library profile. It holds its own list from the first read, and no later answer replaces it. `head` is
// the profile's identifier, undefined for a new name. `opened` is the revision whose list `initial` is.
function Editor({ name, head, opened, initial, onSaved, onOpen }: { name: string; head?: string | undefined; opened?: string | undefined; initial: readonly string[]; onSaved: (saved?: Profile) => void; onOpen?: (open: boolean) => void }) {
  const revision = useServerRevision();
  const read = useSettled();
  const gate = useGate(["author"], "installation");
  const locked = !useRolesFor("installation").includes("author");
  const writes = useWrites()!;
  const [pins, setPins] = useState(initial);
  const [saved, setSaved] = useState(initial);
  const [base, setBase] = useState(opened);
  const [note, setNote] = useState<string>();
  const [theirs, setTheirs] = useState<Theirs>();
  const [w, send] = useSend();
  // The list of the open write: a press while it is open sends nothing, so it does not change this.
  const sent = useRef(initial);
  const reason = useId();
  // Read again after a refused pin, so that the newer version it may be about is offered.
  const [rereads, setRereads] = useState(0);
  const [list] = useList<Fragment>("/fragments", "", true, undefined, rereads);
  const library = list.kind === "ok" ? list.data.items.filter((f) => f.cluster === null) : undefined;
  const [pinOf, readAgain] = usePins([...pins, ...(theirs?.pins ?? [])], library);
  const label = name === "" ? "(new)" : called(name);
  // A new profile's typed name is work to lose too, until a save stores it.
  const [savedName, setSavedName] = useState("");
  useUnsaved(`profile ${label} of the library`, !same(pins, saved) || (head === undefined && name !== savedName));

  const o = w?.outcome;
  const open = !startsNew(writes, w);
  useEffect(() => onOpen?.(open), [open]);
  useEffect(() => {
    const done = doneOnce(w);
    const body = done?.data as Partial<Profile> | null | undefined;
    if (done !== undefined) {
      setSaved(sent.current);
      setSavedName(name);
      const named = typeof body?.revision === "string" ? (body as Profile) : undefined;
      if (named !== undefined) setBase(named.revision!);
      onSaved(named);
    }
    if (isStaleBase(o) && head !== undefined) void readTheirs();
    if (o?.kind === "refused" && o.problem?.["rule"] === "pin-not-head") setRereads((n) => n + 1);
  }, [o]);

  async function readTheirs() {
    const p = await read<Profile>(`/profiles/${enc(head!)}`);
    if (p?.kind !== "ok") return setNote(LIBRARY_LIST_NOT_READ);
    if (p.data.revision === null) return setTheirs({ base: undefined, number: null, pins: [] });
    const r = await read<S["ProfileRevisionBody"]>(`/profile-revisions/${enc(p.data.revision)}`);
    if (r?.kind !== "ok") return setNote(LIBRARY_LIST_NOT_READ);
    setTheirs({ base: p.data.revision, number: r.data.number, pins: r.data.fragments });
  }

  // The pressed button is gone, so the focus goes on: after Add and Take version to the row's Take out, after a removal to the
  // fragment's Add button, or to the list's heading where there is none.
  const lists = useRef<HTMLDivElement>(null);
  const focus = useRef<string>(undefined);
  useEffect(() => {
    if (focus.current === undefined) return;
    const next = [...(lists.current?.querySelectorAll<HTMLElement>("button, h4") ?? [])].find((b) => (b.getAttribute("aria-label") ?? b.textContent) === focus.current);
    if (next === undefined) return;
    focus.current = undefined;
    next.focus();
  });

  const problem = o?.kind === "refused" ? o.problem : null;
  const settings = overlaps(problem?.["settings"], LIBRARY_TAKE_ONE_OUT);
  const namedByRefusal = [...strings(problem?.["fragments"]), ...strings([problem?.["fragment"]])];
  const rows = pins.map((r) => ({ revision: r, pin: pinOf(r), head: library?.find((f) => f.name === pinOf(r)?.name) }));
  const unread = rows.some((r) => r.pin === null) || (theirs?.pins.some((r) => pinOf(r) === null) ?? false);
  // Nothing is offered until every pinned fragment is named, or one of them would be offered again.
  const addable = library === undefined || rows.some((r) => !r.pin) ? undefined
    : library.filter((f) => f.revision !== null && !rows.some((r) => r.pin!.name === f.name)).sort((a, b) => a.name.localeCompare(b.name));

  const blocked = revision !== undefined && revision < SAVE_REVISION ? libraryNeedsRevision(revision, SAVE_REVISION)
    : name === "" ? LIBRARY_FIRST_PROFILE_NAME
    : head === undefined && !validName(name) ? LIBRARY_BAD_NAME
    : pins.length === 0 ? LIBRARY_FIRST_FRAGMENT
    : head !== undefined && base !== undefined && same(pins, saved) ? LIBRARY_UNCHANGED
    : undefined;
  const sending = w !== undefined && w.outcome === undefined;
  const save = () => {
    setNote(undefined);
    setTheirs(undefined);
    if (startsNew(writes, w)) sent.current = pins;
    send({
      method: "PUT", path: `/library/profiles/${enc(name)}`, resource: head === undefined ? "/sources" : `/profiles/${head}`,
      body: { fragments: pins, ...(base !== undefined && { baseRevision: base }) },
    });
  };
  const nameOf = (r: string) => {
    const p = pinOf(r);
    return p ? `${called(p.name)} (version ${p.number})` : LIBRARY_PIN_NOT_READ;
  };

  return (
    <div ref={lists}>
      <h4 className="part" tabIndex={-1}>In this profile</h4>
      {pins.length === 0 ? <p>Nothing yet.</p> : (
        <ul aria-label="Fragments in this profile">
          {rows.map(({ revision: r, pin, head: at }) => {
            const who = pin ? called(pin.name) : LIBRARY_PIN_NOT_READ;
            return (
              <li key={r}>
                {pin && at !== undefined ? <Ref to={`/fragments/${enc(at.id)}`}>{who}</Ref> : who}{pin && `, version ${pin.number}`}
                {at !== undefined && at.revision === null && ", taken out of the library"}
                {(problem?.["revision"] === r || (pin && namedByRefusal.includes(pin.name))) && ` ${LIBRARY_NAMED_HERE}`}
                {at !== undefined && at.revision !== null && at.revision !== r && (
                  <>{" "}<button type="button" className="outline" disabled={locked} aria-label={`Take version ${at.revisionNumber} of ${who}`} onClick={() => { focus.current = `Take ${who} out`; setPins(pins.map((x) => (x === r ? at.revision! : x))); }}>Take version {at.revisionNumber}</button></>
                )}
                {" "}<button type="button" className="outline" disabled={locked} aria-label={`Take ${who} out`} onClick={() => { focus.current = pin && at?.revision && rows.every((x) => x.revision === r || x.pin) ? `Add ${called(pin.name)}` : "In this profile"; setPins(pins.filter((x) => x !== r)); }}>Take out</button>
              </li>
            );
          })}
        </ul>
      )}
      {unread && <p><button type="button" className="outline" onClick={readAgain}>Read the names again</button></p>}
      <h4 className="part">Fragments to add</h4>
      {addable === undefined ? <p role="status">{list.kind === "loading" || (library !== undefined && !unread) ? "Reading the fragments." : LIBRARY_LIST_NOT_READ}</p>
        : addable.length === 0 ? <p>{library!.every((f) => f.revision === null) ? LIBRARY_MAKE_FIRST : LIBRARY_NONE_TO_ADD}</p> : (
          <ul aria-label="Fragments to add">
            {addable.map((f) => (
              <li key={f.id}>
                <Ref to={`/fragments/${enc(f.id)}`}>{called(f.name)}</Ref>{" "}
                <button type="button" className="outline" disabled={locked} aria-label={`Add ${called(f.name)}`} onClick={() => { focus.current = `Take ${called(f.name)} out`; setPins([...pins, f.revision!]); }}>Add</button>
              </li>
            ))}
          </ul>
        )}
      {!locked && <p><Ref to="/fragments/new">New fragment</Ref></p>}
      <p className="after-form">
        <button type="button" onClick={save} disabled={gate !== undefined || blocked !== undefined || sending} aria-describedby={gate !== undefined || blocked !== undefined ? reason : undefined}>Save</button>
        {(gate ?? blocked) !== undefined && <span id={reason}> {gate ?? blocked}</span>}
      </p>
      {note !== undefined && <Status testid="editor-note">{note}</Status>}
      <div data-testid="library-write">
        <Result w={w} done={(data) => <Saved kind="profiles" name={name} body={data as Profile} />} />
        {settings.length > 0 && <ul aria-label="Settings two fragments speak of">{settings.map((s) => <li key={s}>{s}</li>)}</ul>}
        {o?.kind === "refused" && <p>{LIBRARY_PROFILE_STORED_NOTHING}</p>}
        {isStaleBase(o) && head === undefined && <p>{LIBRARY_PROFILE_NAME_EXISTS} <Ref to="/sources">Open the Library</Ref>.</p>}
      </div>
      {theirs !== undefined && (
        <div>
          {theirs.number === null ? <p>{LIBRARY_PROFILE_TAKEN_OUT}</p> : (
            <>
              <p>{LIBRARY_THEIR_LIST}</p>
              <ul aria-label="Saved fragments">{theirs.pins.map((r) => <li key={r}>{nameOf(r)}</li>)}</ul>
            </>
          )}
          {/* A list is replaced only once the person can read it. */}
          <p><button type="button" disabled={theirs.pins.some((r) => !pinOf(r))} onClick={() => { setBase(theirs.base); setSaved(theirs.pins); setTheirs(undefined); }}>{libraryListBase(theirs.number)}</button></p>
        </div>
      )}
    </div>
  );
}

// A library profile's own page, above its other panels: the fragments it holds, to change.
export function LibraryProfile({ head, onSaved }: { head: Profile; onSaved?: () => void }) {
  const read = useSettled();
  // The revision the page opened: the item's later reads do not replace the list the editor holds.
  const [opened] = useState(head.revision);
  const [pins, setPins] = useState<readonly string[] | null>();
  const [attempt, retry] = useState(0);
  useEffect(() => {
    if (opened === null) return;
    let live = true;
    setPins(undefined);
    void read<S["ProfileRevisionBody"]>(`/profile-revisions/${enc(opened)}`, () => live).then((r) => live && setPins(r?.kind === "ok" ? r.data.fragments : null));
    return () => void (live = false);
  }, [read, opened, attempt]);
  return (
    <Panel title="Fragments">
      {opened === null ? <p>{LIBRARY_PROFILE_TAKEN_OUT}</p>
        : pins === undefined ? <p role="status">Reading the fragments.</p>
        : pins === null ? <p role="status">{LIBRARY_LIST_NOT_READ} <button type="button" onClick={() => retry((n) => n + 1)}>Read it again</button></p>
        : <Editor name={head.name} head={head.id} opened={opened} initial={pins} onSaved={() => onSaved?.()} />}
    </Panel>
  );
}

export function NewProfile() {
  const id = useId();
  const [name, setName] = useState("");
  const [saved, setSaved] = useState<Profile>();
  // The name stays as sent while a save is open, and for good once one is answered with the profile.
  const [open, setOpen] = useState(false);
  const fixed = !useRolesFor("installation").includes("author") || open || saved !== undefined;
  return (
    <>
      <PageHead heading={NEW_PROFILE_HEADING} where={inSection("/sources")} />
      <Note line={NEW_PROFILE_NOTE} parts={[NEW_PROFILE_NOTE]} />
      <Panel title={NEW_PROFILE_HEADING}>
        <p><label htmlFor={`${id}-n`}>{NEW_FRAGMENT_NAME}</label>{" "}<input id={`${id}-n`} type="text" value={name} readOnly={fixed} onChange={(e) => setName(e.target.value.trim())} {...NO_ASSIST} /></p>
        {/* A later save whose answer cannot be read names no profile: the one already saved stays. */}
        <Editor name={name} head={saved?.id} initial={[]} onSaved={(p) => p !== undefined && setSaved(p)} onOpen={setOpen} />
        {saved !== undefined && <p><Ref to={`/profiles/${enc(saved.id)}`}>Open {called(saved.name)}</Ref></p>}
      </Panel>
    </>
  );
}
