// The page: sign-in (W1), the callback, the signed-out page, and the shell while signed in. Client
// contracts §9.3, §9.5-§9.7, §10.3.

import { type ReactNode, useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { beginSignIn, CALLBACK_PATH, completeSignIn, discover, type Failure, localReading, opaque, PENDING_KEY, type Provider, providerAfter, providerForCallback, Session, SIGNED_OUT_PATH, type Tokens, tooLong } from "./auth.ts";
import { type ClientConfig, loadClientConfig } from "./config.ts";
import { PageNotices, renewalRedirect, type SignInDue, unsaved, useUnloadGuard, WritesProvider } from "./forms.tsx";
import { afterNextInput, navigate, PageState, renewals } from "./page.ts";
import { type Channel, Renewer } from "./renewer.ts";
import { type Problem, TRANSPORT_FAILURE } from "./request.ts";
import { Deprecations, SignedIn, type SignedInProps, VersionFooter } from "./shell.tsx";
import { readName } from "./userinfo.ts";
import { NOT_ACCEPTED, NOT_ACCEPTED_OPAQUE, ProblemFields, problemFields, Status, StatusPage } from "./states.tsx";
import { SIGN_IN_CHANGED, SIGN_IN_DUE_ASIDE, Writes } from "./write.ts";

// §9.6 texts. The server names one cause of a `401`, a token that lives too long; for any other the page
// never names a cause it cannot read.
export { NOT_ACCEPTED };
export const REVOKED = "Your access was revoked or is denied by this installation; contact an admin.";
export const SIGNED_OUT = "You are signed out of Bronzeward.";
export const PRINCIPAL_CHANGED = "The identity provider renewed the sign-in for another account. Sign in again to continue.";
export const SIGNING_OUT = "Signing out";
const CHANNEL = "bronzeward";

export type View =
  | { kind: "loading" }
  // Nothing at all: after pagehide, so a restored page shows no data (§10.3 items 3-4).
  | { kind: "blank" }
  | { kind: "signed-out" }
  // Between the sign-out button and the redirect: nothing read before stays on the page (§9.7, §10.3).
  | { kind: "signing-out" }
  // `problem`: the answer's §8.2 fields, under a message of its own.
  | { kind: "sign-in"; message: string; reading?: string | undefined; problem?: Problem | undefined; signIn: () => void }
  | { kind: "failed"; message: string; problem?: Problem | undefined }
  | { kind: "signed-in"; props: SignedInProps };

const failure = (f: Failure) => (f.kind === "transport" ? TRANSPORT_FAILURE : f.reason);

// The sign-in ended here, also when another tab signed out, which ends no client of this page's by itself: nothing more is sent or
// saved, and no write is repeated (§11.2 item 6). It may run twice.
export const signInEnds = (writes: Writes): void => {
  writes.client?.endWrites();
  writes.signInEnded();
};

export function App() {
  const [view, setView] = useState<View>({ kind: "loading" });
  // §7 item 4: each route a response marked deprecated, once per page load.
  const [notices, setNotices] = useState<readonly string[]>([]);
  // B10, B11: the page's writes, held in memory only, for the sign-in they were sent under.
  const who = useRef<string | undefined>(undefined);
  const [writes] = useState(() => new Writes(() => who.current));
  useUnloadGuard(writes);

  useEffect(() => {
    // The page-level state (page.ts): every await below is followed by a check of its mark.
    const page = new PageState();
    let session: Session | undefined;
    let renewing: ReturnType<typeof renewals> | undefined;
    // §9.5 item 2, set once signed in.
    let changed: (() => void) | undefined;
    // §9.3 item 1: true while a due redirect is held over unsaved text: nothing is sent.
    let quiet = false;
    // Cancels the wait for the first input after the leave guard asked on a sign-in redirect.
    let unwatch = () => {};
    const offered = (due: SignInDue | undefined) =>
      setView((v) => (v.kind === "signed-in" && v.props.due !== due ? { ...v, props: { ...v.props, due } } : v));
    // B1: another tab's pair is a new sign-in for another principal, else taken when newer. The
    // renewer opens the channel itself, once it holds its tab lock (#388).
    const renewer = new Renewer((): Channel => new BroadcastChannel(CHANNEL), navigator.locks, () => session, (t) => {
      const p = session?.principal;
      if (page.phase !== "signed-in" || p === undefined) return;
      if (p.iss !== t.iss || p.sub !== t.sub) return changed?.();
      if (session?.adopt(t) !== true) return;
      // A newer pair: the sign-in is no longer due, and a held page sends again.
      quiet = false;
      offered(undefined);
      renewing?.schedule();
    }, (ended) => {
      // §9.7 item 2: another tab signed out. This tab's session has taken its tokens to revoke
      // them, and a renewal in flight revokes the pair it brings, before the page leaves.
      end();
      // Nothing read before stays on screen, even if the navigation stalls or is cancelled.
      flushSync(() => setView({ kind: "signing-out" }));
      void ended.then(() => location.replace(SIGNED_OUT_PATH));
    });
    // No more renewals here, and the lock goes to another tab.
    const stop = () => {
      renewing?.stop();
      renewer.release();
    };
    const forget = () => {
      who.current = undefined;
      quiet = false;
      unwatch();
      stop();
      session?.clear();
      session = undefined;
      // No write goes on under the sign-in that is gone, an administrator talosconfig's download included.
      writes.client?.endWrites();
    };
    const end = () => {
      page.to("ended");
      forget();
      signInEnds(writes);
    };
    // §10.3 items 3-4: cleared on pagehide, the writes too; a page restored from the back-forward
    // cache starts over.
    const onHide = () => {
      end();
      writes.forget();
      flushSync(() => setView({ kind: "blank" }));
    };
    const onShow = (e: PageTransitionEvent) => {
      if (e.persisted) location.reload();
    };
    addEventListener("pagehide", onHide);
    addEventListener("pageshow", onShow);

    // The redirect to the provider, after the PKCE digest only while `still` holds. Where the leave
    // guard asks and the page stays, the first input removes the pending entry, and a signed-in page
    // offers the sign-in again (§9.3 item 1). `pressed`: [Sign in again] of the held redirect.
    const signIn = (config: ClientConfig, provider: Provider, still: () => boolean, before = () => {}, pressed = false) =>
      navigate(beginSignIn(config, provider, location.pathname + location.search + location.hash, sessionStorage, location.origin, still), still, (u) => {
        before();
        unwatch();
        writes.redirecting = {
          pressed,
          asked: () => {
            unwatch = afterNextInput(window, () => {
              sessionStorage.removeItem(PENDING_KEY);
              if (page.phase === "signed-in") hold(config, provider);
            });
          },
        };
        location.assign(u);
      });
    // §9.3 item 1: the signed-in page shows its own notice and waits for the press. While unsaved
    // text is held with it, the page sends nothing, so no refusal can end it.
    const hold = (config: ClientConfig, provider: Provider) => {
      quiet = unsaved.size > 0;
      if (quiet) writes.setAside(SIGN_IN_DUE_ASIDE);
      offered({ quiet, signIn: () => void signIn(config, provider, page.mark(), () => renewer.redirecting(), true) });
    };
    // The sign-in view. Its button is the operator's, so its mark is taken at the click.
    const offer = (message: string, config: ClientConfig, provider: Provider, more: { reading?: string | undefined; problem?: Problem | undefined } = {}) =>
      setView({ kind: "sign-in", message, ...more, signIn: () => void signIn(config, provider, page.mark()) });

    const signedIn = async (config: ClientConfig, provider: Provider, tokens: Tokens) => {
      page.to("signed-in");
      // §9.5 item 2: a renewal for another account is a new sign-in, and is shown, not adopted.
      // A renewal that answers after the page was refused or ended changes nothing on it.
      changed = () => {
        if (!page.to("changed")) return;
        // AUTH-07: no write goes on under another account; the notice stays on the sign-in view.
        writes.setAside(SIGN_IN_CHANGED);
        forget();
        offer(PRINCIPAL_CHANGED, config, provider);
      };
      const s = new Session(config, provider, tokens, { onPrincipalChange: () => changed?.(), ...renewer.hooks });
      session = s;
      who.current = `${s.principal?.iss} ${s.principal?.sub}`;
      renewer.hold();
      // B1: the renewal goes through the lock holder; §9.3 item 3: by the redirect without rotation.
      const timer = renewals(page, {
        session: () => session,
        renew: () => renewer.renew(),
        holder: () => renewer.holder,
        redirect: (still) => renewalRedirect(() => hold(config, provider), () => signIn(config, provider, still, () => renewer.redirecting())),
      });
      renewing = timer;
      timer.schedule();
      const signOut = () => {
        // signOut takes the tokens before its first await, so the revocation still has the refresh token.
        const to = session?.signOut(location.origin) ?? Promise.resolve(SIGNED_OUT_PATH);
        renewer.signOut();
        end();
        setView({ kind: "signing-out" });
        void to.then((url) => location.assign(url));
      };
      // The shell's reads end the signed-in page on a 401 its one renewal does not clear, or on
      // identity-revoked; an answer after the page moved changes nothing on it.
      const refused = () => {
        if (!page.to("refused")) return false;
        stop();
        return true;
      };
      setView({
        kind: "signed-in",
        props: {
          auth: {
            token: () => session?.token(),
            paused: () => quiet,
            // A read that outlives the signed-in page asks for no renewal (renewals()).
            renew: timer.renew,
            // The tokens go at once; the page moves to refused with the answer.
            onRevoked: () => {
              stop();
              s.clear();
            },
          },
          principal: `${s.principal?.iss} ${s.principal?.sub}`,
          sub: s.principal?.sub ?? "",
          readName: () => readName(provider, s.token(), s.principal?.sub ?? ""),
          onUnauthenticated: (res) => {
            if (!refused()) return;
            // Signing in again is the operator's (W1).
            const problem = problemFields(res);
            const cause = tooLong(s.token() ?? "", problem);
            const reading = cause === undefined ? localReading(s.token() ?? "", config, Date.now()) : undefined;
            offer(cause ?? (opaque(s.token() ?? "") ? NOT_ACCEPTED_OPAQUE : NOT_ACCEPTED), config, provider, { reading, problem });
          },
          onRevoked: (res) => {
            if (refused()) setView({ kind: "failed", message: REVOKED, problem: problemFields(res) });
          },
          onDeprecation: (route) => setNotices((n) => [...n, route]),
          signOut,
          writes,
        },
      });
    };

    void (async () => {
      // #388: the signed-out page records no other tab's refresh token and holds no lock.
      if (location.pathname === SIGNED_OUT_PATH) {
        renewer.release();
        return setView({ kind: "signed-out" });
      }
      // The callback's code and state leave the address bar and the history entry before anything
      // can fail, and its pending entry goes on every path that does not reach completeSignIn.
      const callback = location.pathname === CALLBACK_PATH ? location.search : undefined;
      if (callback !== undefined) history.replaceState(null, "", "/");
      const abandon = () => {
        if (callback !== undefined) sessionStorage.removeItem(PENDING_KEY);
      };
      const fail = (message: string) => {
        abandon();
        setView({ kind: "failed", message });
      };
      const still = page.mark();
      const config = await loadClientConfig();
      if (!still()) return abandon();
      if (config.kind !== "ok") return fail(config.kind === "transport" ? TRANSPORT_FAILURE : config.reason);
      if (config.config.ingestWaitSeconds !== undefined) writes.ingestWait = config.config.ingestWaitSeconds * 1000;
      const found = await discover(config.config.issuer);
      if (!still()) return abandon();
      if (found.kind !== "ok") return fail(failure(found));
      if (callback === undefined) {
        // B1: an open tab's pair, else the redirect.
        const tokens = await renewer.join();
        if (!still()) return;
        if (tokens === undefined) return void signIn(config.config, found.provider, still);
        return signedIn(config.config, found.provider, tokens);
      }
      // A sign-in made without `profile` stays without it, on success and on a failed callback alike.
      const provider = providerForCallback(found.provider, sessionStorage);
      const done = await completeSignIn(config.config, provider, callback, { storage: sessionStorage, origin: location.origin });
      if (!still()) return;
      if (done.kind !== "ok") return offer(failure(done), config.config, providerAfter(provider, done));
      history.replaceState(null, "", done.returnTo);
      renewer.post(done.tokens);
      await signedIn(config.config, provider, done.tokens);
    })();

    return () => {
      end();
      renewer.close();
      removeEventListener("pagehide", onHide);
      removeEventListener("pageshow", onShow);
    };
  }, [writes]);

  return <WritesProvider value={writes}><Screen view={view} notices={notices} /></WritesProvider>;
}

// What each view shows; exported for the rendered-view tests. The deprecation notices stay on the
// signed-in page and on its refusals.
export function Screen({ view, notices = [] }: { view: View; notices?: readonly string[] }) {
  switch (view.kind) {
    case "blank":
      return null;
    case "loading":
      return <Page><Status>Loading</Status></Page>;
    case "signing-out":
      // The unload guard can stop the move to the provider: the notices stay until the page goes (B11).
      return <Page><Status>{SIGNING_OUT}</Status><PageNotices /></Page>;
    case "signed-out":
      return (
        <Page>
          <Status>{SIGNED_OUT}</Status>
          <p><a href="/">Sign in</a></p>
        </Page>
      );
    case "failed":
      // A write whose outcome is unknown keeps its notice here too (B11).
      return <Page><p role="alert" data-testid="status">{view.message}</p><ProblemFields problem={view.problem} /><Deprecations routes={notices} /><PageNotices /></Page>;
    case "sign-in":
      return (
        <Page>
          <p role="alert" data-testid="status">{view.message}</p>
          <ProblemFields problem={view.problem} next={view.message !== NOT_ACCEPTED_OPAQUE} />
          <Deprecations routes={notices} />
          <PageNotices />
          {view.reading !== undefined && <p data-testid="reading">This browser's own reading: {view.reading}.</p>}
          <button type="button" onClick={view.signIn}>
            Sign in with the identity provider
          </button>
        </Page>
      );
    case "signed-in":
      return <SignedIn {...view.props} notices={notices} />;
  }
}

// Every view outside the shell, a refusal that ended it included, has no server answer to show
// (client contracts §7 item 5).
function Page({ children }: { children: ReactNode }) {
  return (
    <StatusPage>
      <main>
        <h1>Bronzeward</h1>
        {children}
      </main>
      <VersionFooter />
    </StatusPage>
  );
}
