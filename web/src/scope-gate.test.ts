// A control is judged on the cluster of its object (ginsys/bronzeward#1404, console pages §3): a person who holds
// `author` on cluster A only sees A's controls enabled and B's disabled with the role that may, and an act that needs
// the role on the whole installation disabled.

import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import { Action, type Role, type Scope, ShellContext, shellRoles } from "./shell.tsx";

const A = "cl_aaaaaaaaaaaaaaaaaaaaaaaaaa";
const B = "cl_bbbbbbbbbbbbbbbbbbbbbbbbbb";

const authorOfA = { roles: ["viewer"], clusterRoles: [{ cluster: A, roles: ["viewer", "author"] }] } as Parameters<typeof shellRoles>[0];
const authorEverywhere = { roles: ["viewer", "author"], clusterRoles: [] } as Parameters<typeof shellRoles>[0];

// The button's state as a person sees it: its label, whether it is disabled, and the reason beside it.
const press = (id: Parameters<typeof shellRoles>[0], needs: Role[], scope: Scope) => {
  const out = renderToStaticMarkup(h(ShellContext, { value: { ...shellRoles(id), offline: false } }, h(Action, { label: "Save", needs, scope })));
  return { disabled: out.includes('disabled=""'), reason: /<span id="[^"]+"> (.+?)<\/span>/.exec(out)?.[1] };
};

describe("a control is judged on its object's cluster", () => {
  test("author on A: A enabled, B disabled with the role that may", () => {
    expect(press(authorOfA, ["author"], { cluster: A })).toEqual({ disabled: false, reason: undefined });
    expect(press(authorOfA, ["author"], { cluster: B })).toEqual({ disabled: true, reason: "Needs author" });
  });

  test("an act that needs the whole installation is disabled for a cluster role", () => {
    expect(press(authorOfA, ["author"], "installation")).toEqual({ disabled: true, reason: "Needs author" });
  });

  test("a control with no cluster yet is offered for a role held anywhere, as before", () => {
    expect(press(authorOfA, ["author"], "anywhere")).toEqual({ disabled: false, reason: undefined });
    expect(press(authorOfA, ["warden"], "anywhere")).toEqual({ disabled: true, reason: "Needs warden" });
  });

  test("control: a role held on the whole installation enables every scope, so the refusals above vary with the role", () => {
    for (const scope of [{ cluster: A }, { cluster: B }, "installation", "anywhere"] as Scope[]) {
      expect(press(authorEverywhere, ["author"], scope), JSON.stringify(scope)).toEqual({ disabled: false, reason: undefined });
    }
  });

  test("a cluster the identity does not list holds the installation-wide roles only", () => {
    expect(press(authorEverywhere, ["warden"], { cluster: B })).toEqual({ disabled: true, reason: "Needs warden" });
  });

  test("a role of another cluster does not carry: warden on B does not press on A", () => {
    const id = { roles: ["viewer"], clusterRoles: [{ cluster: A, roles: ["viewer", "author"] }, { cluster: B, roles: ["viewer", "warden"] }] } as Parameters<typeof shellRoles>[0];
    expect(press(id, ["warden"], { cluster: A })).toEqual({ disabled: true, reason: "Needs warden" });
    expect(press(id, ["warden"], { cluster: B })).toEqual({ disabled: false, reason: undefined });
  });

  test("a cluster not read yet (an empty identifier) is judged as anywhere, so a pending read disables nothing the server would allow", () => {
    expect(press(authorOfA, ["author"], { cluster: "" })).toEqual({ disabled: false, reason: undefined });
  });
});
