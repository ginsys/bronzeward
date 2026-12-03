// A principal as a person or service (client contracts A7, gap G23): its name once `GET /principals`
// answered, and until then, for an identifier the route does not name and when the read failed, "a person or
// service not named". No identifier is shown, not even as a title.

import { type ReactNode, useEffect, useSyncExternalStore } from "react";
import { useReads } from "./list.tsx";
import { namesOf, principalId, principalText, unsafeName } from "./principals.ts";
import { usePrincipal } from "./shell.tsx";
import { PERSON_NOT_NAMED } from "./words.ts";

// The signed-in person is "you" wherever a principal is shown.
const YOU = "you";

// What the shared names store knows of `id`: the text that shows the principal ("you", or its name), whether the read
// has ended, and whether the name it gave is not safe to show.
export function useName(id: string | null | undefined): { text: string | undefined; answered: boolean; unsafe: boolean } {
  const { client, view, again, settle, undropped } = useReads();
  const me = usePrincipal();
  const names = namesOf(client);
  // The page's reads start again with the view and with each read again, a new epoch included, and a
  // restore may change who an identifier names: a name read under another generation is not kept.
  const gen = `${view}|${again}`;
  const you = id != null && id === me;
  const ask = id != null && principalId(id) && !you;
  useEffect(() => {
    if (!ask) return;
    // A refusal the names read meets that the shell must act on ends the page as any read's does:
    // the store hands it over, with nothing to show and nothing held.
    const live = undropped();
    names.want(gen, [id], (res) => void settle(res, () => {}, live, () => false));
  }, [names, gen, id, ask, settle, undropped]);
  const snapshot = () => (ask ? names.get(gen, id) : undefined);
  const name = useSyncExternalStore(names.subscribe, snapshot, snapshot);
  const answered = useSyncExternalStore(names.subscribe, () => ask && names.answered(gen, id), () => false);
  return { text: you ? YOU : principalText(name), answered, unsafe: name !== undefined && unsafeName(name) };
}

// A principal's name, "you", or "a person or service not named": no page shows an identifier (design console-pages §6).
export function Who({ id, none }: { id: string | null | undefined; none?: string }): ReactNode {
  const { text } = useName(id);
  if (text !== undefined && id != null) return <>{text}</>;
  return id == null ? (none ?? "none") : <>{PERSON_NOT_NAMED}</>;
}
