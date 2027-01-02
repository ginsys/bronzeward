// The AUTH cases' spec files in two halves of about equal run time, so that CI runs one browser's
// cases on two runners (ginsys/bronzeward#1843). BW_SHARD=1 or 2 picks a half; without it and
// without BW_SPECS, both halves' files run. two-releases.e2e.ts is in neither: it runs only when BW_SPECS names it (auth.conf.ts).
// A new file of e2e/auth/ goes into one of the halves: auth-shards.test.ts fails until it does.
// driver-controls.e2e.ts is in neither list: both halves run it first (authSpecs), the one file that
// one browser runs twice.
export const halves: Readonly<Record<string, readonly string[]>> = {
  "1": [
    "approval",
    "changes",
    "drafts",
    "drift",
    "grants",
    "proposals",
    "provider",
    "publish",
    "recovery-scopes",
    "recovery",
    "shell",
    "steady",
    "tabs",
    "talosconfig",
  ],
  "2": [
    "a11y-import",
    "apply",
    "approvals",
    "configuration",
    "fixture",
    "imports",
    "inventory",
    "onboard",
    "operation",
    "plan",
    "protected",
    "recovery-accounting",
    "recovery-operation",
    "rules",
    "shared",
    "writes",
  ],
};

// named is BW_SPECS and wins; shard is BW_SHARD. Unless BW_SPECS names the files, the harness's own
// commands come first, in each half too, so that a change to them that did not take (Safari,
// ginsys/bronzeward#892) fails the run on its own name before the cases that use it.
export function authSpecs(named: string | undefined, shard: string | undefined): string[] {
  if (named) return named.split(",").map((s) => `./auth/${s}.e2e.ts`);
  if (!shard) return ["./driver-controls.e2e.ts", "./auth/*.e2e.ts"];
  const half = halves[shard];
  if (!half) throw new Error(`BW_SHARD=${shard}: expected 1 or 2`);
  return ["./driver-controls.e2e.ts", ...half.map((s) => `./auth/${s}.e2e.ts`)];
}
