// The Configuration page of one machine (persistence-api.md §3.1.2, ginsys/bronzeward#1730), to read only: each setting that
// the machine gets, the text that gives it and what that text beats, in the words of `config show --machine`. The page
// concludes nothing that the server's answer does not say.

import { AddSetting, Waiting } from "./add-setting.tsx";
import { Fragments } from "./attach.tsx";
import { Cards } from "./cards.tsx";
import type { components } from "./api/v1";
import { Changing } from "./change-form.tsx";
import { type Answer, type MachineAnswer, type MachineRow, machineRows, type Said, settingWords, sheets, UNDECIDED_BY_PLACE } from "./configuration-rows.ts";
import { cannotWait, machineName, NotRead, PLACE_REVISION, Places, Refused, roleWords, Sheets, shown, Source, useAnswers, useHold, useSchema, type View, viewOf } from "./configuration.tsx";
import { PageHead } from "./layout.tsx";
import { Profiles } from "./profiles.tsx";
import { Ref, useItem, usePending } from "./list.tsx";
import { safeWord } from "./safe.ts";
import { useServerRevision } from "./shell.tsx";
import { Loading, Status } from "./states.tsx";
import { useReleaseNames } from "./titles.tsx";
import { inRules } from "./where.tsx";
import { roleWords as roleWord, UNNAMED_MACHINE } from "./words.ts";

type S = components["schemas"];

// The first server revision whose configuration read takes a machine.
const MACHINE_REVISION = 54;

export const UNREAD_WORDS: Record<NonNullable<MachineAnswer["reason"]>, string> = {
  "no-import-base": "no imported configuration is in use for it yet",
  "not-settings": "a text cannot be read as settings",
  "secret-not-text": "a text names a secret that is not plain text, so what it does is not known without its value",
  "not-composed": "its texts cannot be put together in this read",
  differs: "read by place, its texts would give another configuration than today",
};

// The release that the last two sentences speak of is the one with the imported configuration, not always the Applied one.
const IMPORTED = "the release with this machine's imported configuration";
const OWN_TEXT: Record<Exclude<NonNullable<MachineAnswer["ownText"]>, "read">, string> = {
  keys: `You may not read this machine's own settings. Only those that ${IMPORTED} shows are named below.`,
  hidden: "You may not read this machine's own settings: a warden hid them. None is named below.",
  "not-shown": `You may not read this machine's own settings, and ${IMPORTED} does not show which there are. None is named below.`,
};

const NOT_HERE = "You cannot change a setting of this machine here.";

export function MachineConfigurationPage({ cluster, machine }: { cluster: string; machine: string }) {
  const revision = useServerRevision();
  if (revision !== undefined && revision < MACHINE_REVISION) {
    return (
      <>
        <PageHead heading="Configuration" where={inRules(cluster, false)} />
        <Status>This server serves API revision {revision}; reading a machine's configuration needs revision {MACHINE_REVISION} or later.</Status>
      </>
    );
  }
  // The list of places and machines is the answer of the place of all machines, which is newer than the machine's.
  return <MachineItem cluster={cluster} machine={machine} listed={revision === undefined || revision >= PLACE_REVISION} />;
}

