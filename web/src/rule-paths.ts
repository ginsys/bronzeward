// The paths of the standing approval rule pages (operator experience §5.10).

import { viewOf } from "./list.tsx";

export const ruleListPath = (cluster: string) => `/clusters/${encodeURIComponent(cluster)}/rules`;
export const rulePath = (rule: string) => `/rules/${encodeURIComponent(rule)}`;

// The cluster of a rule list's path, /clusters/{id}/rules.
export function ruleListId(path: string): string | undefined {
  const m = /^\/clusters\/([^/]+)\/rules$/.exec(path);
  if (m === null) return undefined;
  try {
    const id = decodeURIComponent(m[1]!);
    return viewOf(id) === "clusters" && ruleListPath(id) === path ? id : undefined;
  } catch {
    return undefined;
  }
}
