// What the editors' Save and Remove send for a shared (library) fragment or profile (operator experience §5.4,
// ginsys/bronzeward#1193): the scope member of the body, the scope query of a removal, and the key a new shared entry is
// found by once its Save named it. A leaf module: the panes of drafts.tsx and composition.tsx both use it.

/** The body member that makes a fragment or profile write the shared (library) entry; absent writes the cluster's own. */
export const scopeMember = (shared: boolean) => (shared ? ({ scope: "library" } as const) : {});

/** The query of a removal: the scope of a shared entry, and the published revision read where the removal names one. */
export const removalQuery = (shared: boolean, base?: string) => {
  const q = new URLSearchParams({ ...(shared && { scope: "library" }), ...(base !== undefined && { baseRevision: base }) }).toString();
  return q === "" ? "" : `?${q}`;
};

/** The body member that names the published revision the pane showed; absent where nothing is published. */
export const baseMember = (base: string | undefined) => (base === undefined ? {} : { baseRevision: base });

/** The body member that names the library revision the cluster's adoption held when the pane read it (persistence and API
 *  §3.1.1): a shared Save only, and absent where the cluster follows none. */
export const adoptedMember = (shared: boolean, adopted: string | undefined) => (shared && adopted !== undefined ? { adoptedRevision: adopted } : {});

/** The API revision that takes a shared fragment's `contract` (persistence and API §9.1): a server below it refuses the member, so a client sends it
 *  only where the revision served is not below, and the New fragment page is not offered below it (client contracts §8.3, item 1). */
export const CONTRACT_REVISION = 47;

/** The body member that names the Talos contract a new shared fragment is made for (persistence and API §3.1.1): a shared Save of a
 *  fragment the pane was opened to create, never a cluster's own entry. */
export const contractMember = (shared: boolean, contract: string | undefined, revision: number | undefined) =>
  shared && contract !== undefined && (revision === undefined || revision >= CONTRACT_REVISION) ? { contract } : {};

/** The name a new entry's Save claims: a shared entry has its own key, apart from the cluster's entry of the name. */
export const claimedName = (name: string, shared: boolean) => (shared ? `${name}:library` : name);
