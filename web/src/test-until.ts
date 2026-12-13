// Importing this file sets the test timeout of the importing file to 30 s.
// The wait of the page tests: act turns until the condition holds, bounded by time and not by a number of turns, since a loaded
// runner can spend the turns before what the page waits for arrives (ginsys/bronzeward#1414). Each wait has 4 s; the raised test
// timeout leaves room for a test's earlier waits, so a condition that never holds prints this message, with the page as it was.

import { act } from "react";
import { expect, vi } from "vitest";

vi.setConfig({ testTimeout: 30_000 });

const BOUND_MS = 4000;
// Taken at import, before a test fakes the timers: the wait's turns and its bound run on real time.
const realTimeout = globalThis.setTimeout;
const realNow = performance.now.bind(performance);

export async function until(done: () => boolean, page: Element): Promise<void> {
  const end = realNow() + BOUND_MS;
  while (!done() && realNow() < end) await act(async () => void (await new Promise((r) => realTimeout(r, 20))));
  expect(done(), `still false after ${BOUND_MS / 1000} s; the page: ${page.textContent}`).toBe(true);
}
