import { readFileSync } from "node:fs";
import { createElement as h, type ReactElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import {
  type Choice, ConfirmationLine, ENTRY_EFFECTS, identityChoices, type Line,EnterRecovery, Entered, ExitRecovery, nextStep, NORMAL_START, noteEntry, PRE_ENTRY, PreEntry, RECOVERY_START, RecoveryBanner, RecoveryRead, recoveryWithheld, REVOCATION_LIMITS, Revocation, revocationConfirmation, scopeSummary,
  stamp, startModeOf, startRefusal, UNKNOWN_START, unreleased,
} from "./recovery.tsx";
import { type Problem, type ReadResult, TRANSPORT_FAILURE } from "./request.ts";
import { type Role, ShellContext } from "./shell.tsx";
import { MARK_NEXT } from "./words.ts";
import { Writes } from "./write.ts";

const html = (e: ReactElement) => renderToStaticMarkup(e);
function status(e: ReactElement): string {
  const m = /<p(?: role="alert")? data-testid="[a-z-]+">(.*?)<\/p>/.exec(html(e));
  expect(m, html(e)).not.toBeNull();
  return m![1]!.replace(/<!-- -->/g, "").trim();
}
const problem = (code: string, extra: Record<string, unknown> = {}): Problem => ({ type: `urn:bronzeward:problem:${code}`, title: code, status: 409, ...extra });
const refused = (p: Problem): ReadResult<{ startMode?: string }> => ({ kind: "refused", status: p.status, problem: p });
const scopes = (...states: string[]) => states.map((state, i) => ({ machine: `mch_${i}`, state }));

// The markup without the reference block's text, the one place a report is printed (problems.tsx RequestRef).
const outside = (markup: string) => markup.replace(/<pre [^>]*aria-label="Report text">[\s\S]*?<\/pre>/g, "");

describe("client contracts §8.5 start mode", () => {
  test("GET /server's startMode, or the process's refusal, shows it; a scope's refusal does not", () => {
    expect(startModeOf({ kind: "ok", data: { startMode: "normal" } })).toBe("normal");
    expect(startModeOf({ kind: "ok", data: { startMode: "recovery" } })).toBe("recovery");
    expect(startModeOf(refused(problem("recovery-mode-active")))).toBe("recovery");
    expect(startRefusal(refused(problem("recovery-mode-active")))).toBe(true);
    expect(startModeOf(refused(problem("recovery-mode-active", { scope: "mch_a" })))).toBeUndefined();
    expect(startRefusal(refused(problem("recovery-mode-active", { scope: "mch_a" })))).toBe(false);
    expect(startModeOf(refused(problem("conflict")))).toBeUndefined();
    expect(startModeOf({ kind: "transport" })).toBeUndefined();
  });

  test("a start mode the page does not know is unknown, never the mode it showed before (§7 item 2)", () => {
    expect(startModeOf({ kind: "ok", data: { startMode: "paused" } })).toBe("unknown");
    expect(startModeOf({ kind: "ok", data: { startMode: "" } })).toBe("unknown");
    expect(startModeOf({ kind: "ok", data: {} })).toBeUndefined();
  });
});

describe("the recovery banner", () => {
  test("the scope summary", () => {
    expect(scopeSummary([])).toBe("No machine scopes.");
    expect(scopeSummary(scopes("ready", "blocked", "pre-restore-unaccounted", "unresolved"))).toBe("4 of 4 scopes not released: none can commit.");
    expect(scopeSummary(scopes("released", "ready"))).toBe("1 of 2 scopes not released: those cannot commit.");
    expect(scopeSummary(scopes("released", "released"))).toBe("All 2 scopes released.");
  });

  test("states the entry, the epoch, the scopes and the process's restriction, or that the mode is unknown", () => {
    const enteredAt = new Date("2026-10-26T10:42:00").toISOString();
    const recovery = { epoch: "ep_r2l", recoveryMode: true, exit: null, scopes: scopes("ready"), entry: { enteredBy: "h-recovery", enteredAt, stoppedAt: enteredAt, reason: "restore", restored: [] } };
    expect(status(h(RecoveryBanner, { recovery, mode: "recovery" }))).toBe(`Recovery mode since 10:42. 1 of 1 scopes not released: none can commit. Drafts can be edited. ${RECOVERY_START}`);
    expect(status(h(RecoveryBanner, { recovery, mode: "normal" }))).toBe("Recovery mode since 10:42. 1 of 1 scopes not released: none can commit. Drafts can be edited.");
    expect(status(h(RecoveryBanner, { recovery: undefined, mode: "unknown" }))).toBe(`Recovery mode. Drafts can be edited. ${UNKNOWN_START}`);
  });

  test("its own read without data is shown under it with the catalogue's text, under its own test id", () => {
    expect(status(h(RecoveryRead, { res: { kind: "transport" } }))).toBe(TRANSPORT_FAILURE);
    expect(html(h(RecoveryRead, { res: { kind: "transport" } }))).toContain('data-testid="recovery-read"');
    expect(status(h(RecoveryRead, { res: { kind: "defect", message: "the response is not JSON" } }))).toBe("Not read: the response is not JSON.");
    const p = { ...problem("internal-error"), status: 500, title: "Internal error", instance: "req-9" };
    expect(status(h(RecoveryRead, { res: { kind: "unavailable", status: 500, problem: p } }))).toBe("Not read. The server failed while handling the request. Report it with the reference below.");
    expect(status(h(RecoveryRead, { res: { kind: "refused", status: 502, problem: null } }))).toBe("Not read: the server answered 502.");
    expect(html(h(RecoveryRead, { res: { kind: "discarded" } }))).toBe("");
  });

  // GET /recovery needs viewer on the whole installation: a person who holds roles on one cluster only is
  // refused it, and the banner shows the mode without it (persistence and API §10.6). It names no epoch.
  test("a person who may not read what recovery holds is told so in one sentence, and the refusal is not shown", () => {
    const forbidden = { kind: "refused", status: 403, problem: { ...problem("forbidden"), status: 403 } } as const;
    expect(recoveryWithheld(forbidden)).toBe(true);
    expect(recoveryWithheld({ kind: "refused", status: 403, problem: { ...problem("identity-revoked"), status: 403 } })).toBe(false);
    expect(recoveryWithheld({ kind: "refused", status: 502, problem: null })).toBe(false);
    expect(recoveryWithheld({ kind: "transport" })).toBe(false);
    const text = status(h(RecoveryBanner, { recovery: undefined, mode: "normal", withheld: true }));
    expect(text).toBe("Recovery mode. What recovery holds is shown only to someone with the viewer role on the whole installation. Drafts can be edited.");
    expect(text).not.toMatch(/epoch|scope/i);
    // Under the banner nothing is shown for it; on the console page, which has no banner of its own outside
    // recovery mode, the refusal is shown as for any other.
    expect(html(h(RecoveryRead, { res: forbidden, underBanner: true }))).toBe("");
    expect(html(h(RecoveryRead, { res: forbidden }))).toContain('data-testid="recovery-read"');
    // Another 403 stays a refusal the page shows, under the banner too.
    const revoked = { kind: "refused", status: 403, problem: { ...problem("identity-revoked"), status: 403 } } as const;
    expect(html(h(RecoveryRead, { res: revoked, underBanner: true }))).not.toBe("");
    expect(html(h(RecoveryRead, { res: revoked }))).not.toBe("");
  });

  test("before the entry: the process's restriction, and a read again", () => {
    const refused = { kind: "refused", status: 409, problem: { type: "urn:bronzeward:problem:recovery-mode-active", title: "Recovery mode active", status: 409, detail: "only the recovery entry", instance: "req-pre" } } as const;
    expect(status(h(PreEntry, { res: refused, onRead: () => {} }))).toBe(PRE_ENTRY);
    expect(html(h(PreEntry, { res: refused, onRead: () => {} }))).toContain(">Read again</button>");
    // §8.2: the refusal in words, its detail and its request number stay shown under the restriction; the page
    // is where the entry is made, so the words carry no "wait for an administrator".
    const shown = html(h(PreEntry, { res: refused, onRead: () => {} }));
    expect(shown).toContain('<p data-testid="problem">Not read. The server refuses this until a recovery is finished. The server says: only the recovery entry.</p>');
    expect(shown).toContain("Request: req-pre");
    expect(outside(shown)).not.toContain("req-pre");
  });
});

describe("the console's parts (#364)", () => {
  const writes = new Writes(() => "https://idp.invalid SYNTH-sub-1");
  // A page's line of links goes through the reads' navigation, which here answer nothing.
  const reads = { go: () => {}, client: { read: async () => ({ kind: "refused", status: 404, problem: null }) }, settle: () => false, undropped: () => () => true, view: "v", again: 0, regained: 0 } as unknown as Reads;
  const shell = (roles: Role[], e: ReactElement, offline = false) => html(h(ShellContext, { value: { roles, offline } }, h(WritesProvider, { value: writes }, h(ReadsProvider, { value: reads }, e))));
  const ADMIN: Role[] = ["viewer", "author", "publisher", "warden", "admin"];

  test("each state's next step is text, and a scope outside recovery is not counted", () => {
    expect(nextStep("pre-restore-unaccounted")).toMatch(/^Account the scope/);
    expect(nextStep("ready")).toBe("Release the scope. A release is not an approval.");
    expect(nextStep("released")).toBe("None.");
    // An unresolved scope can stay so after its operation ended, or the operation can be cancelled
    // first: the restart is conditional, and the other way is to mark the scope now.
    // One that sent nothing is resolved now, as `recovery status` says: only one with an attempt waits for the restart.
    expect(nextStep("unresolved")).toMatch(/^Read the machine's operations\. If one has not ended: with no attempt, press Open in Recovery on its page, then Resolve as cancelled; with an attempt, it is classified after the normal restart\./);
    expect(nextStep("unresolved")).toMatch(/If none holds the scope, mark it again now\.$/);
    expect(MARK_NEXT["unresolved"]).toContain("With no attempt, press Open in Recovery on its page, then Resolve as cancelled");
    // A scope is also blocked after a plain accounting, until it is marked: the step does not claim a missing key.
    expect(nextStep("blocked")).toMatch(/^Mark the scope, then read its recorded cause/);
    expect(nextStep("blocked")).not.toMatch(/Keys are missing/);
    expect(unreleased(scopes("normal", "released", "ready", "blocked")).map((s) => s.state)).toEqual(["ready", "blocked"]);
  });

  test("the entry form states the effects before its one control, which asks for nothing typed back", () => {
    const form = shell([], h(EnterRecovery));
    const escaped = ENTRY_EFFECTS.map((e) => e.replaceAll("'", "&#x27;"));
    for (const effect of escaped) expect(form).toContain(effect);
    // A restore of the database forgets what happened after the moment restored to, which is not always the backup's; a
    // restore of the provider or the credential store alone forgets no revocation.
    expect(form).toContain("First, if you restored the database: put everybody removed after the moment you restored to in auth.deniedSubjects and restart the recovery instance, because the restore forgot those revocations.");
    for (const family of ["database", "provider", "credential-store"]) expect(form).toContain(`name="${family}-backup"`);
    expect(form.indexOf(escaped[0]!)).toBeLessThan(form.indexOf(">Enter recovery</button>"));
    expect(form).toMatch(/<button type="submit">Enter recovery<\/button>/);
    expect(form).not.toContain("Type enter");
    // The shell draws this form for every address before recovery is entered, so a "Recovery" link above it would lead back to it.
    expect(form).not.toContain('aria-label="Where you are"');
    // Offline, the one press is off with its reason.
    expect(shell([], h(EnterRecovery), true)).toMatch(/<button type="submit" disabled="">Enter recovery<\/button> Offline/);
    // No role was read before the entry, so no role text is shown; offline is.
    expect(form).not.toContain("Needs");
    expect(shell([], h(EnterRecovery), true)).toContain("Offline");
    // Outside the page's writes there is no form.
    expect(html(h(EnterRecovery))).toBe("");
  });

  test("the exit is off for a role without admin, and while a scope is not released", () => {
    const exit = (roles: Role[], held: number, recoveryMode = true) => shell(roles, h(ExitRecovery, { held, recoveryMode, onChanged: () => {} }));
    expect(exit(["viewer", "author", "publisher", "warden"], 0)).toContain("Needs admin");
    expect(exit(ADMIN, 2)).toContain("2 scopes not released (ready is not released)");
    expect(exit(ADMIN, 1)).toContain("1 scope not released (ready is not released)");
    expect(exit(ADMIN, 0, false)).toContain("Recovery mode is off");
    const open = exit(ADMIN, 0);
    expect(open).toMatch(/<button type="submit" class="outline">Exit recovery<\/button>/);
    expect(open).not.toContain("not released");
  });

  test("the entry's result in the header: its body, a saved success that could not be read, a start that takes none", () => {
    try {
      expect(html(h(Entered))).toBe("");
      noteEntry({ act: "act_a", epoch: "ep_new", previousEpoch: "ep_old", machines: 2, operations: [] } as never);
      expect(html(h(Entered))).toContain("Recovery mode entered.");
      expect(html(h(Entered))).not.toContain("ep_new");
      // The operations it took over are counted, never listed by identifier.
      noteEntry({ act: "act_a", epoch: "ep_new", previousEpoch: "ep_old", machines: 2, operations: ["op_k2pq3rstuvwxyz234567abcdef"] } as never);
      expect(html(h(Entered))).toContain("Apply-config operations taken over: 1.");
      expect(html(h(Entered))).not.toContain("op_k2pq");
      // A success whose body could not be read stays saved: no body is read from it.
      noteEntry(null);
      expect(html(h(Entered))).toContain("saved (the server answered), but its answer could not be read");
      // A refusal keeps its problem in the header: the form that showed it does not outlive the read.
      const refused = (extra: Record<string, unknown>) =>
        ({ type: "urn:bronzeward:problem:conflict", title: "conflict", detail: "SYNTH detail", status: 409, instance: "req_synth", ...extra }) as Problem;
      noteEntry({ refused: refused({}) });
      const normal = html(h(Entered));
      expect(normal).toContain(NORMAL_START.replaceAll("'", "&#x27;"));
      expect(normal).toContain("The server says: SYNTH detail.");
      expect(normal).toContain("Request: req_synth");
      expect(outside(normal)).not.toContain("req_synth");
      noteEntry({ refused: refused({ epoch: "ep_other" }) });
      const other = html(h(Entered));
      expect(other).toContain("An entry is already recorded on this server, under another request.");
      expect(outside(other)).not.toContain("ep_other");
      expect(outside(other)).not.toContain("req_synth");
      expect(other).not.toContain("started normally");
    } finally {
      noteEntry(undefined);
    }
    expect(html(h(Entered))).toBe("");
  });

  test("a start that takes no entry names the operator's order: stop every instance, then restore (the runbook's step 1)", () => {
    expect(NORMAL_START).toMatch(/Stop every instance, restore the backups, and start one for recovery\.$/);
  });

  test("the entry's times must exist on the calendar: an impossible date is refused, never rolled over", () => {
    expect(stamp("2026-11-01T08:30:00Z")).toBe("2026-11-01T08:30:00.000Z");
    expect(stamp("2026-11-01T09:30+01:00")).toBe("2026-11-01T08:30:00.000Z");
    expect(stamp("2028-02-29T00:00:00Z")).toBe("2028-02-29T00:00:00.000Z");
    // Years 0 to 99 are not shifted to 1900 to 1999, and the century rule holds.
    expect(stamp("0000-02-29T08:30:00Z")).toBe("0000-02-29T08:30:00.000Z");
    expect(stamp("2000-02-29T08:30:00Z")).toBe("2000-02-29T08:30:00.000Z");
    expect(stamp("2100-02-29T08:30:00Z")).toBeUndefined();
    for (const bad of ["2026-02-30T08:30:00Z", "2026-02-29T08:30:00Z", "2026-04-31T08:30:00Z", "2026-13-01T08:30:00Z", "2026-00-10T08:30:00Z", "2026-11-00T08:30:00Z", "2026-11-01T24:00:00Z", "2026-11-01T08:60:00Z", "2026-11-01T08:30:60Z", "2026-11-01T08:30:00+24:00", "2026-11-01T08:30:00", "yesterday"]) {
      expect(stamp(bad), bad).toBeUndefined();
    }
  });

  test("the revocation states its limits, and stays off without admin or a named target", () => {
    for (const roles of [["viewer", "author"], ADMIN] as Role[][]) {
      const form = shell(roles, h(Revocation));
      for (const limit of REVOCATION_LIMITS) expect(form).toContain(limit);
      expect(form).toMatch(/<button type="submit" class="outline" disabled="">Revoke identity<\/button>/);
    }
    expect(shell(["viewer", "author", "publisher", "warden"], h(Revocation))).toContain("Needs admin");
    // This shell has read no server revision, so no choice is offered (revocation-choice.test.ts has it).
    expect(shell(ADMIN, h(Revocation))).toContain("Name the issuer and subject, and give a reason");
    expect(shell(ADMIN, h(Revocation))).not.toContain("type the identity back");
  });

  // One press confirms a permanent act, so the line that names its target is the only check. A target is confirmed only
  // when every character of it is printable ASCII and neither edge is a space (an allow list, so an invisible or
  // non-ASCII character cannot reach a confirmation by construction), and the line names it exactly as entered.
  describe("the revocation's confirmation line", () => {
    const reason = (field: string) => `The ${field} holds a character that cannot be confirmed here. Only plain letters, digits and signs are accepted, with no space at the start or end.`;
    const chosen: Choice = { id: "idn_BWSYNTH", kind: "human", option: "Ada, subject sub-1 at https://idp.example", line: ["the person with subject sub-1 at https://idp.example, shown as \"", { name: "Ada" }, "\""] };
    const text = (line: Line | undefined) => line?.map((p) => (typeof p === "string" ? p : p.name)).join("");
    test("a chosen identity is named as its entry reads, with the act's permanence, and its identifier is sent", () => {
      const c = revocationConfirmation(chosen, "", "", " left ", true);
      expect(text(c.line)).toBe("Revokes the person with subject sub-1 at https://idp.example, shown as \"Ada\". A revocation is permanent.");
      expect(c.target).toEqual({ identity: "idn_BWSYNTH", reason: "left" });
    });
    test("an issuer and a subject are both named, each as entered", () => {
      const c = revocationConfirmation(undefined, "https://idp.example", "sub-1", " left ");
      expect(text(c.line)).toBe("Revokes the subject sub-1 of the issuer https://idp.example. A revocation is permanent.");
      expect(c.target).toEqual({ iss: "https://idp.example", sub: "sub-1", reason: "left" });
    });
    test("the accepted shapes: plain, a space inside, a single quote, a backslash and x09 as text", () => {
      for (const v of ["alice", "alice smith", "alice  smith", "o'brien", "a\\x09b", "a~!#%^&*()+={}[]|;:,.<>?/\\\"-_@$`"]) {
        expect(revocationConfirmation(undefined, "https://idp.example", v, "left").target, v).toEqual({ iss: "https://idp.example", sub: v, reason: "left" });
      }
    });
    test("an entry whose subject or service name cannot be confirmed is offered off, and so is a revoked one", () => {
      const row = (id: string, more: Partial<Record<"subject" | "service", string>> & { revoked?: boolean }) =>
        ({ id, kind: more.service === undefined ? "human" : "service", issuer: more.service === undefined ? "https://idp.example" : null, subject: more.subject ?? null, display: null, service: more.service ?? null, responsible: null, revoked: more.revoked ?? false }) as const;
      expect(identityChoices([row("a", { subject: "ok" }), row("b", { subject: " edge" }), row("c", { service: "c\u200bi" }), row("d", { service: "ci", revoked: true }), row("e", { service: 'c"i' })], null).map((c) => [c.id, c.off]).sort())
        .toEqual([["a", undefined], ["b", "revoke on the command line"], ["c", "revoke on the command line"], ["d", "already revoked"], ["e", "revoke on the command line"]]);
    });
    test("anything but printable ASCII with no space at either edge keeps the press off with a reason that names the field", () => {
      const refused = [
        "ali\u034fce", "ali\u115fce", "ali\u3164ce", "ali\ufe0fce", "ali\u180bce", "ali\u{e0041}ce", "ali\u2800ce", // invisible, beyond Cf
        "ali\u00a0ce", "ali\tce", "ali\u200bce", "\u0430lice", "ali\u202ece", "ali\u2028ce", "ali\u00e9ce", "ali\nce", "ali\x7fce", // look-alike, control, non-ASCII
        " alice", "alice ", "\u00a0alice", "alice\u00a0", "\talice", "alice\t", "\ufeffalice", "alice\u200b", // an edge
      ];
      for (const v of refused) {
        for (const [args, field] of [[["https://idp.example", v], "subject"], [[v, "sub-1"], "issuer"]] as [[string, string], string][]) {
          const c = revocationConfirmation(undefined, args[0], args[1], "left");
          expect([JSON.stringify(args), c.target, c.line, c.why]).toEqual([JSON.stringify(args), undefined, undefined, reason(field)]);
        }
      }
    });
    test("the line keeps the spaces of the target, so two targets that differ in spaces read differently", () => {
      const line = (v: string) => renderToStaticMarkup(h(ConfirmationLine, { line: revocationConfirmation(undefined, "https://idp.example", v, "left").line! }));
      expect(line("alice  smith")).toContain("alice  smith");
      expect(line("alice  smith")).toContain('class="exact"');
      expect(line("alice  smith")).not.toBe(line("alice smith"));
      expect(readFileSync(new URL("./app.css", import.meta.url), "utf8")).toMatch(/\.exact\s*\{[^}]*white-space:\s*pre-wrap/);
    });
    test("the press stays off while the identity, the pair or the reason is missing or both forms are filled", () => {
      for (const args of [[undefined, "", "", "left"], [chosen, "", "", "  "], [chosen, "https://i", "", "left"], [undefined, "https://i", "", "left"], [chosen, "", "s", "left"]] as [Choice | undefined, string, string, string][]) {
        const c = revocationConfirmation(args[0], args[1], args[2], args[3], true);
        expect(c.why, args.slice(1).join("|")).toBe("Choose the identity, or name the issuer and subject, and give a reason.");
        expect(c.target).toBeUndefined();
      }
    });
  });
});
