// The request layer every page uses for API reads (client contracts §6 item 7, §8.2, §8.5, §10.3),
// and the single send the write layer (write.ts, §8.4) repeats under its own rules.

export const API_BASE = "/api/v1";

// Shown for every transport failure, including a refused redirect (§6 item 7, assumption S7):
// the page cannot tell them apart, and never names a redirect's target.
export const TRANSPORT_FAILURE =
  "The server could not be reached. The network may be down, or the server answered with a redirect, which this page refuses.";

// The same failure met by a write, as the reason its outcome is unknown (§8.4 item 2): the request may have
// reached the server before the connection failed.
export const WRITE_TRANSPORT_FAILURE =
  "the connection failed. The network may be down, or the server answered with a redirect, which this page refuses";

export const EPOCH_CHANGED =
  "The installation entered recovery mode or was restored; what was read before may no longer hold";

export interface Problem {
  type: string;
  title: string;
  status: number;
  detail?: string;
  instance?: string;
  [extension: string]: unknown;
}

export type ReadResult<T> =
  // `etag` where the answer carries one (§8.3); `recoveryMode` is true only where this answer's own
  // Bronzeward-Recovery-Mode header is true, and absent otherwise (§8.5).
  | { kind: "ok"; data: T; etag?: string; recoveryMode?: true }
  // The principal, epoch, route or query changed while the read was in flight: not rendered.
  | { kind: "discarded" }
  // 400 cursor-invalid: drop the cursor and read the list from its start.
  | { kind: "restart"; problem: Problem }
  | { kind: "refused"; status: number; problem: Problem | null }
  | { kind: "unauthenticated"; problem: Problem | null }
  | { kind: "revoked"; problem: Problem }
  | { kind: "unavailable"; status: number; problem: Problem | null }
  | { kind: "transport" }
  | { kind: "defect"; message: string };

// A write's answer: a success's JSON or NOT_JSON; for a refusal its problem, null when the answer
// is not a Bronzeward problem, or NOT_JSON.
export interface Attempt {
  status: number;
  headers: Headers;
  data: unknown;
}

// A credential refusal that ends the signed-in page, as a read's does (§8.2 401 and 403 rows,
// §9.6): a 401 its one renewal did not clear, or identity-revoked of the sign-in still current.
export type Ending = { kind: "unauthenticated"; problem: Problem | null } | { kind: "revoked"; problem: Problem };
// A write's record of the ending its sends met. `now` hears one learned before the write's own
// answer is read, so the page ends even if that answer's body never arrives. `pre` is the process
// refusal of a recovery start that any of its answers carried (§8.5 item 1), set only by attempt();
// `nowPre` hears one learned before the write's own answer is read, for the same reason.
export interface End { e?: Ending; now?: (e: Ending) => void; pre?: Problem; nowPre?: (p: Problem) => void }

// §8.5 item 1: a recovery start's process refusal, a 409 recovery-mode-active without a scope.
export function preEntry(status: number, body: unknown): Problem | undefined {
  if (status !== 409 || typeof body !== "object" || body === null) return undefined;
  const p = body as Problem;
  return p.type === `${PROBLEM_PREFIX}recovery-mode-active` && p["scope"] === undefined ? p : undefined;
}

// What a response must still match to be rendered.
export interface View {
  principal: string;
  route: string;
  query: string;
}

export interface ClientOptions {
  token?: () => string | undefined;
  // True while the page holds a due sign-in redirect over unsaved text (§9.3 item 1): nothing is
  // sent, so no refusal can end the page. Read at each send; the sign-in has not ended.
  paused?: () => boolean;
  // Renewal (§9.5); a 401 is repeated once when it resolves true.
  renew?: () => Promise<boolean>;
  // 403 identity-revoked: clear the credential the client keeps (§8.2), never sign in by itself.
  onRevoked?: () => void;
  // §8.5 items 1 and 3: discard cursors, pages, ETags and stream positions; tell the operator.
  onEpochChange?: (epoch: string, recoveryMode: boolean) => void;
  // §8.5 item 3: the recovery banner shows while responses carry Bronzeward-Recovery-Mode: true,
  // from the first epoch on, and clears on a recovery exit, which keeps the epoch.
  onRecoveryModeChange?: (on: boolean) => void;
  // §7 item 4: a route answered with a Deprecation header, told once per route.
  onDeprecation?: (route: string) => void;
  fetch?: typeof fetch;
  // The wait of a read's retry; it gets the read's signal, if the caller passed one, and need not obey it:
  // the read is discarded after the wait when the signal ended.
  sleep?: (ms: number, signal?: AbortSignal) => Promise<void>;
}

