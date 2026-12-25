// What a machine adopted on its selected release reads as (ginsys/bronzeward#1683). Types only are imported, so that the
// page modules that import each other can all read these while they load.

import type { components } from "./api/v1";

type S = components["schemas"];

// `applied.source` of an adoption, as the database stores it (`applied_source`: operation or adoption).
export const ADOPTED = "adoption";

// The selected release is the one the machine was adopted on, and its bytes are not what was read from the machine. Nothing
// was sent and nothing waits, so no page calls that "not applied yet" or puts Apply forward.
export const adoptedPending = (m: Pick<S["MachineBody"], "pendingConvergence" | "applied" | "desired">): boolean =>
  m.pendingConvergence && m.applied?.source === ADOPTED && m.applied.release === m.desired;
// `formOnly` false means a difference in settings or one the server could not decide (persistence and API §9.3).
export const adoptedWords = (m: Pick<S["MachineBody"], "formOnly">): string =>
  m.formOnly ? "Same settings; the first apply replaces the node's own text." : "Adopting sent nothing. The release's configuration may differ from what was read from the machine.";
