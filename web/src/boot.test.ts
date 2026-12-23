// public/boot.js against a stand-in page (client contracts §7 item 6.4): a file of the page that does not
// load reloads it after a delay, at most three times, then the page says so.
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { describe, expect, test } from "vitest";

const source = () => readFileSync(new URL("../public/boot.js", import.meta.url), "utf8");

class HTMLScriptElement {}
class HTMLLinkElement {}
class HTMLImageElement {}

interface Box {
  role?: string;
  textContent: string;
  setAttribute(name: string, value: string): void;
}

/** One load of the page; `storage` is the tab's, kept across reloads. */
function load(storage: Map<string, string> | null, parsed = true) {
  const listeners = new Map<string, (event: { target: unknown }) => void>();
  const delays: number[] = [];
  const shown: Box[] = [];
  const body = { prepend: (box: Box) => shown.push(box) };
  let reloads = 0;
  let ready: (() => void) | undefined;
  const document = {
    body: parsed ? body : null,
    createElement: (): Box => ({
      textContent: "",
      setAttribute(name, value) {
        if (name === "role") this.role = value;
      },
    }),
    addEventListener: (_: string, listener: () => void) => {
      ready = listener;
    },
  };
  const store = () => {
    if (storage === null) throw new Error("storage is blocked");
    return storage;
  };
  runInNewContext(source(), {
    window: {
      addEventListener: (type: string, listener: (event: { target: unknown }) => void) => listeners.set(type, listener),
      removeEventListener: (type: string, listener: (event: { target: unknown }) => void) => {
        if (listeners.get(type) === listener) listeners.delete(type);
      },
    },
    document,
    sessionStorage: {
      getItem: (key: string) => store().get(key) ?? null,
      setItem: (key: string, value: string) => void store().set(key, value),
      removeItem: (key: string) => void store().delete(key),
    },
    location: { reload: () => void reloads++ },
    setTimeout: (run: () => void, ms: number) => {
      delays.push(ms);
      run();
    },
    HTMLScriptElement,
    HTMLLinkElement,
  });
  return {
    fail: (target: object = new HTMLScriptElement()) => listeners.get("error")?.({ target }),
    loaded: () => listeners.get("load")?.({ target: null }),
    parse: () => {
      document.body = body;
      ready?.();
    },
    delays,
    shown,
    reloads: () => reloads,
  };
}

describe("a page one of whose files does not load", () => {
  test.each([
    ["a script", new HTMLScriptElement()],
    ["a style sheet", new HTMLLinkElement()],
  ])("reloads once after a delay for %s, however many files fail", (_, target) => {
    const page = load(new Map());
    page.fail(target);
    page.fail(new HTMLScriptElement());
    page.loaded();
    expect(page.delays).toEqual([5000]);
    expect(page.reloads()).toBe(1);
    expect(page.shown).toEqual([]);
  });

  test("reloads three times, then shows an error", () => {
    const tab = new Map<string, string>();
    for (let i = 0; i < 3; i++) {
      const page = load(tab);
      page.fail();
      page.loaded();
      expect(page.reloads()).toBe(1);
    }
    const last = load(tab);
    last.fail();
    expect(last.reloads()).toBe(0);
    expect(last.shown).toEqual([expect.objectContaining({ role: "alert", textContent: "Bronzeward did not load. Reload the page to try again." })]);
  });

  test("starts the count again after a load that got every file", () => {
    const tab = new Map<string, string>();
    const first = load(tab);
    first.fail();
    load(tab).loaded();
    expect(tab.size).toBe(0);
  });

  test("stops watching once the page has its files", () => {
    const page = load(new Map());
    page.loaded();
    page.fail();
    expect(page.reloads()).toBe(0);
    expect(page.shown).toEqual([]);
  });

  test("leaves a word on the page for when this script is the file that does not load", () => {
    const html = readFileSync(new URL("../index.html", import.meta.url), "utf8");
    expect(html).toContain('<div id="root"><p>Loading Bronzeward. If this stays, reload the page.</p></div>');
  });

  test("does nothing for a file that is no part of the application", () => {
    const page = load(new Map());
    page.fail(new HTMLImageElement());
    expect(page.reloads()).toBe(0);
    expect(page.shown).toEqual([]);
  });

  test("does not reload where the reloads cannot be counted", () => {
    const page = load(null);
    page.fail();
    page.loaded();
    expect(page.reloads()).toBe(0);
    expect(page.shown).toHaveLength(1);
  });

  test("shows the error once the body is there", () => {
    const page = load(null, false);
    page.fail(new HTMLLinkElement());
    expect(page.shown).toEqual([]);
    page.parse();
    expect(page.shown).toHaveLength(1);
  });

  test("is watched from before the application's own files", () => {
    const html = readFileSync(new URL("../index.html", import.meta.url), "utf8");
    const boot = html.indexOf('<script src="/boot.js"></script>');
    expect(boot).toBeGreaterThan(-1);
    expect(boot).toBeLessThan(html.indexOf('src="/src/main.tsx"'));
  });
});