const PROBLEM_PREFIX = "urn:bronzeward:problem:";
const RETRIED_503 = new Set(["dependency-unavailable", "talos-access-unavailable", "transient-conflict"]);

// What `readWithEpoch` reports of a response beside its result: the epoch it named and the client's count of epoch records after it.
interface Seen { epoch: string | undefined; moves: number }
// Whether a 401 was renewed already, for all the reads of one retry phase (§8.6 item 2).
export interface Phase { renewed: boolean }

// §8.6 item 2: the operation read of a watch that found no answer, which the watch reads again until it ends: a
// transport failure, a 5xx that is not a Bronzeward problem, or one of the three 503s that §8.2 retries. A 500
// `internal-error` and an `epoch-superseded` are not (the CLI's Problem.unavailable, internal/client/client.go).
export const outage = (res: ReadResult<unknown>): res is Extract<ReadResult<unknown>, { kind: "transport" | "unavailable" }> =>
  res.kind === "transport" ||
  (res.kind === "unavailable" && (res.problem === null || (res.status === 503 && RETRIED_503.has(res.problem.type.slice(PROBLEM_PREFIX.length)))));
// §8.2 503 row for reads: 1 s doubling to 30 s, at most 5 tries.
const MAX_TRIES = 5;
const backoff = (attempt: number) => Math.min(1000 * 2 ** attempt, 30_000);

// §8.4 item 8: every attempt has its own abort signal, which covers the fetch and the read of its
// body. The headers must come within HEADERS_BOUND of the send, and the whole attempt within
// ATTEMPT_BOUND. A browser's fetch rejects when the signal fires before the headers, and errors the
// body stream when it fires after them: the first is a connection that failed, the second a body
// the network cut off (readJson's CUT). The event stream is sent through send() too, by open(), but
// without these bounds (§8.4 item 8 exempts it): its reader cuts it after an idle period instead.
export const HEADERS_BOUND = 30_000;
export const ATTEMPT_BOUND = 60_000;
// The bounds of a check that only reads and runs up to 60 s in the server (persistence and API §3.2.3): its answer, a
// "not composed" at its own deadline included, must arrive before the client gives up.
export const CHECK_HEADERS_BOUND = 75_000;
export const CHECK_ATTEMPT_BOUND = 80_000;
// The way a response ends its attempt's timers, once its body is read, cancelled or dropped.
const timers = new WeakMap<Response, () => void>();
const endAttempt = (res: Response) => timers.get(res)?.();
// The signal of a response's attempt. A write's epoch reads (learnEpoch) are sent within it, so the
// write's bound ends them too and the write is not held past ATTEMPT_BOUND by its own confirmations.
const signals = new WeakMap<Response, AbortSignal>();
// A response whose body is not read: cancelled first, since its timers no longer bound a stalled transfer.
const drop = (res: Response) => {
  void res.body?.cancel().catch(() => {});
  endAttempt(res);
};
// A callback of the page runs while the body is unread: when it throws, the response is dropped.
const guarded = <R>(res: Response, run: () => R): R => {
  try {
    return run();
  } catch (e) {
    drop(res);
    throw e;
  }
};

export class Client {
  private view: View = { principal: "", route: "", query: "" };
  private epoch: string | undefined;
  private generation = 0;
  private drops = 0;
  private epochRecords = 0;
  private recovery = false;
  private ended = false;
  private readonly enders = new Set<() => void>();
  private readonly deprecated = new Set<string>();

  constructor(private readonly opts: ClientOptions = {}) {}

  get currentEpoch(): string | undefined { return this.epoch; }
  get recoveryMode(): boolean { return this.recovery; }

