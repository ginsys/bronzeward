// The addresses of a draft's pages (ginsys/bronzeward#1542, operator experience §5.4): the draft, each entry's editor, and the Change and
// Publish steps of the strip. Each has a path of its own, because the in-app leave guard compares paths only: an editor that shared the
// draft page's path would drop unsaved text without asking. A name is query text, never a path segment, whatever characters it holds.

import { viewOf } from "./list.tsx";

/** The editor an entry opens in: a name (a machine's identifier for an assignment), "" for a new fragment or profile. */
export interface Target { kind: "fragment" | "profile" | "assignment"; name: string; shared: boolean; contract?: string | undefined }

export type DraftPage = { is: "draft" } | { is: "change" } | { is: "publish" } | { is: "entry"; target: Target };

export const draftPath = (draft: string) => `/drafts/${encodeURIComponent(draft)}`;
export const changePath = (draft: string) => `${draftPath(draft)}/change`;
export const publishPath = (draft: string) => `${draftPath(draft)}/publish`;

/** The Talos contract an address carries: a shared fragment's only, as `draftRoute` reads it back; no other editor has one. */
const contractOf = (t: Target) => (t.kind === "fragment" && t.shared ? t.contract : undefined);

/** An entry's editor page; with no name it is a blank editor. A new shared fragment also names the Talos contract it is made for. */
export const editLink = (draft: string, t: Target) => {
  const contract = contractOf(t);
  const query = new URLSearchParams({ ...(t.name !== "" && { name: t.name }), ...(t.shared && { shared: "1" }), ...(contract !== undefined && { contract }) }).toString();
  return `${draftPath(draft)}/${t.kind}${query === "" ? "" : `?${query}`}`;
};

const KINDS = ["fragment", "profile", "assignment"];

/**
 * The identity a page of a draft mounts under, the one the leave guard compares too: the draft, the page, and for an editor its kind,
 * name and shared flag. A query that spells the same editor another way (`shared=0` for none) is the same page, never a remount.
 */
export const pageKey = (draft: string, page: DraftPage) =>
  page.is === "entry" ? `${draft}|entry|${page.target.kind}|${JSON.stringify([page.target.name, page.target.shared, contractOf(page.target) ?? null])}` : `${draft}|${page.is}`;

/**
 * Whether a move from one address to the other stays on the page shown. An editor's page is told apart by its name and its shared flag
 * as well as its path: another name remounts the editor and drops its text, so the leave guard has to ask for it too. Every other
 * address is one page by its path alone.
 */
export function samePage(a: URL, b: URL): boolean {
  if (a.pathname !== b.pathname) return false;
  // The page Configuration is another page for each place and machine: what is typed on a row goes with the move.
  const item = (u: URL) => JSON.stringify(u.searchParams.has("machine") ? [u.searchParams.get("machine")] : [null, u.searchParams.get("place") ?? "all"]);
  if (a.pathname.endsWith("/configuration") && item(a) !== item(b)) return false;
  const x = draftRoute(a.pathname, a.search)?.page;
  const y = draftRoute(b.pathname, b.search)?.page;
  if (x?.is !== "entry" || y?.is !== "entry") return true;
  return x.target.name === y.target.name && x.target.shared === y.target.shared && x.target.contract === y.target.contract;
}

/** The draft and page of an address, where the path is one this module builds for a draft; any other path is not a draft page. */
export function draftRoute(path: string, query: string): { draft: string; page: DraftPage } | undefined {
  const m = /^\/drafts\/([^/]+)(?:\/([a-z]+))?$/.exec(path);
  if (m === null) return undefined;
  let draft: string;
  try {
    draft = decodeURIComponent(m[1]!);
  } catch {
    return undefined;
  }
  if (viewOf(draft) !== "drafts" || !/^[A-Za-z0-9_-]+$/.test(draft) || draftPath(draft) !== `/drafts/${m[1]}`) return undefined;
  const sub = m[2];
  if (sub === undefined) return { draft, page: { is: "draft" } };
  if (sub === "change" || sub === "publish") return { draft, page: { is: sub } };
  if (!KINDS.includes(sub)) return undefined;
  const q = new URLSearchParams(query);
  // The contract names a new shared fragment's Talos version; no other editor has one (a cluster's own fragment takes its cluster's).
  const contract = sub === "fragment" && q.get("shared") === "1" ? (q.get("contract") ?? undefined) : undefined;
  return { draft, page: { is: "entry", target: { kind: sub as Target["kind"], name: q.get("name") ?? "", shared: q.get("shared") === "1", ...(contract !== undefined && { contract }) } } };
}
