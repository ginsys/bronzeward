// The parents each page names in its line of links (docs/design/console-pages.md §2.2 item 1, ginsys/bronzeward#1352). A page passes
// its line to PageHead; the rule is one: a page whose object belongs to a cluster, and holds the cluster's identifier, names
// `Clusters / <cluster> / <section>`; any other page names its section; a page's own title is never repeated, and a top-level list
// names nothing, because the sidebar places it. Every name is read through the titles' store, and none is an identifier.

import type { ReactNode } from "react";
import type { components } from "./api/v1";
import { Where } from "./layout.tsx";
import { Ref } from "./list.tsx";
import { ruleListPath } from "./rule-paths.ts";
import { PAGES } from "./router.ts";
import { ClusterLink, MachineById, Named, useBody } from "./titles.tsx";
import { RULES_LINK } from "./words.ts";

// The sections a line names: every navigation page, and Imports, which the navigation leaves out.
const LABELS = new Map<string, string>([...PAGES, ["/ingestions", "Imports"]]);

// A section's link. The machines of a cluster are the Machines list filtered to it.
function Section({ of, cluster }: { of: string; cluster?: string | undefined }) {
  const to = of === "/machines" && cluster !== undefined ? `/machines?cluster=${encodeURIComponent(cluster)}` : of;
  return <Ref to={to}>{LABELS.get(of)}</Ref>;
}

// A section, then any parents below it.
export const inSection = (of: string, ...below: ReactNode[]): ReactNode =>
  <Where trail={[<Section key="section" of={of} />, ...below]} />;

// `Clusters / <cluster> / <section>`, then any parents below the section.
export const inCluster = (cluster: string, of: string, ...below: ReactNode[]): ReactNode =>
  <Where trail={[<Section key="clusters" of="/clusters" />, <ClusterLink key="cluster" id={cluster} />, <Section key="section" of={of} cluster={cluster} />, ...below]} />;

// A cluster's standing approval rules: the rules list names the cluster, and a rule or a new rule names the list too.
export const inRules = (cluster: string, listed = true): ReactNode =>
  <Where trail={[<Section key="clusters" of="/clusters" />, <ClusterLink key="cluster" id={cluster} />, ...(listed ? [<Ref key="rules" to={ruleListPath(cluster)}>{RULES_LINK}</Ref>] : [])]} />;

// A cluster's versions: the list names the cluster, and one version names the list too.
export const inVersions = (cluster: string, listed = true): ReactNode =>
  <Where trail={[<Section key="clusters" of="/clusters" />, <ClusterLink key="cluster" id={cluster} />, ...(listed ? [<Ref key="versions" to={`/clusters/${encodeURIComponent(cluster)}/versions`}>Versions</Ref>] : [])]} />;

export const machineLink =(id: string): ReactNode => <MachineById key="machine" id={id} />;
export const objectLink = (id: string): ReactNode => <Named key={id} id={id} />;

// The line of a page that holds only a machine's identifier: the machine's cluster is read (the page's own read of the same machine
// is shared), and until it answers the line names the section alone. `below` adds the machine itself after the section.
export function MachineWhere({ machine, of = "/machines", below = false }: { machine: string; of?: string; below?: boolean }) {
  const cluster = useBody<components["schemas"]["MachineBody"]>(`/machines/${encodeURIComponent(machine)}`)?.cluster;
  const parent = below ? [machineLink(machine)] : [];
  return <>{cluster == null ? inSection(of, ...parent) : inCluster(cluster, of, ...parent)}</>;
}