  // §8.2, §9.6: the sign-in this client sends ended. It is set in the same step that refuses or
  // clears the credential (identity-revoked, a 401 its renewal did not clear, a sign-out), before
  // any further send, and it is never cleared: from then on send() sends nothing, on any path.
  get writesEnded(): boolean { return this.ended; }
  onWritesEnded(f: () => void): () => void {
    this.enders.add(f);
    return () => void this.enders.delete(f);
  }
  endWrites(): void {
    if (this.ended) return;
    this.ended = true;
    for (const f of this.enders) f();
  }

  // A change of principal, route or query makes every read in flight stale.
  setView(view: View): void {
    if (view.principal !== this.view.principal || view.route !== this.view.route || view.query !== this.view.query) {
      this.view = { ...view };
      this.generation++;
    }
  }

  // Every read in flight is stale, under the same view: an answer still to come is discarded (a
  // revocation of the sign-in still current excepted, as for any stale read) and nothing is sent
  // again, not even to learn an ambiguous epoch.
  dropReads(): void {
    this.generation++;
    this.drops++;
  }

  // How many times this client recorded an epoch other than the one it held (the first record included):
  // the count of signs that the installation moved, which a caller compares by equality (§8.6 item 2).
  get moves(): number { return this.epochRecords; }

  async read<T>(path: string): Promise<ReadResult<T>> {
    return this.readFrom<T>(path, { epoch: undefined, moves: 0 });
  }

  // A POST that only reads and has no body (the equivalence check): sent as a read, so it carries no Idempotency-Key and
  // no epoch header, is sent once, and is renewed once on a 401 like any read; its bounds outlast the server's 60 s deadline.
  async post<T>(path: string): Promise<ReadResult<T>> {
    return this.readFrom<T>(path, { epoch: undefined, moves: 0 }, 1, { renewed: false }, undefined, "POST");
  }

  // `read` that also returns the Bronzeward-Epoch header of the response its result comes from,
  // taken in the same step as the result, not the client's epoch at a later time (§8.5): another
  // response can record a new epoch before the caller resumes. Undefined when the read gave no
  // response that was used, or the response named no epoch. `moves` is the client's count after that
  // response was recorded, taken in the same step.
  // `tries` bounds the sends of a retried failure or of a read answered under another epoch than one
  // recorded after its send, the first included (MAX_TRIES by default; a renewed 401 is no try): the
  // operation read of a watch passes 1 and waits itself, so its waits end with the watch (§8.6 item 2).
  // `phase` carries the renewal allowance across such reads: a 401 is renewed once for all the sends of
  // one retry phase, as the CLI's retryIn keeps `renewed` for its whole loop.
  // `signal` is the caller's end: once it is aborted nothing more is sent (a retry, a renewal or its resend), and
  // a retry wait ends at once; the read is then discarded (§8.6 item 2). A request already sent is not
  // cancelled, and an answer that had arrived is returned: the caller looks at its signal again (§8.4 item 8).
  async readWithEpoch<T>(path: string, tries = MAX_TRIES, phase: Phase = { renewed: false }, signal?: AbortSignal): Promise<{ result: ReadResult<T>; epoch: string | undefined; moves: number }> {
    const seen: Seen = { epoch: undefined, moves: 0 };
    const result = await this.readFrom<T>(path, seen, tries, phase, signal);
    return { result, epoch: seen.epoch, moves: seen.moves };
  }

