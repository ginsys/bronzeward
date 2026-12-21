import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import type { components } from "./api/v1";
import { choices, fragmentOffers, profileOffers, revisionOf } from "./composition.tsx";
import { change, EntryName, inUse, isChange, isSource, keyOf } from "./drafts.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { DraftChanges } from "./publish.tsx";

type Source = components["schemas"]["SourceEntry"];
type Adoption = components["schemas"]["AdoptionEntry"];

// A draft holds a cluster entry and a shared (library) entry of one name in two slots. The console
// writes the cluster's slot alone, so the shared entry never stands for it.
const shared: Source = { kind: "fragment", name: "ntp", scope: "library", head: "frg_2", base: 2, adoptionBase: null, revision: "frv_shared", number: 2 };
const own: Source = { kind: "fragment", name: "ntp", head: "frg_1", base: 1, revision: "frv_own", number: 1 };
const draft = (...entries: Source[]) => ({ cluster: "cl_1", entries });
// EntryName reads a machine's name through the page's reads; these answer nothing.
const reads: Reads = { client: { read: () => new Promise(() => {}) }, settle: () => true, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null };
const named = (e: Source | Adoption) => renderToStaticMarkup(h(ReadsProvider, { value: reads }, h(EntryName, { e })));
const adopted: Adoption = { kind: "adoption", of: "fragment", name: "ntp", head: "frg_2", base: null, revision: "frv_adopted" };
const dropped: Adoption = { kind: "adoption", of: "profile", name: "ntp", head: "prf_2", base: 4, revision: null };

describe("shared draft entries", () => {
  test("the two slots of one name have their own keys, and the shared one says what it is", () => {
    expect(keyOf(shared)).not.toBe(keyOf(own));
    expect(named(shared)).toContain("shared library");
    expect(named(own)).not.toContain("shared library");
  });

  test("a shared entry takes no name in the cluster's slot", () => {
    expect(inUse(draft(shared), "ntp")).toBe(false);
    expect(inUse(draft(shared, own), "ntp")).toBe(true);
  });

  // An adoption entry has no scope member: it must not read as the cluster's own entry, which the page edits.
  test("an adoption entry and removal are shared, with their own keys and words", () => {
    expect([isSource(adopted), isChange(adopted), isSource(dropped), isChange(dropped)]).toEqual([false, true, false, true]);
    expect(new Set([keyOf(adopted), keyOf(dropped), keyOf(own), keyOf(shared), keyOf({ ...own, kind: "profile" })]).size).toBe(5);
    expect(named(adopted)).toContain("fragment ntp (shared library)");
    expect(named(dropped)).toContain("profile ntp (shared library)");
    expect(change(adopted)).toBe("this cluster adopts it (base adoption none)");
    expect(change(dropped)).toBe("this cluster stops following it (base adoption 4)");
    expect(inUse(draft(adopted as never), "ntp")).toBe(false);
    expect(profileOffers(draft(dropped as never), [])).toEqual([]);
  });

  test("a refused publication's changes name an adoption entry and removal", () => {
    const d = { id: "drf_1", cluster: "cl_1", title: "t", state: "open", revision: 3, entries: [adopted, dropped] };
    const said = renderToStaticMarkup(h(ReadsProvider, { value: reads }, h(DraftChanges, { d, revision: 3 }))).replace(/<[^>]*>/g, "");
    expect(said).toContain("fragment ntp (shared library) (adopts)");
    expect(said).toContain("profile ntp (shared library) (stops following)");
  });

});

// ginsys/bronzeward#1355: the pickers offer a shared name once this cluster follows it, as `profile set` resolves a
// name (operator experience §5.4): the draft's own entry, its adoption or shared edit, the cluster's own head, the
// revision the cluster adopted.
describe("the pickers and a shared name", () => {
  const head = { id: "frg_1", cluster: "cl_1", scope: "cluster", name: "ntp", layer: "cluster", revision: "frv_head", revisionNumber: 1, contract: null, headRevision: 1, createdAt: "2026-11-02T00:00:00Z" };
  const library ={ ...head, id: "frg_2", cluster: null, scope: "library", name: "dns", layer: "global", revision: "frv_newest" };
  const other = { ...library, id: "frg_3", name: "motd" };
  const follows = new Map([["dns", "frv_followed"]]);
  const adopting: Adoption = { ...adopted, name: "dns" };
  const dropping: Adoption = { ...adopted, name: "dns", revision: null };

  test("an adopted name is offered at the followed revision and in that revision's layer; one not adopted is not", () => {
    expect(choices(draft(), [library, other], follows)).toEqual([{ name: "dns", revision: "frv_followed", from: "base" }]);
    expect(fragmentOffers(draft(), [library, other], { frv_followed: "site" }, follows)).toMatchObject({ site: ["dns"], global: [] });
    expect(profileOffers(draft(), [{ ...library, name: "edge" } as never], new Map([["edge", "prv_1"]]))).toEqual(["edge"]);
    expect(choices(draft(), [library, other])).toEqual([]);
  });

  test("an adoption this draft makes is offered, and one it removes is not", () => {
    expect(choices(draft(adopting as never), [library])).toEqual([{ name: "dns", revision: "frv_adopted", from: "draft" }]);
    expect(choices(draft(dropping as never), [library], follows)).toEqual([]);
    expect(profileOffers(draft({ ...adopting, of: "profile" } as never), [])).toEqual(["dns"]);
  });

  // A publication composes a name from the cluster's own revision before a shared one (pipeline.go readStates), while
  // `profile set` pins the draft's shared edit first.
  test("an assignment's name is the cluster's head over the draft's shared edit, a pin is the shared edit", () => {
    const layers = { frv_shared: "site" };
    expect(fragmentOffers(draft(shared), [head], layers)).toMatchObject({ cluster: ["ntp"], site: [] });
    expect(revisionOf(draft(shared), [], [head], "fragment", "ntp")).toBe("frv_head");
    expect(choices(draft(shared), [head]).map((c) => c.revision)).toEqual(["frv_shared"]);
    expect(revisionOf(draft(shared), [], [], "fragment", "ntp")).toBe("frv_shared");
  });

  test("the draft's shared edit comes before the cluster's head, and the cluster's head before an adopted revision", () => {
    expect(choices(draft(shared), [head, library]).map((c) => c.revision)).toEqual(["frv_shared"]);
    expect(choices(draft(), [head], new Map([["ntp", "frv_followed"]])).map((c) => c.revision)).toEqual(["frv_head"]);
    expect(choices(draft(own, shared), [head]).map((c) => c.revision)).toEqual(["frv_own"]);
  });

  test("a cluster entry the draft removes leaves the adopted revision of the name", () => {
    const removed: Source = { ...own, revision: null, number: null };
    expect(choices(draft(removed), [head], new Map([["ntp", "frv_followed"]])).map((c) => c.revision)).toEqual(["frv_followed"]);
    expect(choices(draft(removed), [head])).toEqual([]);
  });

  test("a composition reads the revision the name resolves to", () => {
    expect(revisionOf(draft(), [], [library], "fragment", "dns", { fragment: follows, profile: new Map() })).toBe("frv_followed");
    expect(revisionOf(draft(), [], [library], "fragment", "dns")).toBeUndefined();
  });
});
