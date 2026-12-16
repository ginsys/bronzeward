// The disposable deployment's provider: a real OpenBao (mise run dev-bao locally, a CI step in the
// browser-auth job), as internal/baotest gives the Go tests one. This run writes the fixture's
// policy files (fixtures/openbao/policies) under its own names, makes its own digest key and one
// child token per role, and deletes or revokes all of it at the end. The deployment reaches
// OpenBao through a proxy that can hold each KV write, so an ingestion holds its draft-update claim
// (AMB-02), as the CLI's case does (internal/clitest/fragment_test.go slowBao). Data is synthetic:
// dev-bao's root token and generated values only.

import { randomBytes } from "node:crypto";
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer, request, type Server, type ServerResponse } from "node:http";

export interface Bao {
  // The proxy's URL, the deployment's provider address.
  url: string;
  server: Server;
  // This run's digest key, the only one retire acts on.
  digest: string;
  // The deployment's provider block.
  block: string;
  // How long each KV write is held, in milliseconds.
  hold: number;
  // The protected import cases (ginsys/bronzeward#341): which requests the proxy answers 503 without
  // forwarding them, "kv" for the KV writes that create a generation (PROT-03) and "decrypt" for the
  // Transit decrypt of the staged envelope (PROT-05), and how long each such decrypt is held, in
  // milliseconds, so a case ends the serving process while a run waits for it (PROT-06).
  fail: "none" | "kv" | "decrypt";
  decryptHold: number;
  // Makes the digest key's current versions uncomputable (AMB-06).
  retire: () => Promise<void>;
  cleanup: () => Promise<void>;
}

const KEYS = ["bw-artifact", "bw-baseline", "bw-staging", "bw-digest"];
// The signer's is the first key's (persistence-api.md §3.4): without it the first-keys route answers 503.
const ROLES = ["ingestion", "compiler", "metadata", "executor", "signer"];

// mise run dev-bao's root token (mise.toml), which only a dev server accepts.
export const DEV_ROOT_TOKEN = "bw-dev-root-token";

// The OpenBao this run administers: only the instance's dev-bao, which mise run browser-auth names in
// BW_DEV_BAO_ADDR (scripts/dev/instance.sh, http://127.0.0.1:<port>), with its root token. Setup
// writes policies, keys and tokens there, and the proxy forwards ingestion writes there, so an
// inherited BW_TEST_BAO_ADDR or BW_TEST_BAO_TOKEN that names another provider refuses the run.
export function baoTarget(env: Record<string, string | undefined>): { addr: string; admin: string } {
  const raw = env["BW_DEV_BAO_ADDR"];
  if (raw === undefined || raw === "") throw new Error("BW_DEV_BAO_ADDR is unset: run the cases with mise run browser-auth, after mise run dev-bao");
  const addr = raw.replace(/\/$/, "");
  if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(addr)) throw new Error(`BW_DEV_BAO_ADDR ${addr} is not dev-bao's loopback address http://127.0.0.1:<port>: refused`);
  const inherited = env["BW_TEST_BAO_ADDR"];
  if (inherited !== undefined && inherited.replace(/\/$/, "") !== addr) throw new Error(`BW_TEST_BAO_ADDR names another OpenBao than the instance's dev-bao ${addr}: refused; unset it`);
  const token = env["BW_TEST_BAO_TOKEN"];
  if (token !== undefined && token !== DEV_ROOT_TOKEN) throw new Error("BW_TEST_BAO_TOKEN is not dev-bao's root token: refused; unset it");
  return { addr, admin: DEV_ROOT_TOKEN };
}

// The cleanup steps, last first. A step that fails stays, so a later cleanup tries it again
// (ginsys/bronzeward#517 H19); every failure is reported.
export async function undoSteps(undo: (() => Promise<unknown>)[], prefix: string): Promise<void> {
  const failed: string[] = [];
  const kept: (() => Promise<unknown>)[] = [];
  for (const u of undo.splice(0).reverse()) await u().catch((e: unknown) => (kept.unshift(u), failed.push(String(e))));
  undo.push(...kept);
  if (failed.length > 0) throw new Error(`OpenBao cleanup (records named ${prefix}*): ${failed.join("; ")}`);
}

// The teardown's OpenBao cleanup: the instance to keep, which stays while its cleanup failed so a
// later teardown tries its records again (H19), and the failure, undefined when there is none.
export async function cleanBao<B extends Pick<Bao, "cleanup">>(bao: B | undefined): Promise<{ kept: B | undefined; failed: unknown }> {
  const failed = await (bao?.cleanup() ?? Promise.resolve()).then(() => undefined, (e: unknown) => e ?? new Error("OpenBao cleanup failed"));
  return { kept: failed === undefined ? undefined : bao, failed };
}

// The teardown's error: the databases left behind and the OpenBao cleanup's failure, both when both
// failed, so neither hides the other (H19). Undefined when neither failed.
export function teardownFailure(lost: Error | undefined, bao: unknown): unknown {
  if (lost !== undefined && bao !== undefined) return new AggregateError([lost, bao], `${lost.message}; ${String(bao)}`);
  return lost ?? bao;
}

// The proxy's upstream failed: a 502, or once the headers were sent, a cut response (H20).
export function upstreamFailed(res: Pick<ServerResponse, "headersSent" | "destroy" | "writeHead">): void {
  if (res.headersSent) res.destroy();
  else res.writeHead(502).end();
}