  private async readFrom<T>(path: string, seen: Seen, tries = MAX_TRIES, phase: Phase = { renewed: false }, signal?: AbortSignal, method: "GET" | "POST" = "GET"): Promise<ReadResult<T>> {
    const sent = this.generation;
    const drops = this.drops;
    const principal = this.view.principal;
    for (let attempt = 0; ; attempt++) {
      if (signal?.aborted) return { kind: "discarded" };
      const records = this.epochRecords;
      const res = await this.send(path, method, {}, undefined, undefined, true, method === "POST" ? [CHECK_HEADERS_BOUND, CHECK_ATTEMPT_BOUND] : [HEADERS_BOUND, ATTEMPT_BOUND]);
      // The sign-in ended: the page that asked is ending too.
      if (res === NOT_SENT) return { kind: "discarded" };
      if (res === undefined) return sent === this.generation ? { kind: "transport" } : { kind: "discarded" };
      const route = API_BASE + path.split("?")[0];
      if (res.headers.has("Deprecation") && !this.deprecated.has(route)) {
        this.deprecated.add(route);
        guarded(res, () => this.opts.onDeprecation?.(route));
      }
      // Epochs are unordered: another epoch than one recorded after the send may be older or newer,
      // so the read is sent again to learn the current one. Any other is read, even on a stale read.
      const epoch = res.headers.get("Bronzeward-Epoch");
      if (epoch !== null && epoch !== this.epoch && records !== this.epochRecords) {
        drop(res);
        if (attempt + 1 >= tries || drops !== this.drops) return { kind: "discarded" };
        continue;
      }
      seen.epoch = epoch ?? undefined;
      // A 403 is read before a stale answer is dropped: identity-revoked of the sign-in still current
      // clears its credential at once (§8.2), even when the view moved on; its data stays dropped.
      const stale = guarded(res, () => this.observeEpoch(res)) || sent !== this.generation;
      seen.moves = this.epochRecords;
      if (stale && !(res.status === 403 && principal === this.view.principal)) {
        drop(res);
        return { kind: "discarded" };
      }
      if (res.ok) return this.success<T>(res, sent);
      const body = await readProblem(res);
      const problem = body === NOT_JSON || body === CUT ? null : body;
      const code = problem?.type.slice(PROBLEM_PREFIX.length);
      if (res.status === 403 && code === "identity-revoked" && problem !== null && principal === this.view.principal) {
        this.revoked();
        return { kind: "revoked", problem };
      }
      if (stale || sent !== this.generation) return { kind: "discarded" }; // changed while the body arrived
      if (body === CUT) return { kind: "transport" };
      // A problem body that does not parse is a defect, as a success's is; a 5xx stays §8.2's last row.
      if (body === NOT_JSON && res.status < 500) return { kind: "defect", message: "the problem body is not JSON" };
      // Any other 401 code is a refusal by its status class (§8.2's unknown-code row).
      if (res.status === 401 && code === "unauthenticated") {
        if (!phase.renewed && this.opts.renew !== undefined) {
          // The caller left while the answer was on its way: no renewal is started for it, and nothing is sent.
          if (signal?.aborted) return { kind: "discarded" };
          phase.renewed = true;
          // A renewal that throws is a failed one: the 401 settles as unauthenticated below, and the
          // exception does not leave the read with no result for the page to show.
          let again = false;
          try {
            again = await this.opts.renew();
          } catch {
            // again stays false
          }
          if (sent !== this.generation) return { kind: "discarded" };
          if (again) { attempt--; continue; }
        }
        this.endWrites();
        return { kind: "unauthenticated", problem };
      }
      if (res.status === 400 && code === "cursor-invalid" && problem !== null) return { kind: "restart", problem };
      if (res.status < 500) return { kind: "refused", status: res.status, problem };
      // A 500, one of the three retried 503s, or a 5xx that is not a Bronzeward problem (§8.2's
      // last row) is read again; epoch-superseded never succeeds against this process, and any
      // other Bronzeward code is a refusal by its status class.
      const retried = problem === null || code === "internal-error" || (res.status === 503 && RETRIED_503.has(code ?? ""));
      if (!retried) return { kind: code === "epoch-superseded" ? "unavailable" : "refused", status: res.status, problem };
      if (attempt + 1 >= tries) return { kind: "unavailable", status: res.status, problem };
      await (this.opts.sleep ?? delay)(backoff(attempt), signal);
      if (sent !== this.generation || signal?.aborted) return { kind: "discarded" };
    }
  }

