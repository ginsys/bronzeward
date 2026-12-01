import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import type { Discovery } from "./onboard.ts";
import { MemberRow } from "./onboard.tsx";
import { rolesLine } from "./shell.tsx";

const BAD = `bad${"‮"}word`;
const LONG = "a".repeat(301);
const member = (over: Partial<Discovery["members"][number]>): Discovery["members"][number] => ({
  nodeId: "n1", hostname: "cp-1", address: "10.0.0.1", addressUncertain: false, addresses: [], role: "controlplane", smbiosUuid: "", platform: "metal", answered: true, ...over,
});
const cells = (m: Discovery["members"][number]) => [...renderToStaticMarkup(h("table", {}, h("tbody", {}, h(MemberRow, { m })))).matchAll(/<td>([^<]*)<\/td>/g)].map((c) => c[1]);

describe("the connect page's member table shows a server word only when it is safe text (ginsys/bronzeward#1055)", () => {
  test("a safe member reads as received", () => {
    expect(cells(member({}))).toEqual(["cp-1", "controlplane", "10.0.0.1", "metal", "yes"]);
  });

  test.each([["a bidirectional control", BAD], ["301 code points", LONG]])("a role, hostname or platform with %s is not shown; the address stays as received", (_what, word) => {
    expect(cells(member({ role: word as never, hostname: word, platform: word }))).toEqual(["(not shown)", "(not shown)", "10.0.0.1", "(not shown)", "yes"]);
  });
});

describe("the header's role list shows each role only when it is safe text", () => {
  test("safe roles read as received, none reads none", () => {
    expect(rolesLine(["viewer", "author", "publisher", "warden"])).toBe("Roles: viewer, author, publisher, warden");
    expect(rolesLine([])).toBe("Roles: none");
  });

  test.each([["a bidirectional control", BAD], ["301 code points", LONG]])("a role with %s is not shown, and the others keep their names", (_what, word) => {
    expect(rolesLine([word, "warden"])).toBe("Roles: (not shown), warden");
  });
});

describe("the connect page's member table asks for the address of a member that cannot be told apart (ginsys/bronzeward#1356)", () => {
  const row = (m: Discovery["members"][number]) => renderToStaticMarkup(h("table", {}, h("tbody", {}, h(MemberRow, { m, choose: () => {} }))));
  const undecided = member({ address: "10.0.0.7", addressUncertain: true, addresses: [{ address: "10.0.0.7", answered: true }, { address: "10.0.0.1", answered: false }] });

  test("a required select lists every address with its answer and preselects none", () => {
    const html = row(undecided);
    expect(html).toContain("<select");
    expect(html).toContain("required");
    expect(html).toContain("Choose its address");
    expect(html).toContain("10.0.0.7 (answered as this member)");
    expect(html).toContain("10.0.0.1 (did not answer)");
    // Only the empty placeholder may stand selected: no address is chosen for the person.
    const selected = [...html.matchAll(/<option([^>]*)>/g)].filter((o) => o[1]!.includes("selected")).map((o) => /value="([^"]*)"/.exec(o[1]!)?.[1]);
    expect(selected.every((v) => v === "")).toBe(true);
    expect(html.match(/<option/g)).toHaveLength(3);
    // The suggestion is no cell of its own: the select is the whole address cell.
    expect(html).not.toMatch(/<td>10\.0\.0\.7<\/td>/);
  });

  test("a member that is told apart shows its address as before", () => {
    expect(row(member({ address: "10.0.0.1" }))).toContain("<td>10.0.0.1</td>");
    expect(row(member({ address: "10.0.0.1" }))).not.toContain("<select");
  });
});
