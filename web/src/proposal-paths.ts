// The path of the page "Settings your machines share" (operator experience §5.11), which a cluster's page links.

import { viewOf } from "./list.tsx";

export const proposalsPath = (cluster: string) => `/clusters/${encodeURIComponent(cluster)}/proposals`;

// The cluster of a proposals page's path, /clusters/{id}/proposals, where the path is the one `proposalsPath` builds for it.
export function proposalsId(path: string): string | undefined {
  const m = /^\/clusters\/([^/]+)\/proposals$/.exec(path);
  if (m === null) return undefined;
  try {
    const id = decodeURIComponent(m[1]!);
    return viewOf(id) === "clusters" && proposalsPath(id) === path ? id : undefined;
  } catch {
    return undefined;
  }
}
