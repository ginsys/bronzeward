// The Library's own lists (persistence and API §3.1.3, ginsys/bronzeward#1732): each library profile with the fragments it holds,
// and each library fragment with its profiles, both with the clusters that use them. The names stand at once; what a row's own
// reads say follows, a few reads at a time, "reading" until it is in and "not read" where it failed, never "none".

import { Fragment as Group, type ReactNode, useEffect, useState } from "react";
import type { components } from "./api/v1";
import { Panel } from "./layout.tsx";
import { Ref, useReads, useSettled } from "./list.tsx";
import { Rows } from "./resources.tsx";
import { safeText } from "./safe.ts";
import { useServerRevision } from "./shell.tsx";
import { ClusterLink } from "./titles.tsx";
import { LIBRARY_EMPTY, NAME_NOT_SHOWN, NONE_YOU_MAY_SEE } from "./words.ts";

type S = components["schemas"];
type Fragment = S["FragmentBody"];
type Profile = S["ProfileBody"];
type Use = S["ClusterAdoptionBody"];
type Col<T> = readonly [string, (t: T) => ReactNode];
const enc = encodeURIComponent;

// The first API revision whose fragment item names the profiles that hold it (`heldBy`).
const HELD_BY_REVISION = 61;
const AT_ONCE = 4;

// What each path answers: a list's items, every page of it, else the body; null where it was not read, absent while it is read.
function useEach(paths: readonly string[]): ReadonlyMap<string, unknown> {
  const read = useSettled();
  const { again, view } = useReads();
  const [got, setGot] = useState<ReadonlyMap<string, unknown>>(new Map());
  const key = paths.join("\n");
  useEffect(() => {
    let live = true;
    const left = key === "" ? [] : key.split("\n");
    const whole = async (path: string): Promise<unknown> => {
      const items: unknown[] = [];
      for (let cursor: string | undefined; ; ) {
        const r = await read<{ items?: unknown[]; next?: string }>(cursor === undefined ? path : `${path}?cursor=${enc(cursor)}`, () => live);
        if (!live || r?.kind !== "ok") return null;
        if (r.data.items === undefined) return r.data;
        items.push(...r.data.items);
        if (r.data.next === undefined) return items;
        cursor = r.data.next;
      }
    };
    const worker = async () => {
      for (let path = left.shift(); path !== undefined && live; path = left.shift()) {
        const body = await whole(path);
        const at = path;
        if (live) setGot((m) => new Map(m).set(at, body));
      }
    };
    for (let i = 0; i < AT_ONCE; i++) void worker();
    return () => void (live = false);
  }, [read, key, again, view]);
  return got;
}

const called = (name: string) => safeText(name) ?? NAME_NOT_SHOWN;
const named = (kind: "fragment" | "profile", head: { id: string; name: string; revision: string | null }) => (
  <><Ref to={`/${kind}s/${enc(head.id)}`}>{called(head.name)}</Ref>{head.revision === null && " (taken out)"}</>
);
const listed = (items: readonly ReactNode[], none: string) =>
  items.length === 0 ? none : items.map((item, i) => <Group key={i}>{i > 0 && ", "}{item}</Group>);

// The clusters that use a name, each once: its adoptions, a shared profile's included.
function usedIn(uses: unknown) {
  if (uses === undefined) return "reading";
  if (uses === null) return "not read";
  return listed([...new Set((uses as Use[]).map((u) => u.cluster))].map((c) => <ClusterLink key={c} id={c} />), NONE_YOU_MAY_SEE);
}
const USED = "Used in the clusters you may see";

const byName = <T extends { name: string }>(list: readonly T[]) => [...list].sort((a, b) => a.name.localeCompare(b.name));

// `fragments` and `profiles` are the library's own, out of the two lists. Both are listed by name, and so are the names
// inside a row: `heldBy` carries no order of a profile's fragments.
export function LibraryLists(own: { fragments: readonly Fragment[]; profiles: readonly Profile[] }) {
  const fragments = byName(own.fragments);
  const profiles = byName(own.profiles);
  const revision = useServerRevision();
  const holds = revision === undefined || revision >= HELD_BY_REVISION;
  const item = (f: Fragment) => `/fragments/${enc(f.id)}`;
  const uses = (kind: "fragments" | "profiles", id: string) => `/${kind}/${enc(id)}/adoptions`;
  const got = useEach([...(holds ? fragments.map(item) : []), ...fragments.map((f) => uses("fragments", f.id)), ...profiles.map((p) => uses("profiles", p.id))]);
  if (fragments.length === 0 && profiles.length === 0) return <p>{LIBRARY_EMPTY}</p>;

  const items = fragments.map((f) => got.get(item(f)) as Fragment | null | undefined);
  // The fragments of a profile, out of what each fragment's item says holds it.
  const fragmentsOf = (p: Profile) => {
    if (items.some((i) => i === undefined)) return "reading";
    if (items.some((i) => i === null)) return "not read";
    return listed(fragments.filter((_, n) => items[n]!.heldBy?.some((h) => h.profile === p.id)).map((f) => named("fragment", f)), "none");
  };
  const profilesOf = (f: Fragment) => {
    const read = got.get(item(f)) as Fragment | null | undefined;
    if (read === undefined) return "reading";
    if (read === null) return "not read";
    // A cluster's own profile may hold a library fragment; one in a cluster the reader may not read is not listed.
    return listed(byName(read.heldBy ?? []).map((h) => <><Ref to={`/profiles/${enc(h.profile)}`}>{called(h.name)}</Ref>{h.cluster !== null && <> of <ClusterLink id={h.cluster} /></>}</>), NONE_YOU_MAY_SEE);
  };
  const profileCols: Col<Profile>[] = [
    ["Profile", (p) => named("profile", p)],
    ...(holds ? [["Fragments", fragmentsOf] as Col<Profile>] : []),
    [USED, (p) => usedIn(got.get(uses("profiles", p.id)))],
  ];
  const fragmentCols: Col<Fragment>[] = [
    ["Fragment", (f) => named("fragment", f)],
    ["Talos version", (f) => (f.contract === null ? "none" : called(f.contract))],
    ...(holds ? [["In profiles", profilesOf] as Col<Fragment>] : []),
    [USED, (f) => usedIn(got.get(uses("fragments", f.id)))],
  ];
  return (
    <>
      {profiles.length > 0 && (
        <Panel title="Profiles" label="The library profile list">
          <Rows label="Profiles" cols={profileCols} items={profiles} keyOf={(p) => p.id} />
        </Panel>
      )}
      {fragments.length > 0 && (
        <Panel title="Fragments" label="The library fragment list">
          <Rows label="Fragments" cols={fragmentCols} items={fragments} keyOf={(f) => f.id} />
        </Panel>
      )}
    </>
  );
}