  // One streamed read for the progress reader (progress.ts, §8.6 items 4 and 5): the reader's
  // `Accept` and `Last-Event-ID` in `headers`, the token as Authorization and never in the URL. No
  // HEADERS_BOUND or ATTEMPT_BOUND applies: only `signal` ends the request, and the reader's idle
  // timer fires it. The response's epoch and Deprecation header are observed as a read's are, but
  // the response is returned even under a new epoch: the stream's own `reset` replays it, and
  // onEpochChange ends the page that watches. An answer that names another epoch than one
  // recorded after its send may be older or newer (§8.5), as for a read: it is dropped, its epoch
  // unobserved, and reported as no answer, so a delayed answer never rolls the epoch back. The
  // body is the caller's to read or cancel. Undefined when no answer arrived (a cancel through
  // `signal` included), NOT_SENT when the sign-in ended: the watch stops, with nothing sent.
  async open(path: string, headers: Record<string, string>, signal: AbortSignal): Promise<Response | undefined | typeof NOT_SENT> {
    const records = this.epochRecords;
    const res = await this.send(path, "GET", headers, undefined, signal, false);
    if (res === NOT_SENT || res === undefined) return res;
    const epoch = res.headers.get("Bronzeward-Epoch");
    if (epoch !== null && epoch !== this.epoch && records !== this.epochRecords) {
      drop(res);
      return undefined;
    }
    const route = API_BASE + path.split("?")[0];
    if (res.headers.has("Deprecation") && !this.deprecated.has(route)) {
      this.deprecated.add(route);
      guarded(res, () => this.opts.onDeprecation?.(route));
    }
    guarded(res, () => this.observeEpoch(res));
    return res;
  }

  // One send of a write, or of its confirming read, for the write layer (write.ts): never repeated
  // here and never discarded as stale. Its epoch is observed as a read's is, so a new one sets every
  // pending write aside through onEpochChange. Undefined when no complete answer arrived, a redirect
  // refused by the browser included (§6 item 7). A credential refusal of a read sent to learn its
  // epoch goes to `end`, and to `end.now` at once, even when this answer is then lost or stalls.
  // `epochOnly` is a read sent only for its epoch, which its headers carry: only a credential
  // refusal's or a 409's body is read, any other is not waited for, since it may stall (data null).
  // NOT_SENT when send() sent nothing: nothing can have committed.
  async attempt(method: string, path: string, headers: Record<string, string> = {}, body?: string, end: End = {}, epochOnly = false): Promise<Attempt | undefined | typeof NOT_SENT> {
    const records = this.epochRecords;
    const res = await this.send(path, method, headers, body);
    if (res === NOT_SENT || res === undefined) return res;
    try {
      const ending = await this.learnEpoch(res, records, end);
      if (ending !== undefined) {
        end.e = ending;
        end.now?.(ending);
      }
      const route = API_BASE + path.split("?")[0];
      if (res.headers.has("Deprecation") && !this.deprecated.has(route)) {
        this.deprecated.add(route);
        this.opts.onDeprecation?.(route);
      }
      const data = epochOnly ? await credentialProblem(res) : res.ok ? await readJson(res) : await readProblem(res);
      // §8.4 items 2 and 8: a body cut off, by the network or the bound, is an answer that did not
      // arrive, unless its headers carried a 4xx: the server refused that attempt, so the status
      // stands and the answer is reported cut off. A read sent for its epoch has no such answer.
      if (data === CUT) return !epochOnly && res.status >= 400 && res.status < 500 ? { status: res.status, headers: res.headers, data } : undefined;
      // A read sent for its epoch does not wait for its body, so a bound that fired while its own
      // epoch was learned is checked here: that answer expired and is not one.
      if (epochOnly && signals.get(res)?.aborted === true) return undefined;
      const pre = preEntry(res.status, data);
      if (pre !== undefined) end.pre ??= pre;
      return { status: res.status, headers: res.headers, data };
    } finally {
      // A renewal that threw while the epoch was learned leaves the body unread.
      drop(res);
    }
  }

  // §9.5 renewal, for a write's 401: true when the page holds a renewed token.
  renew(): Promise<boolean> {
    return this.opts.renew?.() ?? Promise.resolve(false);
  }

  // §8.2 identity-revoked of the sign-in still current, from a write's answer.
  revoked(): void {
    this.endWrites();
    this.opts.onRevoked?.();
  }

