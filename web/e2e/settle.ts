// Shared by the specs that wait for the status a page settles on: after a sign-in through the synthetic
// provider and its first API read (tls.e2e.ts, packaged.e2e.ts), or after a load of the signed-out page
// (signed-out.e2e.ts, styling.e2e.ts, auth/provider.e2e.ts).
import { browser } from "@wdio/globals";

// Waits until the page is on `path` with a shown status past "Loading", and returns that status. Read in
// one step in the page: a status text gone between two WebDriver calls would hold the second for its whole
// implicit wait. The read makes no node handle: the page draws "Loading" and then a new status node, and
// a find that meets that swap fails in Safari with a stale element, which an assertion on the find does
// not recover from (ginsys/bronzeward#1280).
// A status hidden by display, visibility or opacity reads as none, and so does every status in a browser
// without checkVisibility, so the wait never passes on one. Each option is given in both its spellings,
// as a browser ignores a name it does not know.
export async function settled(path: string): Promise<string> {
  let shown = "";
  await browser.waitUntil(async () => {
    const [at, status] = await browser.execute(() => {
      const e = document.querySelector<HTMLElement>('[data-testid="status"]');
      const visible = typeof e?.checkVisibility === "function" &&
        e.checkVisibility({ visibilityProperty: true, checkVisibilityCSS: true, opacityProperty: true, checkOpacity: true });
      return [location.pathname + location.search, visible ? (e?.textContent ?? "") : ""];
    });
    shown = status;
    return at === path && status !== "" && !status.startsWith("Loading");
  }, { timeout: 20_000, timeoutMsg: `the page did not settle on ${path}` });
  return shown;
}
