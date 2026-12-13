// What each rung of the role ladder is offered (persistence and API §10.3.4). The page is given the effective roles
// GET /identity answers: the granted role and every role below it. A control the roles do not allow is drawn disabled.

import { createElement as h, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import { DiscardDraft } from "./drafts.tsx";
import { RecordMachineAction, WritesProvider } from "./forms.tsx";
import { Handover } from "./handover.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { OnboardClusterAction } from "./onboard.tsx";
import { ExitRecovery } from "./recovery.tsx";
import { Changes, Imports } from "./resources.tsx";
import { ScopeDecision } from "./scope-decisions.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { ADD_MACHINE, CONNECT_A_CLUSTER } from "./words.ts";
import { Writes } from "./write.ts";

const AUTHOR: Role[] = ["viewer", "author"];
const PUBLISHER: Role[] = [...AUTHOR, "publisher"];
const WARDEN: Role[] = [...PUBLISHER, "warden"];
const ADMIN: Role[] = [...WARDEN, "admin"];

const noReads: Reads = { client: { read: () => new Promise(() => {}) }, settle: () => true, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null };
const page = (roles: Role[], n: ReactNode) =>
  renderToStaticMarkup(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles, offline: false } }, h(ReadsProvider, { value: noReads }, n))));
// Whether the button of this label is on. It must be drawn, so that a missing button is not read as a disabled one.
const on = (roles: Role[], label: string, n: ReactNode) => {
  const button = new RegExp(`<button[^>]*>${label}</button>`).exec(page(roles, n))?.[0];
  expect(button, label).toBeDefined();
  return !button!.includes('disabled=""');
};

const inventory: [string, () => ReactNode][] = [
  ["Start import", () => h(Imports, { query: "", go: () => {} })],
  [ADD_MACHINE, () => h(RecordMachineAction, { cluster: "" })],
  [CONNECT_A_CLUSTER, () => h(OnboardClusterAction)],
];

describe("imports and inventory need warden", () => {
  test.each(inventory)("%s is not offered to an author or a publisher, and is to a warden", (label, drawn) => {
    expect(on(AUTHOR, label, drawn())).toBe(false);
    expect(on(PUBLISHER, label, drawn())).toBe(false);
    expect(on(WARDEN, label, drawn())).toBe(true);
    expect(page(PUBLISHER, drawn())).toContain("Needs warden");
  });
});

// The page's gate for draft editing stays author: a publisher has it because GET /identity answers author with publisher.
describe("a publisher has the draft editing of the roles below it", () => {
  test.each<[string, () => ReactNode]>([
    ["Create draft", () => h(Changes)],
    ["Discard draft", () => h(DiscardDraft, { draft: { id: "drf_a", cluster: "cl_a", state: "open", entries: [] } as never, written: () => {}, seeChange: () => {} })],
  ])("%s", (label, drawn) => {
    expect(on(["viewer"], label, drawn())).toBe(false);
    expect(on(PUBLISHER, label, drawn())).toBe(true);
  });
});

describe("the recovery controls need admin", () => {
  test.each<[string, () => ReactNode]>([
    ["Exit recovery", () => h(ExitRecovery, { held: 0, recoveryMode: true, onChanged: () => {} })],
    ["Mark", () => h(ScopeDecision, { machine: "mch_a", state: "ready" })],
    ["Release", () => h(ScopeDecision, { machine: "mch_a", state: "ready" })],
  ])("%s is off for a warden and on for an admin", (label, drawn) => {
    expect(on(WARDEN, label, drawn())).toBe(false);
    expect(on(ADMIN, label, drawn())).toBe(true);
  });
});

describe("handover needs only warden", () => {
  const drawn = () => h(Handover, { draft: "drf_a", cluster: "", machines: ["mch_a"], etag: () => '"1"', seeChange: () => undefined, written: () => {} });

  test("a warden has it, and a publisher is told the one role it lacks", () => {
    expect(on(WARDEN, "Adopt these machines", drawn())).toBe(true);
    expect(on(PUBLISHER, "Adopt these machines", drawn())).toBe(false);
    expect(page(PUBLISHER, drawn())).toContain("Needs the warden role.");
  });
});