  // The client's one network call, for every read, write and epoch read. NOT_SENT once the sign-in
  // ended, or when the page no longer holds its credential: no send leaves without it (§8.2, §9.6).
  private async send(path: string, method = "GET", extra: Record<string, string> = {}, body?: string, within?: AbortSignal, bounded = true, limits: readonly [header: number, whole: number] = [HEADERS_BOUND, ATTEMPT_BOUND]): Promise<Response | undefined | typeof NOT_SENT> {
    const headers: Record<string, string> = { Accept: "application/json", ...extra };
    const token = this.opts.token?.();
    if (this.ended || this.opts.paused?.() === true || (this.opts.token !== undefined && token === undefined)) return NOT_SENT;
    if (token !== undefined) headers["Authorization"] = `Bearer ${token}`;
    const bound = new AbortController();
    const onWithin = () => bound.abort();
    if (within?.aborted === true) bound.abort();
    else within?.addEventListener("abort", onWithin, { once: true });
    const header = bounded ? setTimeout(() => bound.abort(), limits[0]) : undefined;
    const whole = bounded ? setTimeout(() => bound.abort(), limits[1]) : undefined;
    // A finished attempt is never aborted later, not by its own timers and not by the write it was sent within.
    const end = () => (clearTimeout(header), clearTimeout(whole), within?.removeEventListener("abort", onWithin));
    try {
      const res = await (this.opts.fetch ?? fetch)(API_BASE + path, {
        method,
        headers,
        ...(body === undefined ? {} : { body }),
        cache: "no-store",
        redirect: "error",
        credentials: "omit",
        signal: bound.signal,
      });
      clearTimeout(header);
      timers.set(res, end);
      signals.set(res, bound.signal);
      return res;
    } catch {
      end();
      return undefined;
    }
  }

  // Epochs are unordered (§8.5). An answer that names another epoch than one recorded after its
  // send may be the older one, so it is not adopted: GET /identity is read (it needs no role, so a person
  // who may not read GET /recovery learns the epoch too, §10.6), at most MAX_TRIES times,
  // until an answer names the epoch recorded last or nothing was recorded since its own send, as a
  // read is sent again. The write itself is never sent again here. Each read's credential refusals
  // are a read's (§8.2): a 401 renews once and reads again; a second 401 or identity-revoked stops
  // and is returned, the epoch unlearned. A recovery start's process refusal goes to `end.pre` and
  // stops the reads, the epoch unlearned.
  private async learnEpoch(res: Response, records: number, end: End): Promise<Ending | undefined> {
    let renewed = false;
    const within = signals.get(res);
    for (let tries = 0; ; tries++) {
      const epoch = res.headers.get("Bronzeward-Epoch");
      if (epoch === null || epoch === this.epoch || records === this.epochRecords) {
        this.observeEpoch(res);
        return undefined;
      }
      if (tries + 1 >= MAX_TRIES) return undefined;
      const sent = this.epochRecords;
      const next = await this.send("/identity", "GET", {}, undefined, within);
      // Not sent, the sign-in ended: the epoch stays unlearned, and the answer still settles the write.
      if (next === undefined || next === NOT_SENT) return undefined;
      // Only a credential refusal's or a 409's body is read: any other answer names its epoch in its
      // headers.
      const body = await credentialProblem(next);
      const problem = body === NOT_JSON || body === CUT ? null : body;
      const pre = preEntry(next.status, problem);
      if (pre !== undefined) {
        if (end.pre === undefined) {
          end.pre = pre;
          end.nowPre?.(pre);
        }
        return undefined;
      }
      const code = problem?.type.slice(PROBLEM_PREFIX.length);
      if (next.status === 401 && code === "unauthenticated") {
        // The renewal is a request to the identity provider, which the attempt bound does not cover
        // (§8.4 item 8; §9.3 item 3 keeps its own rule), so the write's bound does not cut this wait.
        if (renewed || !(await this.renew())) {
          this.endWrites();
          return { kind: "unauthenticated", problem };
        }
        // `res` is still the answer to learn from: the next turn reads again.
        renewed = true;
        continue;
      }
      if (next.status === 403 && code === "identity-revoked" && problem !== null) {
        this.revoked();
        return { kind: "revoked", problem };
      }
      res = next;
      records = sent;
    }
  }

