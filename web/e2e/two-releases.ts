// What a browser run of two releases checks about itself (ginsys/bronzeward#1598): which builds it
// was told to test, and that its log shows every case passing. Run as
// `node e2e/two-releases.ts <console.log> <console version> <server version>`
// (scripts/ci/previous-release-web.sh).
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

export const CASES = 3;

export function expectedVersions(env: Record<string, string | undefined>): { client: string; server: string } {
  const client = env["BW_EXPECT_CLIENT_VERSION"];
  const server = env["BW_EXPECT_SERVER_VERSION"];
  if (!client || !server) throw new Error("two-releases needs BW_EXPECT_CLIENT_VERSION and BW_EXPECT_SERVER_VERSION");
  return { client, server };
}

// The line the spec writes once it has read both versions from the page.
export const versionsLine = (client: string, server: string) => `two releases: console ${client}, server ${server}`;

// Why the spec reporter's log does not show the run that was asked for, or [] when it does.
export function logProblems(log: string, client: string, server: string): string[] {
  const lines = log.replace(/\x1b\[[0-9;]*m/g, "").split("\n").map((l) => l.replace(/^\[[^\]]*\] ?/, "").trim());
  const problems: string[] = [];
  const count = (word: string) => lines.map((l) => new RegExp(`^(\\d+) ${word}\\b`).exec(l)?.[1]).filter((n) => n !== undefined).map(Number);
  const passing = count("passing");
  if (passing.length !== 1 || passing[0] !== CASES) problems.push(`want one "${CASES} passing", found ${passing.length === 0 ? "none" : passing.join(", ")}`);
  for (const word of ["failing", "skipped", "pending"]) if (count(word).length > 0) problems.push(`cases ${word}`);
  if (!lines.some((l) => l.endsWith(versionsLine(client, server)))) problems.push(`no line "${versionsLine(client, server)}"`);
  return problems;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [file, client, server] = process.argv.slice(2);
  if (!file || !client || !server) {
    console.error("usage: two-releases.ts <console.log> <console version> <server version>");
    process.exit(2);
  }
  const problems = logProblems(readFileSync(file, "utf8"), client, server);
  for (const p of problems) console.error(`two releases: ${p}`);
  if (problems.length > 0) process.exit(1);
  console.log(`${versionsLine(client, server)}: ${CASES} passing`);
}
