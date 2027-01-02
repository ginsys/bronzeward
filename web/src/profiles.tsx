// Profiles on the page Configuration (ginsys/bronzeward#1731, persistence-api.md §3.1.2 and §3.7): those that stand on
// the page's machines, and Attach and Detach of one. The press, the finder and what is said of other machines are those
// of fragments (attach.tsx).

import type { components } from "./api/v1";
import { and, byItselfAfter, elsewhereWords, Finder, holds, type Opened, ownerWords, placeWords, Press, reaches, useItems, WAITING_PROFILE, waitingAt } from "./attach.tsx";
import { type Editing, useChanging } from "./change-form.tsx";
import type { Change } from "./changes.ts";
import { type Answer, type MachineAnswer } from "./configuration-rows.ts";
import { machineName, shown } from "./configuration.tsx";
import { useEach, useList, usePending } from "./list.tsx";
import { changed, type Pin, withFragments } from "./profile-words.ts";
import { type Attached, attachedIn, standing } from "./standing.ts";
import { Loading, Status } from "./states.tsx";

type S = components["schemas"];
type Standing = S["ConfigurationProfile"];

// `have` are the configuration answers the page read itself: the answer of the place of all machines says every
// profile and where it stands.
export function Profiles({ have }: { have: readonly (Answer | MachineAnswer)[] }) {
  const editing = useChanging();
  const everyone = have.find((a): a is Answer => "place" in a && a.place === "all");
  if (editing === undefined || everyone === undefined) return null;
  // A server before the read of the profiles leaves the member out, whatever the generated type says.
  const all = (everyone as { profiles?: Standing[] }).profiles;
  if (all === undefined) return <section className="profiles" aria-label="Profiles here"><h3>Profiles here</h3><Status>This server cannot say which profiles stand here.</Status></section>;
  return <Section editing={editing} have={have} everyone={everyone} all={all} />;
}

function Section({ editing, have, everyone, all }: { editing: Editing; have: readonly (Answer | MachineAnswer)[]; everyone: Answer; all: readonly Standing[] }) {
  const { cluster, target, author } = editing;
  const [list] = useList<S["ProfileBody"]>("/profiles", "", true);
  const listPending = usePending(list, "the list of profiles");
  const items = useItems(editing, "profile");
  const { opened, box, waiting, still, open, close } = items;

  const members = [...everyone.machines, ...everyone.withoutRole];
  const roles = new Map(members.map((m) => [m.id, m.role]));
  const names = new Map(members.map((m) => [m.id, machineName(m.name)]));
  const own = "machine" in target ? undefined : have.find((a): a is Answer => "place" in a && a.place === target.place);
  const page = "machine" in target ? [target.machine] : own?.machines.map((m) => m.id) ?? [];
  const lines = all.filter((p) => p.machines.some((m) => page.includes(m)));
  const heads = list.kind === "ok" ? list.data.items : [];
  const panel = (p: Opened) => <ProfilePress key={`${p.at} ${p.act}`} editing={editing} opened={p} have={have} attached={attachedIn(everyone)} all={all} profileHeads={heads} page={page} roles={roles} names={names} close={() => close(p)} />;

  const line = (s: Standing) => {
    const head = heads.find((h) => h.id === s.id);
    const rows = waiting(s.id);
    const coming = rows.find((c) => c.act === "attach");
    const going = rows.some((c) => c.act === "detach");
    const on = page.filter((m) => s.machines.includes(m)).length;
    const newer = head?.revision != null && head.revisionNumber! > s.number;
    // As for a fragment: the newer version, else the same one for the machines of the place that lack it.
    const to = head?.revision == null ? undefined
      : newer ? (coming?.itemRevision === head.revision ? undefined : { revision: head.revision, number: head.revisionNumber! })
        : coming === undefined && on < page.length && (head.cluster == null || head.revision === s.revision) ? { revision: s.revision, number: s.number } : undefined;
    const takes = head !== undefined && !going;
    const label = `profile ${shown(s.name)} (${ownerWords(s.cluster)})`;
    return (
      <li className="profile" key={s.id} data-profile={s.id} tabIndex={-1}>
        <div className="row">
          <span className="what"><b>{shown(s.name)}</b> · version {s.number} · {ownerWords(s.cluster)}{on < page.length && ` · on ${on} of ${page.length} machines`}</span>
          {opened?.at !== s.id && author && head !== undefined && (to !== undefined || takes) && (
            <span className="acts">
              {to !== undefined && <button type="button" className="outline" aria-label={`Attach ${label}, version ${to.number}`} disabled={still} onClick={() => open(s.id, "attach", head, to)}>{to.number === s.number ? "Attach" : `Attach version ${to.number}`}</button>}
              {takes && <button type="button" className="outline" aria-label={`Detach ${label}`} disabled={still} onClick={() => open(s.id, "detach", head)}>Detach</button>}
            </span>
          )}
        </div>
        <p>{s.fragments.length === 0 ? "Brings no fragment." : `Brings ${s.fragments.map((f) => `${shown(f.fragment)} version ${f.number} (${ownerWords(f.cluster)})`).join(", ")}.`}</p>
        {newer && coming?.itemRevision !== head.revision && <p>Newer: version {head.revisionNumber}</p>}
        {coming !== undefined && <p>A change waits: version {coming.itemRevisionNumber} comes to {placeWords(target)}.</p>}
        {going && <p>A change waits: it goes from {placeWords(target)}.</p>}
        {opened?.at === s.id && panel(opened)}
      </li>
    );
  };

  return (
    <section className="profiles" aria-label="Profiles here" ref={box} tabIndex={-1}>
      <h3>Profiles here</h3>
      {lines.length === 0 ? <p className="none">No profile stands here.</p> : <ul>{lines.map(line)}</ul>}
      {listPending}
      {author && list.kind === "ok" && <Finder items={items} kind="profile" heads={heads} cluster={cluster} panel={panel} />}
    </section>
  );
}