export async function startBao(root: string, state: string, port: number): Promise<Bao> {
  const { addr, admin } = baoTarget(process.env);
  const prefix = `bwweb-${randomBytes(6).toString("hex")}-`;
  const undo: (() => Promise<unknown>)[] = [];
  const call = async (method: string, path: string, body?: unknown) => {
    const r = await fetch(addr + path, { method, headers: { "X-Vault-Token": admin }, body: body === undefined ? null : JSON.stringify(body), redirect: "manual" });
    return { status: r.status, body: await r.text() };
  };
  const must = async (method: string, path: string, body?: unknown) => {
    const r = await call(method, path, body).catch((e: unknown) => {
      throw new Error(`OpenBao at ${addr} did not answer ${method} ${path} (run mise run dev-bao): ${String(e)}`);
    });
    if (Math.floor(r.status / 100) !== 2) throw new Error(`${method} ${path}: status ${r.status}: ${r.body}`);
    return r.body;
  };
  const undoAll = () => undoSteps(undo, prefix);

  const make = async (): Promise<Bao> => {
    const mount = async (path: string, type: string, options?: Record<string, string>) => {
      if ((await call("GET", `/v1/sys/mounts/${path}`)).status === 200) return;
      await must("POST", `/v1/sys/mounts/${path}`, { type, options });
    };
    await mount("secret", "kv", { version: "2" });
    await mount("transit", "transit");
    for (const k of KEYS) if ((await call("GET", `/v1/transit/keys/${k}`)).status === 404) await must("POST", `/v1/transit/keys/${k}`, {});
    const digest = `${prefix}digest`;
    await must("POST", `/v1/transit/keys/${digest}`, {});
    undo.push(async () => {
      await must("POST", `/v1/transit/keys/${digest}/config`, { deletion_allowed: true });
      return must("DELETE", `/v1/transit/keys/${digest}`);
    });
    const policy = async (name: string, hcl: string) => {
      await must("PUT", `/v1/sys/policies/acl/${prefix}${name}`, { policy: hcl });
      undo.push(() => must("DELETE", `/v1/sys/policies/acl/${prefix}${name}`));
    };
    const dir = `${root}fixtures/openbao/policies`;
    for (const f of readdirSync(dir).filter((f) => f.endsWith(".hcl"))) await policy(f.slice(0, -4), readFileSync(`${dir}/${f}`, "utf8"));
    await policy("digest", `path "transit/hmac/${digest}" {\n  capabilities = ["update"]\n}\n`);
    const lines = ["provider:", `  address: http://127.0.0.1:${port}`, '  namespace: ""', `  keys: {baseline: bw-baseline, staging: bw-staging, digest: ${digest}, artifact: bw-artifact}`];
    for (const role of ROLES) {
      const policies = [`${prefix}bw-${role}`, ...(role === "ingestion" ? [`${prefix}digest`] : [])];
      const out = JSON.parse(await must("POST", "/v1/auth/token/create", { policies, no_default_policy: true, ttl: "2h" })) as { auth: { client_token: string } };
      const token = out.auth.client_token;
      undo.push(() => must("POST", "/v1/auth/token/revoke", { token }));
      const file = `${state}/bao-${role}.token`;
      writeFileSync(file, `${token}\n`, { mode: 0o600 });
      lines.push(`  ${role}TokenFile: ${file}`);
    }
    const target = new URL(addr);
    const bao: Bao = {
      url: `http://127.0.0.1:${port}`,
      digest,
      block: lines.join("\n"),
      hold: 0,
      fail: "none",
      decryptHold: 0,
      server: createServer((req, res) => {
        const path = req.url ?? "";
        const kvWrite = req.method !== "GET" && path.startsWith("/v1/secret/data/");
        const decrypt = path.startsWith("/v1/transit/decrypt/");
        if ((bao.fail === "kv" && kvWrite) || (bao.fail === "decrypt" && decrypt)) {
          req.resume();
          return void res.writeHead(503, { "Content-Type": "application/json" }).end('{"errors":["a synthetic fault"]}');
        }
        const held = kvWrite ? bao.hold : decrypt ? bao.decryptHold : 0;
        setTimeout(() => {
          const up = request({ host: target.hostname, port: target.port, path: req.url, method: req.method, headers: req.headers }, (r) => {
            res.writeHead(r.statusCode ?? 502, r.headers);
            r.pipe(res);
          });
          up.on("error", () => upstreamFailed(res));
          req.pipe(up);
        }, held);
      }),
      // A rotation, then a minimum encryption version at the new one: Transit computes no HMAC below
      // it, so a key's record made under the earlier version can no longer be compared.
      retire: async () => {
        await must("POST", `/v1/transit/keys/${digest}/rotate`, {});
        const latest = /"latest_version":(\d+)/.exec(await must("GET", `/v1/transit/keys/${digest}`))?.[1];
        if (latest === undefined) throw new Error("the digest key shows no latest version");
        await must("POST", `/v1/transit/keys/${digest}/config`, { min_encryption_version: Number(latest) });
      },
      cleanup: undoAll,
    };
    await new Promise<void>((resolve, reject) => {
      bao.server.once("error", reject);
      bao.server.listen(port, "127.0.0.1", resolve);
    });
    return bao;
  };

  // A start that fails part way removes what it made.
  try {
    return await make();
  } catch (e) {
    await undoAll().catch((c: unknown) => console.error(String(c)));
    throw e;
  }
}