  // §8.5: a response's epoch against the last one seen; the first is recorded silently. A response
  // that carries a new epoch is itself discarded, since its read began under the old one.
  private observeEpoch(res: Response): boolean {
    const epoch = res.headers.get("Bronzeward-Epoch");
    if (epoch === null) return false;
    const recovery = res.headers.get("Bronzeward-Recovery-Mode") === "true";
    // An entry mints an epoch in recovery mode and its exit keeps that epoch, so within one epoch
    // the mode only turns off: a late response from before the exit cannot turn it back on.
    if (epoch === this.epoch) {
      if (!recovery) this.setRecoveryMode(false);
      return false;
    }
    const first = this.epoch === undefined;
    this.epoch = epoch;
    this.epochRecords++;
    if (!first) {
      this.generation++;
      this.opts.onEpochChange?.(epoch, recovery);
    }
    this.setRecoveryMode(recovery);
    return !first;
  }

  private setRecoveryMode(on: boolean): void {
    if (on === this.recovery) return;
    this.recovery = on;
    this.opts.onRecoveryModeChange?.(on);
  }

  // A body that fails to parse is a defect; one cut off by the network is a transport failure.
  private async success<T>(res: Response, sent: number): Promise<ReadResult<T>> {
    if (!res.headers.has("Bronzeward-Epoch")) {
      drop(res);
      return { kind: "defect", message: "a success carried no Bronzeward-Epoch header" };
    }
    const body = await readJson(res);
    if (sent !== this.generation) return { kind: "discarded" };
    if (body === CUT) return { kind: "transport" };
    if (body === NOT_JSON) return { kind: "defect", message: "the response is not JSON" };
    const etag = res.headers.get("ETag");
    const recoveryMode = res.headers.get("Bronzeward-Recovery-Mode") === "true";
    return { kind: "ok", data: body as T, ...(etag === null ? {} : { etag }), ...(recoveryMode ? { recoveryMode: true as const } : {}) };
  }
}

// A body's JSON; NOT_JSON when it does not parse, CUT when the network cut it off.
export const NOT_JSON = Symbol("not JSON");
// attempt() sent nothing (see there).
export const NOT_SENT = Symbol("not sent");
export const CUT = Symbol("cut off");
export async function readJson(res: Response): Promise<unknown> {
  try {
    return await res.json();
  } catch (e) {
    return e instanceof SyntaxError ? NOT_JSON : CUT;
  } finally {
    endAttempt(res);
  }
}

// A Bronzeward problem document, null for any other answer (§8.2's last row), NOT_JSON or CUT.
async function readProblem(res: Response): Promise<Problem | null | typeof NOT_JSON | typeof CUT> {
  if (res.ok) return null;
  // Any other answer's body is read too, so one cut off by the network is still a transport failure.
  if (!(res.headers.get("Content-Type") ?? "").startsWith("application/problem+json")) {
    try {
      await res.arrayBuffer();
      return null;
    } catch {
      return CUT;
    } finally {
      endAttempt(res);
    }
  }
  const body = await readJson(res);
  if (body === CUT || body === NOT_JSON) return body;
  const type = typeof body === "object" && body !== null && "type" in body ? body.type : undefined;
  return typeof type === "string" && type.startsWith(PROBLEM_PREFIX) ? (body as Problem) : null;
}

// A read sent only for its epoch needs a body only to tell a credential refusal (a 401 or 403
// problem) or a recovery start's process refusal (a 409 problem, §8.5 item 1): any other body, a
// success's included, is cancelled unread, since it may stall.
async function credentialProblem(res: Response): Promise<Problem | null | typeof NOT_JSON | typeof CUT> {
  const problem = (res.headers.get("Content-Type") ?? "").startsWith("application/problem+json");
  if ((res.status === 401 || res.status === 403 || res.status === 409) && problem) return readProblem(res);
  drop(res);
  return null;
}

// Waits `ms`, or ends at once when `signal` is aborted, also when it was before the call. Both ends clear the
// timer and remove the listener.
const delay = (ms: number, signal?: AbortSignal) => new Promise<void>((resolve) => {
  if (signal?.aborted) return resolve();
  const end = () => { clearTimeout(t); signal?.removeEventListener("abort", end); resolve(); };
  const t = setTimeout(end, ms);
  signal?.addEventListener("abort", end, { once: true });
});