// The press on a profile: what the version brings is read where the page does not hold it, then said.
function ProfilePress({ editing, opened: p, have, attached, all, profileHeads, page, roles, names, close }: {
  editing: Editing; opened: Opened; have: readonly (Answer | MachineAnswer)[]; attached: readonly Attached[] | undefined; all: readonly Standing[]; profileHeads: readonly S["ProfileBody"][]; page: readonly string[];
  roles: ReadonlyMap<string, string | null>; names: ReadonlyMap<string, string | undefined>; close: () => void;
}) {
  const { target } = editing;
  const onPage = (machines: readonly string[]) => machines.some((m) => page.includes(m));
  const was = all.find((s) => s.name === p.name && onPage(s.machines));
  const known = p.act === "detach" ? all.find((s) => s.id === p.head) : all.find((s) => s.revision === p.revision);
  const path = (kind: "profile" | "fragment", id: string) => `/${kind}-revisions/${encodeURIComponent(id)}`;
  const versionPath = known === undefined && p.revision !== undefined ? path("profile", p.revision) : undefined;
  const version = useEach(versionPath === undefined ? [] : [versionPath]).get(versionPath ?? "") as S["ProfileRevisionBody"] | null | undefined;
  const pinned = version?.fragments ?? [];
  const read = useEach(pinned.map((id) => path("fragment", id)));
  // A fragment of one machine is in no line of a place, so its layer is needed to know whether the page can tell.
  const [fragments] = useList<S["FragmentBody"]>("/fragments", "", true);
  const bodies = pinned.map((id) => read.get(path("fragment", id)) as S["FragmentRevisionBody"] | null | undefined);
  const pins: readonly Pin[] | undefined = known !== undefined ? known.fragments
    : version == null || bodies.some((b) => b == null) ? undefined
      : bodies.map((b) => ({ fragment: b!.name, revision: b!.id, number: b!.number, cluster: b!.cluster }));
  const failed = version === null || bodies.includes(null);

  const waitsAt = (m: string) => waitingAt(editing.changes, m, roles, [...(fragments.kind === "ok" ? fragments.data.items : []), ...profileHeads]);
  // Which of the fragments that the press would take away something else keeps, among the page's machines that have the
  // profile `held`: what is said of it, and what still goes somewhere. A server that does not say what is attached by
  // itself, and a list of fragments that cannot be read, give the answer below.
  const kept =(going: readonly Pin[], held: readonly string[]) => {
    const from = page.filter((m) => held.includes(m));
    const heads = fragments.kind === "ok" ? fragments.data.items : [];
    // An attach replaces by name, so the other owner's profile of the name is no other source there.
    const others = all.filter((s) => (p.act === "attach" ? s.name !== p.name : s.id !== p.head));
    const some = going.flatMap((g) => {
      const itself = from.filter((m) => byItselfAfter({ name: g.fragment, revision: g.revision, cluster: g.cluster }, attached!.some((a) => a.revision === g.revision && a.machines.includes(m)), waitsAt(m), heads));
      const brought = from.filter((m) => others.some((s) => s.machines.includes(m) && holds(s, waitsAt(m)) && s.fragments.some((f) => f.revision === g.revision)));
      const on = new Set([...itself, ...brought]).size;
      return on === 0 ? [] : [{ fragment: g.fragment, name: shown(g.fragment), on, itself: itself.length > 0, brought: brought.length > 0 }];
    });
    // One cause where only one holds.
    type Cause = { itself: boolean; brought: boolean };
    const because = (subject: string, object: string, one: boolean, c: Cause) => {
      const by = `${subject} ${one ? "is" : "are"} also attached by ${one ? "itself" : "themselves"}`;
      return !c.brought ? by : !c.itself ? `another profile brings ${object}` : `${by} or brought by another profile`;
    };
    const whole = some.filter((k) => k.on === from.length);
    const groups = [...new Set(whole.map((k) => `${k.itself} ${k.brought}`))].map((key) => whole.filter((k) => `${k.itself} ${k.brought}` === key));
    const nothingGoes = p.act === "detach" && going.length > 0 && whole.length === going.length;
    const first = whole.length === 0 ? ""
      : nothingGoes ? ` ${whole.length === 1 ? "Its fragment stays" : "Its fragments stay"}: ${groups.map((g) => because(and(g.map((k) => k.name)), and(g.map((k) => k.name)), g.length === 1, g[0]!)).join(", and ")}.`
        : groups.map((g) => ` ${and(g.map((k) => k.name))} ${g.length === 1 ? "stays" : "stay"}: ${because(g.length === 1 ? "it" : "they", g.length === 1 ? "it" : "them", g.length === 1, g[0]!)}.`).join("");
    const parts = some.filter((k) => k.on < from.length).map((k) => ` ${k.name} stays at ${k.on} of ${from.length} machines, where ${because("it", "it", true, k)}.`);
    // What an attach that waits brings is not read here.
    const more = editing.changes.some((c) => c.act === "attach" && c.profile !== undefined && c.profile !== p.head && from.some((m) => reaches(c, m, roles))) ? WAITING_PROFILE : "";
    return { words: `${first}${parts.join("")}${more}`, goes: going.filter((g) => !whole.some((k) => k.fragment === g.fragment)) };
  };
  // Whether a fragment that the press would take away is brought by something else on these machines.
  const stays = (going: readonly Pin[]) => {
    const direct = standing(have).filter((s) => page.some((m) => s.direct.has(m)));
    const unread = have.some((a) => a.readable === false) || fragments.kind !== "ok";
    return going.some((g) => unread || direct.some((s) => s.name === g.fragment)
      // An attach replaces by name, so the other owner's profile of the name is no other source there.
      || all.some((s) => (p.act === "attach" ? s.name !== p.name : s.id !== p.head) && onPage(s.machines) && s.fragments.some((f) => f.fragment === g.fragment))
      // What an attach that waits brings is not read here.
      || editing.changes.some((c) => c.act === "attach" && c.profile !== p.head && page.some((m) => reaches(c, m, roles)))
      || (!("machine" in target) && fragments.data.items.some((f) => f.name === g.fragment && (f.layer === "workload" || f.layer === "override"))));
  };

  const name = shown(p.name);
  const these = "machine" in target ? "it" : "these machines";
  // The server takes a profile of the cluster's own only while each of the cluster's own fragments in it is what that
  // fragment holds now.
  const old = p.act === "attach" && p.owner !== ownerWords(null) && fragments.kind === "ok"
    ? pins?.find((q) => q.cluster !== null && fragments.data.items.some((f) => f.name === q.fragment && f.cluster === q.cluster && f.revision !== q.revision))
    : undefined;
  const removed = old !== undefined && fragments.kind === "ok" && fragments.data.items.some((f) => f.name === old.fragment && f.cluster === old.cluster && f.revision == null);
  const why = failed ? "What this version brings could not be read."
    : old === undefined ? undefined
      : removed ? `Not possible now: ${name} brings ${shown(old.fragment)}, which this cluster no longer has. In the Library, save ${name} without ${shown(old.fragment)} first.`
        : `Not possible now: ${name} brings an older version of ${shown(old.fragment)} than this cluster has. In the Library, save ${name} with the newer version of ${shown(old.fragment)} first.`;
  let lead: string | undefined;
  let after = "";
  if (pins !== undefined && fragments.kind !== "loading" && old === undefined) {
    // What an attach that waits brings or replaces is not worked out here, so a detach beside one names no fragment.
    if (p.act === "detach" && editing.changes.some((c) => c.act === "attach" && c.profile !== undefined && page.some((m) => reaches(c, m, roles)))) {
      lead = `Profile ${name} (${p.owner}) goes from ${placeWords(target)}, with the fragments that only it brings.`;
      after = " A fragment that is also attached by itself, or that another profile brings, stays. Changes shows what each machine would get.";
    } else if (p.act === "detach") {
      const left = attached !== undefined && fragments.kind === "ok" ? kept(pins, known?.machines ?? []) : undefined;
      const goes = left?.goes ?? pins;
      // A fragment that stays at every machine is not listed as going.
      const listed = goes.length === 0 && pins.length > 0 ? "" : `, ${withFragments(goes)}`;
      lead = `Profile ${name} (${p.owner}) goes from ${placeWords(target)}${listed}.`;
      after = left !== undefined ? left.words : stays(pins) ? " A fragment that something else brings stays." : "";
    } else {
      const other = was !== undefined && was.revision !== p.revision;
      const going = other ? was.fragments.filter((w) => !pins.some((q) => q.revision === w.revision)) : [];
      const left = other && attached !== undefined && fragments.kind === "ok" ? kept(going, was.machines) : undefined;
      // A fragment that the version drops and that stays at every machine is not said to go.
      const against = other ? changed(was.fragments.filter((w) => left === undefined || pins.some((q) => q.fragment === w.fragment) || left.goes.includes(w)), pins) : "";
      // The other owner counts its versions apart, so whose it is is said.
      const before = !other ? "" : `${ownerWords(was.cluster) === p.owner ? "" : was.cluster === null ? "the library's " : "this cluster's "}version ${was.number}`;
      const comes = `Profile ${name} version ${p.number} (${p.owner}) comes to ${placeWords(target)}`;
      // The changes alone say what comes only where every machine of the page has the old version.
      const held = other && page.every((m) => was.machines.includes(m));
      lead = against !== "" && held ? `${comes}.` : `${comes}, ${withFragments(pins)}.`;
      if (against !== "") lead += ` Against ${before}: ${against}.`;
      if (other) {
        after = left?.words ?? "";
        lead += ` Every other version of ${name} goes from ${these}, wherever it stands now${left === undefined && stays(going) ?"; a fragment that something else brings stays" : ""}.`;
      }
    }
  }
  const of = all.filter((s) => s.name === p.name && (p.act === "attach" || s.id === p.head))
    .map((s) => ({ owner: ownerWords(s.cluster), number: s.number, machines: attached === undefined ? s.machines : s.machines.filter((m) => holds(s, waitsAt(m))) }));

  return <Press editing={editing} opened={p} lead={lead} why={why} elsewhere={elsewhereWords(p, of, page, roles)} after={after} names={names} close={close} />;
}
