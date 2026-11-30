// The paths of the standing approval rule pages (operator experience §5.10).

import { viewOf } from "./list.tsx";

export const ruleListPath = (cluster: string) => `/clusters/${encodeURIComponent(cluster)}/rules`;
export const rulePath = (rule: string) => `/rules/${encodeURIComponent(rule)}`;

export const ruleNewPath = (cluster: string) => `${ruleListPath(cluster)}/new`;

// The cluster a path names, where the path is the one `of` builds for it.
function clusterOf(path: string, of: (cluster: string) => string): string | undefined {
  const m = /^\/clusters\/([^/]+)\/rules(?:\/new)?$/.exec(path);
  if (m === null) return undefined;
  try {
    const id = decodeURIComponent(m[1]!);
    return viewOf(id) === "clusters" && of(id) === path ? id : undefined;
  } catch {
    return undefined;
  }
}

// The cluster of a rule list's path, /clusters/{id}/rules, and of the form's, /clusters/{id}/rules/new.
export const ruleListId = (path: string): string | undefined => clusterOf(path, ruleListPath);
export const ruleNewId = (path: string): string | undefined => clusterOf(path, ruleNewPath);