function MachineItem({ cluster, machine, listed }: { cluster: string; machine: string; listed: boolean }) {
  const item = `/clusters/${encodeURIComponent(cluster)}`;
  const c = useItem<S["ClusterBody"]>(item);
  const read = useAnswers<MachineAnswer | Answer>([`${item}/configuration?machine=${encodeURIComponent(machine)}`, ...(listed ? [`${item}/configuration?place=all`] : [])]);
  // The answer of the place of all machines gives the list and no rows: the machine's own answer alone is asked.
  const [got, hold, column] = useHold(read, (was, now) => {
    const [before, after] = [was[0] as MachineAnswer, now[0] as MachineAnswer];
    const rowsOf = (a: MachineAnswer) => Object.values(machineRows(a)).flat();
    return cannotWait([after], rowsOf(before), rowsOf(after));
  });
  const { done, schema } = useSchema(c.kind === "ok" ? c.data.contract : undefined);
  const failed = got?.find((l) => l.kind !== "ok");
  const pending = usePending(failed ?? c, failed === undefined ? "the cluster" : "the configuration");
  const [one, all] = (got ?? []).map((l) => (l as { data: unknown }).data) as [MachineAnswer?, Answer?];
  const name = one === undefined ? undefined : machineName(one.machine.name) ?? UNNAMED_MACHINE;
  const head = <PageHead heading={name === undefined ? "Configuration" : `Configuration of ${name}`} where={inRules(cluster, false)} />;
  if (pending !== undefined) return <>{head}{pending}</>;
  if (one === undefined || name === undefined || c.kind !== "ok" || !done) return <>{head}<Loading what="the configuration" /></>;
  const view = viewOf(cluster, [one.machine, ...(all?.machines ?? []), ...(all?.withoutRole ?? [])]);
  const role = one.machine.role;
  const rows = machineRows(one);
  const groups = { machine: sheets(rows.machine, schema), role: sheets(rows.role, schema), all: sheets(rows.all, schema) };
  const roleOf = roleWords([role ?? ""]);
  const onPage = new Set(Object.values(rows).flat().map((r) => settingWords(r.document, r.pointer)));
  const above = (["all", "controlplane", "worker"] as const).filter((p) => p === "all" || p === role).map((place) => ({ place }));
  const wider = [
    ["role", role === "controlplane" ? "From Control planes" : role === "worker" ? "From Workers" : "From its role"],
    ["all", "From All machines"],
  ] as const;
  return (
    <>
      {head}
      <div className="configuration">
        {all !== undefined && <Places cluster={cluster} machine={machine} machines={all.machines} />}
        <div key={machine} ref={column} tabIndex={-1}><Changing cluster={cluster} target={{ machine, name }} schema={schema} hold={hold} unable={one.ownText === "read" ? undefined : NOT_HERE}>
          <p>{role == null ? "no role recorded" : safeWord(roleWord(role))}, in cluster {safeWord(c.data.name)}. <Ref to={`/machines/${encodeURIComponent(machine)}`}>Page of this machine</Ref></p>
          <Sentences answer={one} rows={[...rows.machine, ...rows.role, ...rows.all]} notRead={all?.notRead.filter((n) => n.machines.includes(machine)) ?? []} view={view} role={roleOf} />
          <AddSetting onPage={onPage} contract={c.data.contract} />
          <Profiles have={all === undefined ? [one] : [one, all]} />
          <Fragments have={all === undefined ? [one] : [one, all]} />
          <Waiting onPage={onPage} wider={above} contract={c.data.contract} />
          <Cards />
          {rows.machine.length > 0 && (
            <section className="near" aria-label={`Only for ${name}`}>
              <h3>Only for {name}</h3>
              <Sheets groups={groups.machine} view={view} role={roleOf} />
            </section>
          )}
          {wider.map(([key, title]) => rows[key].length > 0 && (
            // A line that no place decides is not left in a closed section.
            <details className="far" key={key} open={rows[key].some((r) => r.open)}>
              <summary><b>{title}</b> <span className="subjects">{groups[key].flatMap((g) => g.sheets.map((s) => shown(s.title))).join(", ")}</span></summary>
              <Sheets groups={groups[key]} view={view} role={roleOf} />
            </details>
          ))}
        </Changing></div>
      </div>
    </>
  );
}

// The sentences above the lines, in the order in which `config show` prints them: what the answer does not say stands
// above the settings, so that an empty page is not read as "nothing".
function Sentences({ answer: b, rows, notRead, view, role }: { answer: MachineAnswer; rows: readonly MachineRow[]; notRead: Answer["notRead"]; view: View; role: string }) {
  const decidedBy = (by: keyof typeof UNDECIDED_BY_PLACE) => rows.filter((r) => r.by === by).map((r) => settingWords(r.document, r.pointer)).sort();
  const text = (t: S["ConfigurationText"]): Said => ({ ...t, outcome: { kind: "not-told" } });
  const texts = (all: readonly S["ConfigurationText"][]) => all.map((t, i) => <span key={i}>{i > 0 && " and "}<Source said={text(t)} role={role} /></span>);
  return (
    <>
      <ReleaseSaid release={b.release} />
      {b.readable === false && (
        <Status>
          This machine cannot be read setting by setting: {b.reason === null ? "the server gives no reason" : UNREAD_WORDS[b.reason] ?? safeWord(b.reason)}.
          {(b.at?.length ?? 0) > 0 && ` This is about: ${b.at!.map((k) => safeWord(settingWords(k.document, k.pointer))).join(", ")}.`}
        </Status>
      )}
      {b.readable === false && <NotRead entries={notRead} view={view} />}
      {b.ownText !== null && b.ownText !== "read" && <p>{OWN_TEXT[b.ownText]}</p>}
      {b.ownTextNotRead && rows.length > 0 && <p>They can give more settings than are named below, and other values than the fragments give.</p>}
      {b.readable === null && <p>Not checked, since that needs its own settings: whether these texts give what the machine gets.</p>}
      <Refused answer={b} view={view} />
      {(["order", "together"] as const).map((by) => {
        const of = decidedBy(by);
        return of.length > 0 && <Status key={by}>{UNDECIDED_BY_PLACE[by]}: {of.map((w) => safeWord(w)).join(", ")}.</Status>;
      })}
      {b.twoForms?.map((f, i) => (
        <Status key={i}>{safeWord(f.old)} stands in two forms: the old field, in {texts(f.oldIn)}, and the document {safeWord(f.kind)}, in {texts(f.newerIn)}.</Status>
      ))}
      {b.hostname !== null && <p>These texts together give no host name. A release fills in the machine's name: {safeWord(b.hostname)}.</p>}
      {rows.length === 0 && b.readable !== false && <p>No setting is named.</p>}
    </>
  );
}

export const ReleaseSaid = ({ release }: { release: MachineAnswer["release"] }) =>
  release === null ? <p>No release is applied to this machine yet.</p> : <Applied release={release.id} same={release.sameTexts} />;

// The Applied release, named as the other pages name a release.
function Applied({ release, same }: { release: string; same: boolean }) {
  const name = useReleaseNames(release)(release);
  return (
    <p>
      Its Applied release is <Ref to={`/releases/${encodeURIComponent(release)}`}>{name}</Ref>. What was last verified on the machine{" "}
      {same ? "was made from these texts" : "can differ from what is shown here"}.
    </p>
  );
}
