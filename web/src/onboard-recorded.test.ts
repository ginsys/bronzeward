// @vitest-environment happy-dom
// The second screen of Connect a cluster for a cluster that is already recorded (ginsys/bronzeward#1302): it says so
// before the press, names the recorded cluster with its link, and says what the press does to it. The screen reads
// the cluster list and writes nothing. Every value is synthetic.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { Plan } from "./onboard.ts";
import { ConfirmScreen } from "./onboard.tsx";
import { ShellContext } from "./shell.tsx";
import { CONNECT_THIS_CLUSTER } from "./words.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// One synthetic cluster ID of 32 bytes in the two spellings: the standard one, which the server stores and lists, and
// the URL-safe one, which a node of an older Talos reports and a discovery answers as it is.
const STANDARD = `${"+/v7".repeat(10)}+/s=`;
const URL_SAFE = `${"-_v7".repeat(10)}-_s=`;
const OTHER = `${"AAAA".repeat(10)}AAA=`;
const CL = "cl_k2pq3rstuvwxyz234567abcdef";

const cluster = (id: string, name: string, talosClusterId: string) => ({ id, name, endpoint: "https://10.0.0.9:6443", contract: "v1.11", talosClusterId });
const RECORDED = cluster(CL, "office-recorded", STANDARD);
const UNRELATED = cluster("cl_k2pq3rstuvwxyz234567abcdeg", "lab", OTHER);

const plan = (clusterId: string) =>
  ({
    found: { clusterId, version: "v1.11.0", contract: "v1.11", members: [{ nodeId: "n1", hostname: "cp1", role: "controlplane", address: "10.0.0.1", addressUncertain: false, addresses: [], platform: "metal", answered: true }], endpoint: "10.0.0.1:50000", complete: true },
    chosen: {}, endpoint: "10.0.0.1:50000", name: "typed-name", kube: "https://10.0.0.1:6443",
  }) as unknown as Plan;

const IS_RECORDED =
  "This cluster is already recorded in Bronzeward: office-recorded. The name typed-name does not replace the recorded one: the cluster keeps its recorded name and Kubernetes endpoint. The endpoint below changes nothing, but the press still needs a valid one.";
const PRESS_RECORDED =
  "Pressing the button supplies the cluster's first key again, replacing any key stored before, records each member not yet recorded that answered and reported a platform, and imports each machine into one draft; an import already in that open draft is not made again.";
const IS_NEW = "The cluster will be named typed-name in Bronzeward.";
const PRESS_NEW = "Pressing the button records the cluster and each member that answered and reported a platform, supplies the cluster's first key, and imports each machine into one draft.";

describe("the second screen of Connect a cluster and a cluster already recorded", () => {
  let box: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  // `answers` maps a path to its read's result; undefined is a read that never answers.
  const show = async (clusterId: string, answers: (path: string) => unknown) => {
    const calls: string[] = [];
    const reads = {
      client: {
        read: async (path: string) => {
          calls.push(path);
          return answers(path) ?? new Promise(() => {});
        },
      },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), false),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {},
      failure: () => null,
    } as unknown as Reads;
    await act(async () =>
      root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, h(ConfirmScreen, { p: plan(clusterId), busy: false, onSubmit: () => {} }))))),
    );
    await act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    return calls;
  };
  const ok = (data: unknown) => ({ kind: "ok", data, etag: undefined });
  const listing = (...items: ReturnType<typeof cluster>[]) => (path: string) =>
    path === "/clusters" ? ok({ items }) : path === `/clusters/${CL}` ? ok(RECORDED) : undefined;
  const said = () => [...box.querySelectorAll("p")].map((p) => p.textContent);
  const button = () => [...box.querySelectorAll("button")].find((b) => b.textContent === CONNECT_THIS_CLUSTER)!;

  const expectRecorded = () => {
    expect(said()).toContain(IS_RECORDED);
    expect(said()).toContain(PRESS_RECORDED);
    expect(said()).not.toContain(IS_NEW);
    expect(said()).not.toContain(PRESS_NEW);
    expect(box.querySelector(`a[href="/clusters/${CL}"]`)!.textContent).toBe("office-recorded");
    // The identifier is the link's target and title, never text.
    expect(box.textContent).not.toContain("cl_");
  };
  const expectNew = () => {
    expect(said()).toContain(IS_NEW);
    expect(said()).toContain(PRESS_NEW);
    expect(box.textContent).not.toContain("already recorded");
    expect(button().disabled).toBe(false);
  };

  test("a recorded cluster is said to be recorded, with its link, and the press is said to replace its key; the screen only reads", async () => {
    const calls = await show(STANDARD, listing(UNRELATED, RECORDED));
    expectRecorded();
    expect(box.querySelector('input[name="kube"]')).not.toBeNull();
    expect(button().disabled).toBe(false);
    expect(calls).toEqual(["/clusters"]);
  });

  test("the link is named from the list, so a failing read of the cluster itself takes nothing from it", async () => {
    await show(STANDARD, (path) => (path === "/clusters" ? ok({ items: [RECORDED] }) : { kind: "refused", status: 503, problem: null }));
    expectRecorded();
  });

  test("a recorded name that is not safe text is not shown: the link reads This cluster", async () => {
    await show(STANDARD, (path) => (path === "/clusters" ? ok({ items: [cluster(CL, "bad\u0007name", STANDARD)] }) : undefined));
    expect(box.querySelector(`a[href="/clusters/${CL}"]`)!.textContent).toBe("This cluster");
    expect(box.textContent).not.toContain("bad");
  });

  test("a cluster ID answered in the URL-safe spelling is the recorded cluster's", async () => {
    await show(URL_SAFE, listing(RECORDED));
    expectRecorded();
  });

  test("a recorded cluster on a later page of the list is found", async () => {
    await show(STANDARD, (path) =>
      path === "/clusters" ? ok({ items: [UNRELATED], next: "c2" }) : path === "/clusters?cursor=c2" ? ok({ items: [RECORDED] }) : listing()(path));
    expectRecorded();
  });

  test("a cluster that is not recorded leaves the screen as it is", async () => {
    const calls = await show(STANDARD, listing(UNRELATED));
    expectNew();
    expect(calls).toEqual(["/clusters"]);
  });

  test("while the list is being read the screen is as for a new cluster, and the press is open", async () => {
    await show(STANDARD, () => undefined);
    expectNew();
  });

  test("a list that cannot be read adds nothing, and the press is open", async () => {
    await show(STANDARD, () => ({ kind: "refused", status: 503, problem: null }));
    expectNew();
  });
});
