package main

import (
	"flag"
	"slices"
	"strings"
)

// The command table: every command group and leaf the client has, with the words of its help, its roles
// and whether it needs a person. Help (`help`, `--help`, a usage error) and the verbs a group accepts read
// it. A leaf's flags are not copied here: help reads them from the flag set the leaf builds in parse, so a
// flag that is renamed in code is renamed in help (docs/spec/operator-experience.md §4 lists the leaves,
// §10 their roles and which need a person).

// cmdEntry is one command. A group (path "machine") holds a purpose line and nothing else; its leaves are the
// entries whose path starts with its name and a space. A leaf holds its usage lines (after "bronzewardctl "),
// its notes, the roles that may run it and whether it needs a person signed in, not an automation token.
type cmdEntry struct {
	path     string
	line     string // the purpose, one line: shown in the index (a group shows its leaves instead) and in a group's help
	synopsis string // the usage lines of a leaf
	notes    string
	roles    string // "any", or the role names as a sentence part
	person   bool
	ifMatch  bool   // the leaf takes --if-match: a write to a draft, or one that sends a draft's kept ETag
	not      string // flags the leaf registers and refuses, by name, space separated: help leaves them out
}

// inventoryRoles is the roles line of the four inventory writes: an automation token needs the
// `inventory` permission and author (persistence-api.md §10.3.4); a person needs warden. A role
// includes every role below it, so a roles line names the floor.
const inventoryRoles = "warden (an automation token needs author or publisher and the inventory permission)"

// firstKeyRoles is the roles line of the first-key write: an automation token needs the key right
// for what the supply does (persistence-api.md §3.4); a person needs the role only.
const firstKeyRoles = "warden (an automation token needs author or publisher and the first-key permission for a cluster with no key, or the key-replacement permission to replace one)"

// hiddenReviewNote and hiddenDiffNote say who a hide leaves out of an ordinary read
// (persistence-api.md §3.2.1).
const hiddenReviewNote = "where a warden hid the stored copy behind it, only a warden or an admin gets the configuration and its provenance."

const compareNote = "needs API revision 34. It reads the stored texts only and opens no secret, so same is about the texts and never what the machine receives or runs;\n" +
	"where the machine has an applied release it asks a person who may read the imported configuration, and where a warden hid\nthe stored copy only a warden or an admin gets an answer; with nothing applied the answer is that, to any role."

const hiddenDiffNote = "where a warden hid a stored copy behind the change, only a warden or an admin sees the diff."

// cmdTable lists the groups and leaves in the order of operator-experience.md §4, each group's leaves
// in the order its dispatcher names its verbs.
var cmdTable = []cmdEntry{
	{path: "help", line: "this index, a group's leaves, or one command's flags, notes and roles",
		synopsis: "help [<command>]", roles: "any",
		notes: "help with no argument prints the index; help global prints the global flags and the exit codes;\n" +
			"help <group> lists the group's commands; help <group> <command> is the same text as\n" +
			"bronzewardctl <group> <command> --help."},
	{path: "completion", line: "print the shell completion script for bash, zsh or fish", synopsis: "completion bash|zsh|fish", roles: "any",
		notes: "reads no server and no context. bash: source <(bronzewardctl completion bash). zsh: bronzewardctl completion zsh >\n" +
			"\"${fpath[1]}/_bronzewardctl\". fish: bronzewardctl completion fish | source. The script lists the commands, each group's\n" +
			"commands and each command's flags, as help shows them."},
	{path: "context", line: "the API servers this client knows and the sign-in each uses"},
	{path: "context list", line: "list the contexts", synopsis: "context list", roles: "any", notes: "reads the client's own configuration; no server is asked."},
	{path: "context use", line: "make a context the current one", synopsis: "context use <name>", roles: "any"},
	{path: "context add", line: "add a context", roles: "any",
		synopsis: "context add <name> --server <url> [--certificate-authority <file>] [--automation-token-file <path>]\n" +
			"context add <name> --server <url> --issuer <url> --client-id <id> --audience <aud> [--scopes a,b]\n" +
			"            [--oidc-certificate-authority <file>] [--oidc-token-file <path>]\n" +
			"context add <name> --from <url> [--server <url>] [--certificate-authority <file>] [--scopes a,b]\n" +
			"            [--oidc-certificate-authority <file>] [--oidc-token-file <path>]",
		notes: "--from reads the issuer, audience, CLI client ID and scopes from <url>/bronzeward-client.json."},
	{path: "context remove", line: "remove a context", synopsis: "context remove <name>", roles: "any"},
	{path: "version", line: "this client's version, the server's and its API revision", synopsis: "version", roles: "any",
		notes: "version list lists the versions of a cluster, which are not this client's."},
	{path: "version list", line: "the versions of a cluster", synopsis: "version list --cluster <cluster>", roles: "any",
		notes: "--cluster is a cluster's name or ID. The newest version is first."},
	{path: "version show", line: "one version: what stands at each place and on each machine",
		synopsis: "version show <number|release> --cluster <cluster>", roles: "any",
		notes: "names fragments. No form prints a machine's own text (it can hold a value nobody marked as secret): -o json and yaml\n" +
			"give each document as null, and import-base document shows one."},
	{path: "whoami", line: "the identity, roles and epoch the server sees", synopsis: "whoami", roles: "any",
		notes: "also shows this client's reading of a sign-in."},
	{path: "login", line: "sign in to an oidc context", synopsis: "login [--device]", roles: "any",
		notes: "signs in in this host's browser, or with --device on any device."},
	{path: "logout", line: "remove an oidc context's stored sign-in", synopsis: "logout", roles: "any",
		notes: "also revokes its refresh token."},
	{path: "status", line: "start mode, recovery mode, open drift and unresolved operations", synopsis: "status", roles: "any"},

	{path: "cluster", line: "clusters Bronzeward manages"},
	{path: "cluster list", line: "list the clusters", synopsis: "cluster list", roles: "any"},
	{path: "cluster show", line: "show one cluster", synopsis: "cluster show <cluster>", roles: "any",
		notes: "<cluster> is an identifier or the name of one cluster. Under the table it names the machines that leave a\n" +
			"Kubernetes image to the default of their Talos, which an upgrade of Talos changes."},
	{path: "cluster add", line: "record a cluster", synopsis: "cluster add --name <name> --endpoint <https url> --contract <v1.x> --talos-cluster-id <id>",
		roles: inventoryRoles,
		notes: "--endpoint is the cluster's endpoint, an https URL. --talos-cluster-id is the Talos cluster ID the nodes report, not\n" +
			"Bronzeward's cluster ID (cl_...), which this command prints."},
	{path: "cluster discover", line: "read a cluster, print the commands that record it", roles: "any",
		synopsis: "cluster discover --talosconfig <file> [--talos-context <name>] [--endpoint <host|ip[:port]>]",
		notes: "reads the Talos nodes with your talosconfig and prints the commands that record the cluster; it writes nothing.\n" +
			endpointsNote},
	{path: "cluster first-key", line: "supply or replace a cluster's first key", roles: firstKeyRoles,
		synopsis: "cluster first-key --cluster <cluster> --kind talosconfig|machine-config|secrets-bundle --file <file>\n" +
			"                  --endpoint <ip[:port]> [--talos-context <name>]",
		notes: "--cluster is a cluster's name or ID.\n" +
			"one request, tried at the endpoint before anything is stored; a Ctrl-C while it runs leaves the outcome unknown (exit 3)."},
	{path: "cluster onboard", line: "discover a cluster, record it and its machines, supply its first key, import each machine",
		roles: "warden", person: true, not: "no-wait idempotency-key expect-epoch expect-principal",
		synopsis: "cluster onboard --talosconfig <file> --name <name> --kubernetes-endpoint <https url>|proposed\n" +
			"                [--first-key-kind machine-config|secrets-bundle --first-key-file <file> | --skip-first-key]\n" +
			"                [--talos-context <name>] [--endpoint <host|ip[:port]>] [--staging encrypted|transient]\n" +
			"                [--review] [--no-import] [--machine-address <node ID or hostname>=<ip>]...",
		notes: "discovers the cluster, records it and its machines, supplies its first key (the talosconfig unless --first-key-* names\n" +
			"another document), then imports each machine into one draft. Run it again after a failure: what exists is found, the\n" +
			"first key is supplied again (replacing it), and --skip-first-key skips it.\n" +
			"A member whose own address the command cannot tell from one shared with other members (a\n" +
			"virtual IP), is not recorded until you choose: the command stops before any write and names the addresses it listed.\n" +
			"--machine-address <node ID or hostname>=<ip> chooses one of them, once per such member.\n" +
			endpointsNote},

	{path: "cluster talosconfig", line: "write an administrator talosconfig of a cluster to a file", synopsis: "cluster talosconfig <cluster> --out <file> [--lifetime <duration>]",
		roles: "warden", person: true,
		notes: "<cluster> is an identifier or the name of one cluster. The file holds a private key and gives full Talos administrator access to the\n" +
			"cluster's nodes until it expires; nothing revokes it. It goes to --out, created with mode 0600 and never over another file; the\n" +
			"command prints none of it. --lifetime is a duration such as 8h; without it the server's default, at most 24h. A file whose answer\n" +
			"was lost is not handed out again: run the command again for a new one."},
	{path: "cluster kubeconfig", line: "write an administrator kubeconfig of a cluster to a file", synopsis: "cluster kubeconfig <cluster> --out <file> [--lifetime <duration>]",
		roles: "warden", person: true,
		notes: "<cluster> is an identifier or the name of one cluster. The file holds a private key and gives full Kubernetes administrator access\n" +
			"(system:masters), whatever the cluster's role bindings say, until it expires; nothing revokes it. Its server is the cluster's\n" +
			"recorded endpoint. It goes to --out, created with mode 0600 and never over another file; the command prints none of it.\n" +
			"--lifetime is a duration such as 8h; without it the server's default, at most 24h. A file whose answer was lost is not handed\n" +
			"out again: run the command again for a new one."},
	{path: "cluster delete", line: "delete a cluster and its records", synopsis: "cluster delete <cluster>", roles: "admin", person: true,
		notes: "<cluster> is an identifier or the name of one cluster. Shows what the deletion removes, what stays, the two places in the secret store it\n" +
			"leaves for you to remove and what refuses it now, then asks [y/N]; there is no --yes and nothing is typed back. Bronzeward\n" +
			"removes nothing in the secret store and changes nothing on a machine. Repeat a write whose outcome was unknown exactly with the\n" +
			"command line its block prints, which gives the identifier: the server then answers the record it stored."},
	{path: "cluster deletions", line: "list the clusters that were deleted", synopsis: "cluster deletions [--limit <n>] [--cursor <cursor> | --all]", roles: "any",
		notes: "Reads the record the server keeps of each deletion, in the order they were recorded: the cluster's name, who deleted it, when, its machines,\n" +
			"the number of records that went with it and the places left in the secret store. Needs API revision 36 or later."},
	{path: "cluster deletion", line: "show one deleted cluster's record", synopsis: "cluster deletion <deletion>", roles: "any",
		notes: "<deletion> is the identifier `cluster deletions` prints, or the one `cluster delete` answered. Needs API revision 36 or later."},

	{path: "machine", line: "the machines of a cluster"},
	{path: "machine list", line: "list the machines", synopsis: "machine list [--cluster <cluster>]", roles: "any",
		notes: "--cluster is a cluster's name or ID."},
	{path: "machine show", line: "show one machine", synopsis: "machine show <machine> [--cluster <cluster>]", roles: "any", notes: machineByNameNote},
	{path: "machine timeline", line: "a machine's history", roles: "any",
		synopsis: "machine timeline <machine> [--cluster <cluster>] [--follow] [--limit <n>]",
		notes: machineByNameNote + "\nwith --follow: the newest entries, then each new one as the server records it, read every 5s; Ctrl-C stops it with\n" +
			"exit 130; -o json prints one entry per line, -o yaml one document per entry."},
	{path: "machine observations", line: "what Bronzeward last read from a machine", synopsis: "machine observations <machine> [--cluster <cluster>]", roles: "any", notes: machineByNameNote},
	{path: "machine add", line: "record a machine in a cluster", roles: inventoryRoles,
		synopsis: "machine add --cluster <cluster> (--talos-node-id <id> | --smbios-uuid <uuid>) [--serial <s>]\n" +
			"            --platform metal|container|cloud --talos-endpoint <ip>[:<port>] [--name <name>]",
		notes: "--cluster is a cluster's name or its Bronzeward ID (cl_...), not the Talos cluster ID.\n" +
			"Choose how the machine is recorded: if the node reports an SMBIOS UUID (read it with `talosctl get systeminformation`),\n" +
			"use --smbios-uuid. If it reports none, as a container node does, use --talos-node-id (read it with `talosctl get\n" +
			"nodeidentity`). A machine recorded by node ID must report no SMBIOS UUID, so a node that reports one and is recorded by\n" +
			"node ID is refused later with machine-identity-mismatch. `bronzewardctl cluster discover` prints the right flag for each\n" +
			"machine it reads.\n" +
			"When a write's outcome was unknown, repeat it with the command line its block prints."},
	{path: "machine set-endpoint", line: "change a machine's Talos endpoint", synopsis: "machine set-endpoint <machine> --talos-endpoint <ip>[:<port>] [--cluster <cluster>]",
		roles: inventoryRoles,
		notes: machineByNameNote + "\nrepeat a write whose outcome was unknown with the command line its block prints."},
	{path: "machine rename", line: "name a machine", synopsis: "machine rename <machine> --name <name> [--cluster <cluster>]", roles: inventoryRoles,
		notes: machineByNameNote + "\nrepeat a write whose outcome was unknown with the command line its block prints."},
	{path: "machine freeze", line: "stop new commitments and attempts on a machine", synopsis: "machine freeze <machine> --reason <text> [--cluster <cluster>]",
		roles: "author",
		notes: machineByNameNote + "\na freeze stops new commitments and attempts, not an attempt already recorded, and an adoption can still be recorded."},
	{path: "machine unfreeze", line: "lift a machine's freeze", synopsis: "machine unfreeze <machine> --reason <text> [--cluster <cluster>]", roles: "warden",
		notes: machineByNameNote + "\na server started for recovery, or a scope still pre-restore unaccounted, refuses an unfreeze."},

	{path: "changes", line: "the changes that wait in a cluster"},
	{path: "changes show", line: "the changes that wait, and what each machine would get", roles: "any",
		synopsis: "changes show <cluster> [--machine <machine>]",
		notes: "<cluster> is an identifier or the name of one cluster. It lists the changes that wait, and then asks the server for each machine\n" +
			"of the cluster, one at a time, and prints one line for it; where every change that waits is for one machine, only for those machines.\n" +
			"--machine reads one machine, by its name or its ID (mch_...), and prints each setting of it that a change touches or changes, today\n" +
			"and with the changes. \"Today\" is what the published texts give. It exits 1 where a machine could not\n" +
			"be read, or where the list moved while the machines were read. -o json and -o yaml print {changes, machines} as the server answered,\n" +
			"and with --machine that one answer. It needs API revision 55 or later, comparing a machine 62. What you change in a draft is not listed."},
	{path: "changes undo", line: "take a waiting change away", roles: "author",
		synopsis: "changes undo <cluster> <change> --base <revision>",
		notes: "<change> and <revision> are what changes show prints in CHANGE and REVISION. A change that was written again since is not undone.\n" +
			"-o json and -o yaml print nothing, as the server answers with no body."},

	{path: "config", line: "what each machine gets, and from where"},
	{path: "config set", line: "set one setting, as a change that waits", roles: "author",
		synopsis: "config set <cluster> <setting> <value> (--place all|controlplane|worker | --machine <machine>) [--document <Kind[/name]>] [--base <revision>]",
		notes: "Nothing is sent to a machine: the change waits. <setting> is what the SETTING column of config show prints, and --document what its\n" +
			"DOCUMENT column prints; leave --document out, or give v1alpha1, for the main document. The value is written as YAML: a text that looks\n" +
			"like a number or true takes quotes, such as '\"110\"'. Give it with --file <path|->, in place of <value>, for several lines, or to keep it\n" +
			"out of the shell history; a value that begins with - stands after --. Where a change waits at this setting already, the command is\n" +
			"refused unless --base names that change's revision; the refusal says how to go on. It needs API revision 55 or later."},
	{path: "config unset", line: "remove what a place says of a setting, as a change that waits", roles: "author",
		synopsis: "config unset <cluster> <setting> (--place all|controlplane|worker | --machine <machine>) [--document <Kind[/name]>] [--base <revision>]",
		notes:    "Nothing is sent to a machine: the change waits. The arguments are those of config set, with no value. It needs API revision 58 or later."},
	{path: "config leave-out", line: "leave a setting out at a place, as a change that waits", roles: "author",
		synopsis: "config leave-out <cluster> <setting> (--place all|controlplane|worker | --machine <machine>) [--document <Kind[/name]>] [--base <revision>]",
		notes:    "Nothing is sent to a machine: the change waits. The arguments are those of config set, with no value. It needs API revision 58 or later."},
	{path: "config attach", line: "attach a fragment or a profile at a place, as a change that waits", roles: "author",
		synopsis: "config attach <cluster> (<fragment> | --profile <name>) (--place all|controlplane|worker | --machine <machine>) [--version <n>] [--from cluster|library] [--base <revision>]",
		notes: "Nothing is sent to a machine: the change waits, and changes undo takes it away. It attaches the whole fragment, and every other\n" +
			"version of that name goes from each machine of the place, wherever it stood. <fragment> is a name. With --profile <name> it\n" +
			"attaches a profile, a set of fragments under one name, in place of a fragment. It takes the version that the fragment or profile\n" +
			"holds now; --version takes an older version of a library one, by the number that its history lists, while of the cluster's own only\n" +
			"the version it holds now can be attached. Where the cluster and the library both have the name, --from says which one is meant.\n" +
			"Where a change waits for this fragment or profile at this place already, --base names that change's revision.\n" +
			"It needs API revision 65 or later, and for a profile 69 or later."},
	{path: "config detach", line: "take a fragment or a profile away from a place, as a change that waits", roles: "author",
		synopsis: "config detach <cluster> (<fragment> | --profile <name>) (--place all|controlplane|worker | --machine <machine>) [--from cluster|library] [--base <revision>]",
		notes: "Nothing is sent to a machine: the change waits, and changes undo takes it away. It takes the fragment away from each machine of the\n" +
			"place, wherever it stood there; a version that a profile brings stays. With --profile <name> it takes a profile away from the\n" +
			"machines, with the fragments that only it brings; one that is also attached by itself, or that another profile brings, stays.\n" +
			"changes show with --machine says what one machine would get. The arguments are those of config attach, without the one for a\n" +
			"version. It needs API revision 65 or later, and for a profile 69 or later."},
	{path: "config cards", line: "the network cards of one machine, and what waits for them", roles: "any",
		synopsis: "config cards <cluster> --machine <machine>",
		notes: "One line for each card that a text of the machine or a waiting change names: addresses, gateways, DHCPv4 and what waits. The values\n" +
			"are those of the published texts; a waiting change stands beside them. Below the table stands why a card cannot be changed here, and where another address cannot be added.\n" +
			"A machine's cards are shown only to a person who may read its imported configuration, for which the role author is needed and not\n" +
			"always enough. -o json and -o yaml print the server's answer for the machine and its waiting changes. It needs API revision 67 or later."},
	{path: "config card", line: "set the addresses, gateways and DHCPv4 of one network card, as a change that waits", roles: "author",
		synopsis: "config card <cluster> <card> --machine <machine> (--address <address/prefix>... | --no-address) [--gateway <address>...] --dhcp on|off [--remove <address or gateway>...] [--base <revision>]",
		notes: "Nothing is sent to a machine: the change waits, and changes undo takes it away. The command gives the card whole: give --address once\n" +
			"for each address the card is to have, and --gateway once for each default gateway, at most one for IPv4 and one for IPv6. The other\n" +
			"settings of the card stay, but a default route loses its source address where that address goes. It reads the card first, as the\n" +
			"change that waits gives it where there is one. Where the card has an address or a gateway that you do not give and do not name with\n" +
			"--remove, it sends nothing and prints the command that takes it away, and the command that keeps it where one card can hold both.\n" +
			"Where config cards says that the card cannot be given another address here, it prints no command line when it stops or when the\n" +
			"server refuses the write as stale, and says what to decide. A card that no text and no waiting change names is written as a\n" +
			"new card, and the answer says so. Where a change waits for this card\n" +
			"already, --base names that change's revision. Without it, or with another, the command sends nothing and exits 2, where config set is\n" +
			"refused by the server with exit 1. It needs API revision 67 or later.\n" +
			"From revision 73, where no change of the card waits, the server refuses the write if a publication gave the card something else\n" +
			"since it was read, and the command says what the card has now. A repeat without --base reads the card again before it sends."},
	{path: "config show", line: "each setting of a machine or a place, what gives it and what that beats", roles: "any",
		synopsis: "config show <cluster> [--place all|controlplane|worker | --machine <machine>]",
		notes: "<cluster> is an identifier or the name of one cluster. --place reads what the fragments give all machines, the default, or the\n" +
			"machines of one role. --machine reads what one machine gets, by its name or its ID (mch_...). It reads what is published, with no draft,\n" +
			"and changes nothing. FROM is the text that gives a setting, with any that says the same, and BEATS what that text beats. Where no\n" +
			"single text is named, FROM lists the texts that the answer names. What the answer does not say stands above the table. The\n" +
			"values of a machine's own settings are shown only to a person who may read its imported configuration, for which the role author\n" +
			"is needed and not always enough. A long value is cut; -o yaml prints it whole. --place needs API revision 56 or later, --machine 54."},

	{path: "drift", line: "a machine that no longer reports what Bronzeward applied"},
	{path: "drift show", line: "the open drift of a machine", synopsis: "drift show <machine> [--cluster <cluster>]", roles: "any",
		notes: machineByNameNote + "\nshows its observations, late landing and the choices; the time shown is that of the observation, the API serves no\n" +
			"opening time. There is no ignore command."},
	{path: "drift adopt", line: "adopt the drift into a release", roles: "warden", person: true, ifMatch: true,
		synopsis: "drift adopt <machine> --draft <draft> [--cluster <cluster>] [--review] [--staging encrypted|transient] [--marks]",
		notes: machineByNameNote + "\nimports the machine's configuration as a drift adoption (a warden, a person), publishes it, then creates an\n" +
			"adopt plan. It stops at a pause and prints the rest; it never approves. Its repeat flags\n" +
			"repeat the import, and an unknown later step prints the publish or plan create that repeats it; -o json and yaml print one object with the state of each step instead of the API resources."},
	{path: "drift revert", line: "revert a machine to Desired", synopsis: "drift revert <machine> [--cluster <cluster>]", roles: "publisher", not: "idempotency-key expect-epoch expect-principal",
		notes: machineByNameNote + "\ncreates an apply-config plan of Desired, bound to the open drift record. It reads the machine first and takes no repeat\n" +
			"flag: an unknown outcome prints the plan create that repeats it. A machine with no Applied configuration is pointed at an adopt plan, and nothing is sent."},

	{path: "fragment", line: "configuration fragments"},
	{path: "fragment list", line: "the shared library's fragments", synopsis: "fragment list", roles: "any"},
	{path: "fragment show", line: "show a fragment by name, or a head or revision", synopsis: "fragment show <name> [--document]\nfragment show <head or revision ID>", roles: "any", not: "limit cursor all",
		notes: "with a name: the library's current revision, and its text. --document prints the text alone, for a file to edit."},
	{path: "fragment history", line: "a fragment's revisions", synopsis: "fragment history <head ID>", roles: "any"},
	{path: "fragment save", line: "save a shared fragment in the library", roles: "author (a service: publisher)",
		synopsis: "fragment save <name> --file <path or -> [--contract <vX.Y>] [--base <frv_ ID>] [--profile <name or name=prv_ ID>]...",
		notes: "saves the shared fragment at once: no draft, no cluster, and no machine changes. The text comes from a file, or - for\n" +
			"standard input. --contract is the Talos version the fragment is made for, as a cluster names it (v1.14): the first\n" +
			"revision of a name needs it, and a later one names the same version or leaves it out.\n" + saveBaseNote +
			"--profile saves a library profile with the fragment, all or nothing: its current revision with the new text in place of\n" +
			"the old. Give it once for each profile; a repeat gives <name>=<prv_ ID> as the outcome-unknown block printed it.\n" +
			"fragment save runs on Linux only. " + saveNote},
	{path: "fragment set", line: "set a fragment in a draft", roles: "author",
		synopsis: "fragment set <name> --draft <draft> --layer <layer> --file <path or -> [--declarations <path>]\n" +
			"             [--marks] [--base <frv_ ID>] [--ingest-wait <duration>]",
		ifMatch: true,
		notes: "the document comes from a file, or - for standard input; --marks reads one mark per line from a prompt or standard input\n" +
			"until an empty line. fragment set runs on Linux only. A repeat waits while the first request still ingests, for\n" +
			"--ingest-wait (2m) or the server's claim lease, whichever is longer.\n" + baseNote + draftWrite},
	{path: "fragment rm", line: "take a shared fragment out of the library, or a cluster's own out in a draft", roles: "author (out of the library, a service: publisher)", ifMatch: true,
		synopsis: "fragment rm <name> --base <frv_ ID>\nfragment rm <name> --draft <draft> [--base <frv_ ID>]",
		notes: "without --draft: takes the shared fragment out of the library at once. No machine changes, and clusters that adopted it\n" +
			"and profiles that hold it keep their revision. --base is then required, and -o json and yaml print nothing.\n" +
			"With --draft: removes the cluster's own fragment in that draft.\n" + baseNote + draftWrite},
	{path: "fragment adopt", line: "adopt a shared fragment in a draft", roles: "author", ifMatch: true,
		synopsis: "fragment adopt <name> --draft <draft> [--revision <frv_ ID>] [--following <frv_ ID>]\nfragment adopt <name> --draft <draft> --remove [--following <frv_ ID>]",
		notes: "the draft's cluster takes the shared fragment at --revision, the head's revision when none is given, and prints the machines it\n" +
			"reaches. --remove stops following it, and the cluster loses the name unless it holds its own. " + adoptNote + "\n" + followingNote + draftWrite},
	{path: "fragment detach", line: "copy an adopted fragment into the cluster and stop following it", synopsis: "fragment detach <name> --draft <draft> [--following <frv_ ID>]",
		roles: "author", ifMatch: true, notes: "one step of the draft: the adopted revision becomes the cluster's own fragment of that name.\n" + followingNote + draftWrite},
	{path: "fragment uses", line: "where a shared fragment is used", synopsis: "fragment uses <name> [--behind]", roles: "any",
		notes: "lists the profiles whose current revision holds it, and each cluster with the revision it is on, the shared head's revision,\n" +
			"the release that set it and its machines. --behind lists only what is not on the current revision, everything once it is\n" +
			"taken out. From API revision 61 the server lists the profiles. A cluster that reaches the\n" +
			"name only through an adopted shared profile is listed with that profile under VIA. A page of clusters is --limit, --cursor or --all."},

	{path: "profile", line: "profiles of fragments"},
	{path: "profile list", line: "the shared library's profiles", synopsis: "profile list", roles: "any"},
	{path: "profile show", line: "show a profile by name, or a head or revision", synopsis: "profile show <name, head ID or revision ID>", roles: "any", not: "limit cursor all",
		notes: "with a name: the library's current revision, and what it pins."},
	{path: "profile history", line: "a profile's revisions", synopsis: "profile history <head ID>", roles: "any"},
	{path: "profile save", line: "save a shared profile in the library", roles: "author (a service: publisher)",
		synopsis: "profile save <name> --fragments <name or frv_ ID>[,...] [--base <prv_ ID>]",
		notes: "saves the shared profile at once: no draft, no cluster, and no machine changes. A fragment name pins the revision the\n" +
			"library holds now; a revision ID pins that one, which is the newest or one the profile holds now.\n" + saveBaseNote + saveNote},
	{path: "profile set", line: "set a profile in a draft", roles: "author",
		synopsis: "profile set <name> --draft <draft> --fragments <name or frv_ ID>[,...] [--base <prv_ ID>]",
		ifMatch:  true,
		notes: "a fragment name pins the revision this cluster composes for it: the draft's own or adopted entry, else the cluster's own\n" +
			"head revision, else the revision the cluster adopted.\n" + baseNote + draftWrite},
	{path: "profile rm", line: "take a shared profile out of the library, or a cluster's own out in a draft", roles: "author (out of the library, a service: publisher)", ifMatch: true,
		synopsis: "profile rm <name> --base <prv_ ID>\nprofile rm <name> --draft <draft> [--base <prv_ ID>]",
		notes: "without --draft: takes the shared profile out of the library at once. No machine changes, and clusters that adopted it\n" +
			"keep their revision. --base is then required, and -o json and yaml print nothing.\n" +
			"With --draft: removes the cluster's own profile in that draft.\n" + baseNote + draftWrite},
	{path: "profile adopt", line: "adopt a shared profile in a draft", roles: "author", ifMatch: true,
		synopsis: "profile adopt <name> --draft <draft> [--revision <prv_ ID>] [--following <prv_ ID>]\nprofile adopt <name> --draft <draft> --remove [--following <prv_ ID>]",
		notes: "the draft's cluster takes the shared profile at --revision, the head's revision when none is given, and prints the machines it\n" +
			"reaches. --remove stops following it.\n" + followingNote + draftWrite},
	{path: "profile detach", line: "copy an adopted profile into the cluster and stop following it", synopsis: "profile detach <name> --draft <draft> [--following <prv_ ID>]",
		roles: "author", ifMatch: true, notes: "one step of the draft: the adopted revision becomes the cluster's own profile of that name.\n" +
			"It changes no machine's selection: to take a profile away from machines, use config detach (help config detach).\n" + followingNote + draftWrite},
	{path: "profile uses", line: "where a shared profile is used", synopsis: "profile uses <name> [--behind]", roles: "any",
		notes: "lists each cluster with the revision it is on, the shared head's revision,\n" +
			"the release that set it and its machines. --behind lists only what is not on the current revision, everything once it is\n" +
			"taken out. A page of clusters is --limit, --cursor or --all."},

	{path: "assignment", line: "what configuration each machine is assigned"},
	{path: "assignment show", line: "show an assignment head or revision", synopsis: "assignment show <head or revision ID>", roles: "any", not: "limit cursor all"},
	{path: "assignment history", line: "an assignment's revisions", synopsis: "assignment history <head ID>", roles: "any"},
	{path: "assignment set", line: "assign configuration to a machine in a draft", roles: "author",
		synopsis: "assignment set <machine> --draft <draft> [--cluster <cluster>] [--profiles <name>[,...]]\n" +
			"               [--fragment <layer>=<name>[,...]]... [--base <asr_ ID>]",
		ifMatch: true,
		notes: machineByNameNote + "\nthe layer is global, site, cluster, role, workload or override. --none instead selects nothing, so the machine's\n" +
			"configuration is its import base, with its own name as its hostname where the base sets none (compilation §6.1 decision 2).\n" + baseNote + draftWrite},
	{path: "assignment rm", line: "remove a machine's assignment from a draft", synopsis: "assignment rm <machine> --draft <draft> [--cluster <cluster>] [--base <asr_ ID>]", roles: "author", ifMatch: true, notes: machineByNameNote + "\n" + baseNote + draftWrite},

	{path: "draft", line: "drafts: changes gathered before a publish"},
	{path: "draft list", line: "list the drafts", synopsis: "draft list [--cluster <cluster>]", roles: "any",
		notes: "--cluster is a cluster's name or ID."},
	{path: "draft show", line: "show a draft", synopsis: "draft show <draft>", roles: "any"},
	{path: "draft create", line: "start a draft", synopsis: "draft create --cluster <cluster> --title <title>", roles: "author",
		notes: "--cluster is a cluster's name or ID."},
	{path: "draft discard", line: "discard a draft", synopsis: "draft discard <draft>", roles: "author", ifMatch: true, notes: draftWrite},
	{path: "draft impact", line: "what a draft changes and reaches before it is published", synopsis: "draft impact <draft>", roles: "any",
		notes: "lists, for each fragment or profile entry of the draft, the machines of the draft's cluster that gain, lose or keep a revision,\n" +
			"and the other clusters that stay unchanged. It renders nothing: the configuration appears only after publication."},
	{path: "import", line: "imports of a machine's configuration into a draft"},
	{path: "import start", line: "import a machine's configuration into a draft", roles: "warden", person: true, ifMatch: true,
		synopsis: "import start --machine <machine> --draft <draft> [--cluster <cluster>] [--file <path or ->] [--staging encrypted|transient]\n" +
			"             [--review] [--marks] [--no-wait]",
		notes: "--machine is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.\n" +
			"imports the machine's configuration, or with --file a document, into the draft, sending its kept ETag or --if-match. It\n" +
			"waits until the import pauses for review or ends."},
	{path: "import status", line: "one import's state, or a list", roles: "any",
		synopsis: "import status [<ingestion>]\nimport status [--state <s>] [--machine <machine>] [--cluster <cluster>]",
		notes:    "--machine is a machine's name or its ID (mch_...); --cluster narrows a name two clusters hold.\none import's state, lease and next steps, or a list: --state paused or held finds imports to continue or take over."},
	{path: "import review", line: "read a paused import's staged document", synopsis: "import review <ingestion>", roles: "warden", person: true,
		notes: "only on a terminal, in a pager (space or f forward, b back, q quit) that writes nothing else; then marks from the prompt."},
	{path: "import mark", line: "mark values as secret", synopsis: "import mark <ingestion> [--no-wait]", roles: "warden", person: true,
		notes: "marks values as secret by their paths, one per line from the prompt or standard input, never an argument. It waits until the\n" +
			"import pauses again."},
	{path: "import continue", line: "continue an import paused for review", synopsis: "import continue <ingestion> [--no-wait]", roles: "warden", person: true,
		notes: "waits until the import pauses again or ends."},
	{path: "import takeover", line: "take over an import whose lease lapsed", synopsis: "import takeover <ingestion> [--no-wait]", roles: "warden", person: true,
		notes: "waits until the import pauses again or ends."},
	{path: "import abandon", line: "abandon an import", synopsis: "import abandon <ingestion>", roles: "warden", person: true},
	{path: "import-base", line: "the stored configuration an import started from"},
	{path: "import-base document", line: "the stored document of an import base", synopsis: "import-base document <import base revision>",
		roles: "author", person: true,
		notes: "any author may read it for an import read from a node; for a file import only the author who made it and continued its\n" +
			"review. Once the copy is hidden, the reader also needs the warden role. Only on a terminal, in the same pager as\n" +
			"import review; no marks prompt."},

	{path: "import-base thin", line: "write a thinner import base of a machine into a draft", roles: "warden", person: true, ifMatch: true,
		synopsis: "import-base thin <machine> --draft <draft> [--cluster <cluster>] --remove <path>...",
		notes: machineByNameNote + "\nstarts from the imported configuration of the machine's applied release and removes each --remove place, a whole document\n" +
			"(doc[1]) or a key of a mapping (doc[0]/machine/network), one to 256 times, written as in compilation §2.2 with ~1 for a / in a key.\n" +
			"A key that holds a secret reference, or a place inside a list, is refused. The paths are not stored or logged by the server or this\n" +
			"command; a shell may keep them in its history. The thinned configuration takes effect when a release that carries it is applied;\n" +
			"if another imported configuration is applied before you publish, publishing is refused and the thinning is written again. It needs API\n" +
			"revision 37. From API revision 52, later releases of the machine keep a published thinning, applied or not, until another\n" +
			"imported configuration replaces it.\n" +
			"The write sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft changed since, it saves\n" +
			"nothing and says so. This write takes warden, not author; repeat one with the outcome-unknown block's flags, --if-match included."},
	{path: "import-base hide", line: "hide the stored copy of an import base", synopsis: "import-base hide <import base revision> --reason <text>",
		roles: "warden", person: true,
		notes: "for a stored copy in which a secret value was found: only a warden or an admin reads it afterwards, and the releases and\n" +
			"plan diffs compiled from it. The value stays stored: rotate it. The reason must never hold the value. Nothing removes a hide."},

	{path: "proposal", line: "shared settings the machines of a cluster repeat"},
	{path: "proposal list", line: "list the settings the machines of a cluster repeat", synopsis: "proposal list --cluster <cluster>", roles: "author", person: true,
		notes: "needs API revision 39. Compares the stored imported configurations of the cluster's machines and offers shared fragments for what repeats,\n" +
			"with each machine's projected verdict: texts only, never what a machine receives or runs. It prints no document and no differences\n" +
			"member, -o json and yaml included, so a pipe holds no text of any base; a machine whose settings differ shows \"see proposal show\"."},
	{path: "proposal show", line: "show the text of a proposal", synopsis: "proposal show <proposal> --cluster <cluster>", roles: "author", person: true,
		notes: "shows the settings the proposal moves as text, the machines it covers and those it leaves out, with the places that differ, through\n" +
			"the pager of import review, only when standard input and output are a terminal. It has no -o form and takes neither --no-input nor\n" +
			"--token-stdin. Accepting makes the settings a fragment that everyone who can read fragments can read: read them first."},
	{path: "proposal accept", line: "put proposals into a draft as shared fragments", roles: "warden", person: true, ifMatch: true,
		synopsis: "proposal accept <proposal>[=<fragment name>]... --cluster <cluster> [--draft <draft>]",
		notes: "reads the proposals again, shows each one named (one to three) in the pager, prints what accepting does and asks Accept them? [y/N]:\n" +
			"only y or yes sends. There is no --yes, and --no-input refuses. The proposals go into --draft, else the cluster's one open draft with no entry,\n" +
			"else a new draft of the cluster. Nothing is published and nothing reaches a machine until the draft is published and a plan is approved.\n" +
			"A repeat of an unknown outcome gives the machines of each proposal and what the outcome-unknown block printed:\n" +
			"proposal accept <proposal>[=<fragment name>]@<machine>,<machine>... --cluster <cluster ID> --draft <draft> --fingerprint <value>\n" +
			"--idempotency-key <key> --expect-epoch <epoch> --expect-principal <principal> --if-match <etag>; it reads no proposal and asks nothing."},

	{path: "publish", line: "publish a draft as a release", synopsis: "publish <draft> [--no-wait]", roles: "publisher", ifMatch: true,
		notes: "sends the draft's kept ETag or --if-match, waits for the publication and names the release and each machine's plan create\n" +
			"command. Nothing is sent to any machine."},
	{path: "release", line: "releases: published configuration"},
	{path: "release list", line: "list the releases", synopsis: "release list [--cluster <cluster>] [--draft <draft>]", roles: "any",
		notes: "--cluster is a cluster's name or ID."},
	{path: "release show", line: "show a release", synopsis: "release show <release>", roles: "any"},
	{path: "release review", line: "a machine's rendered, redacted configuration in a release", synopsis: "release review <release> <machine> [--cluster <cluster>]", roles: "any",
		notes: machineByNameNote + "\n" + hiddenReviewNote},
	{path: "release compare", line: "whether a release composes the same configuration as the one applied to a machine", synopsis: "release compare <release> <machine> [--cluster <cluster>]", roles: "any",
		notes: machineByNameNote + "\n" + compareNote},
	{path: "release provenance", line: "the secret references a machine's configuration was built from", synopsis: "release provenance <release> <machine> [--cluster <cluster>]", roles: "any",
		notes: machineByNameNote + "\n" + hiddenReviewNote},

	{path: "plan", line: "plans: what to send to a machine"},
	{path: "plan list", line: "list the plans", synopsis: "plan list [--state <s>] [--machine <machine>] [--cluster <cluster>]", roles: "any",
		notes: "--machine is a machine's name or its ID (mch_...); --cluster narrows a name two clusters hold."},
	{path: "plan show", line: "show a plan, its evidence and what can be done next", synopsis: "plan show <plan>", roles: "any", notes: hiddenDiffNote},
	{path: "plan create", line: "create a plan for a machine", roles: "publisher",
		synopsis: "plan create --release <release> --machine <machine> [--cluster <cluster>] --operation apply-config|adopt [--mode no-reboot]\n" +
			"            [--expires-in <d>] [--max-observation-age <d>] [--check-validity <d>]\n" +
			"            [--transport-deadline <d>] [--verification-deadline <d>] [--max-attempts <n>]",
		notes: machineByNameNote + "\n" +
			"a duration is in whole seconds, such as 90s or 24h; an omitted value takes the server's default. An adopt plan takes no\n" +
			"mode, deadline or attempt limit. The plan is not approved and nothing runs until a warden approves it and, for\n" +
			"apply-config, starts its apply, unless a standing approval rule fits it: the rule then approves it as it is made, and\n" +
			"the controller acts on it when its gates allow.\n" +
			hiddenDiffNote},
	{path: "plan cancel", line: "cancel a plan", synopsis: "plan cancel <plan> --reason <text>", roles: "publisher (its own plan), else warden",
		notes: "a cancelled plan cannot be committed; a committed plan's operation ends only while no attempt is recorded, and an attempt\n" +
			"already recorded is not stopped."},
	{path: "plan apply", line: "start the apply of an approved plan", synopsis: "plan apply <plan> [--from <time> --until <time>]", roles: "warden", person: true,
		notes: "prints the plan on standard error, then asks Start the apply? [y/N] and sends only on y or yes, on the terminal or as one\n" +
			"line of standard input. Enter, n and the end of input send nothing. There is no --yes, and --no-input refuses. A plan a\n" +
			"person approved is sent only once its apply is started; a standing rule's approval and an adopt plan need no start. It\n" +
			"does not wait for the operation. --from and --until, given together, give the start a window: the controller commits the plan\n" +
			"only inside it; a send begun just before the end can finish after it, and a busy controller can miss the whole window. Each is RFC 3339 or a date and time of day in this machine's time zone (2026-12-20 02:00); the question shows\n" +
			"both local time and UTC. The window ends in the future and by the plan's expiry. A window cannot be changed: to change one that\n" +
			"has not opened, revoke the plan's approval first (approval revoke), then make, approve and start a new plan; otherwise the old\n" +
			"plan is still eligible for commitment when its window opens. A plan the controller did not commit before its window passed is not committed."},
	{path: "apply", line: "apply a release to the machines you choose", synopsis: "apply <release> (--machine <a,b> | --all) [--diff] [--from <time> --until <time>]", roles: "warden", person: true,
		notes: "makes one apply-config plan for each machine chosen, by name or ID, or --all of the release's machines, prints each machine with\n" +
			"its role, profiles and plan expiry, and with --diff each plan's change, on standard error, then asks Approve and start them? [y/N]\n" +
			"and approves and starts every plan listed only on y or yes; a plan approved already that waits for its start is only started.\n" +
			"A plan whose change cannot be read, that is withheld, or that overwrites a drifted configuration is left out. Enter, n and the\n" +
			"end of input send no approval and no apply start, and cancel the plans this command made and nobody approved meanwhile; a plan somebody else prepared is never cancelled here. A Ctrl-C at\n" +
			"the question leaves the plans to expire at the time each shows. A machine already applied, frozen, in drift, in an operation or with\n" +
			"another operation's plan waiting is left out with its reason.\n" +
			"There is no --yes, --no-input refuses, and -o json and -o yaml are not offered. It does not wait for the operations.\n" +
			"--from and --until, given together, give every start the same window, as plan apply does: the controller commits each plan only inside it."},
	{path: "approve", line: "approve a plan, or the plans of several clusters in one act", synopsis: "approve (<plan>... | --cluster <a,b> | --all) [--start [--from <time> --until <time>]] [--together]", roles: "warden", person: true,
		notes: "prints the plan and the predicted self-approval on standard error, then asks Approve it? [y/N] and sends only on y or yes,\n" +
			"on the terminal or as one line of standard input. Enter, n and the end of input send nothing. There is no --yes, and\n" +
			"--no-input refuses. An approval starts no operation, so approve does not wait. A plan for a machine's configuration is\n" +
			"sent only once a warden also starts its apply, with plan apply.\n" +
			"Several plans, --cluster (the proposed plans of those clusters, by name or ID) or --all (those of every cluster where you hold warden)\n" +
			"are shown together, each with its self-approval prediction, then approved in one act with one approval each: all or none. A plan whose\n" +
			"change is hidden or withheld is left out with its reason. Only the plans shown are approved; one that can no longer be approved is named in the refusal and none is approved.\n" +
			"--start also starts each approved plan's apply, one request each, after the approval. With --start, --from and --until, given together,\n" +
			"give every start the same window, as plan apply does: the controller commits each plan only inside it. They are refused without --start.\n" +
			"--together sends even one plan as an act of its own, as several plans are: the line that repeats a lost act carries it."},
	{path: "approval", line: "approvals of plans"},
	{path: "approval show", line: "show an approval", synopsis: "approval show <approval>", roles: "any"},
	{path: "approval revoke", line: "revoke an approval", synopsis: "approval revoke <approval> --reason <text>", roles: "warden",
		notes: "a revocation ends an uncommitted approval and undoes no commitment; an attempt already recorded is not stopped."},
	{path: "rule", line: "standing approval rules: what may be approved with no person looking"},
	{path: "rule list", line: "list the standing approval rules", synopsis: "rule list [--cluster <cluster>] [--state active|expired|revoked|earlier-epoch]",
		roles: "any",
		notes: "--cluster is a cluster's name or ID. One page unless --all."},
	{path: "rule show", line: "show a standing approval rule", synopsis: "rule show <rule>", roles: "any",
		notes: "<rule> is a rule's ID (rul_...), which rule list prints."},
	{path: "rule create", line: "write a standing approval rule", roles: "warden", person: true,
		synopsis: "rule create --cluster <cluster> --operation adopt|apply-config (--all-workers | --machine <a,b>)\n" +
			"                 (--composed-by <machine,...>|all | [--profile <name or prv_ ID>]... [--fragment <name or frv_ ID>]...)\n" +
			"                 [--release <release>] [--expires-in <d>]\n" +
			"                 [--window-from HH:MM --window-until HH:MM --window-zone <zone>] --reason <text>",
		notes: "--cluster and --machine are names or IDs; a rule names machines that read worker only.\n" +
			"--composed-by takes everything the release composes for those machines, profile pins included; all is every machine the\n" +
			"rule is for. --profile and --fragment take the name the release composes for the chosen machines, or a revision's ID;\n" +
			"--profile adds no pins. The release is the cluster's newest unless --release. --expires-in is 168h unless given, at most\n" +
			"720h. Prints the content and what the rule will approve on standard error, then asks Write it? [y/N] and writes only on\n" +
			"y or yes. There is no --yes, and --no-input refuses. A repeat of an unknown outcome gives everything by identifier, as\n" +
			"printed. --window-from, --window-until and --window-zone, given together, give an apply-config rule a daily window: a time\n" +
			"of day each, HH:MM, on the wall clock of a time zone as the server's database spells it (Europe/Brussels); an until before\n" +
			"the from crosses midnight. The controller commits the plans the rule approves only inside it, and a send begun just before\n" +
			"the end can finish after it. With none, the rule sends at once. A window cannot be changed: revoke the rule and write another."},
	{path: "rule revoke", line: "revoke a standing approval rule", synopsis: "rule revoke <rule> --reason <text>", roles: "warden", person: true,
		notes: "shows the rule and what its end records on standard error, then asks Revoke it? [y/N] and sends only on y or yes. There\n" +
			"is no --yes, and --no-input refuses. A rule that already has an end is not revoked again."},

	{path: "operation", line: "operations: what a plan did"},
	{path: "operation list", line: "list the operations", synopsis: "operation list [--plan <id>] [--machine <machine>] [--cluster <cluster>] [--state <s>] [--kind <k>]", roles: "any",
		notes: "--machine is a machine's name or its ID (mch_...); --cluster narrows a name two clusters hold."},
	{path: "operation show", line: "show an operation", synopsis: "operation show <operation>", roles: "any"},
	{path: "operation watch", line: "follow an operation until it ends", synopsis: "operation watch <operation> [--timeout <d>]", roles: "any",
		notes: "prints one line per event until the operation ends, then its outcome; it goes on past unresolved. --timeout (30m) ends the\n" +
			"watch, not the operation, with exit 5; Ctrl-C stops only the watch, with exit 130."},
	{path: "act", line: "the audit record"},
	{path: "act list", line: "list the audit record", synopsis: "act list", roles: "any"},

	{path: "recovery", line: "recovery after a restore"},
	{path: "recovery status", line: "the epoch, recovery mode, entry and exit, and each scope's next step", synopsis: "recovery status", roles: "any"},
	{path: "recovery enter", line: "enter recovery", roles: "admin", person: true, not: "expect-epoch",
		synopsis: "recovery enter --restored family=<f>,backup=<id>,taken-at=<time> [--restored ...]\n" +
			"               --stopped-at <time> --reason <text>",
		notes: "on a server started for recovery; sent only after a y. A repeat of an unknown outcome takes --idempotency-key\n" +
			"and --expect-principal, no epoch. Times are RFC 3339."},
	{path: "recovery exit", line: "leave recovery", synopsis: "recovery exit [--fact name=value]...", roles: "admin", person: true,
		notes: "once every scope is released."},
	{path: "recovery scope-account", line: "account every unaccounted attempt of a machine after a restore", roles: "admin", person: true,
		synopsis: "recovery scope-account <machine> --start <observation> --end <observation> [--explanation <text>] [--cluster <cluster>]",
		notes:    machineByNameNote + "\nshows the window and the risk, and is sent only when y is answered to the question that names the machine."},
	{path: "recovery account", line: "account one attempt whose response was lost", roles: "admin", person: true,
		synopsis: "recovery account <operation> <attempt> --start <observation> --end <observation> [--explanation <text>]",
		notes:    "the same window, risk and question as scope-account."},
	{path: "recovery takeover", line: "make the serving controller own an operation", synopsis: "recovery takeover <operation> --reason <text>",
		roles: "admin", person: true,
		notes: "makes the serving controller the owner of a non-terminal operation; sends nothing to the node. A repeat of an unknown\n" +
			"outcome also takes --generation as printed."},
	{path: "recovery resolve", line: "end an unresolved operation that has no attempt", synopsis: "recovery resolve <operation> --reason <text>",
		roles: "admin", person: true,
		notes: "ends an unresolved operation with no attempt as cancelled and records no remote outcome. A repeat of an unknown outcome\n" +
			"sends the same body without the state checks."},
	{path: "recovery mark", line: "record what the evidence supports for a machine", synopsis: "recovery mark <machine> [--fact name=value]... [--cluster <cluster>]",
		roles: "admin", person: true, notes: machineByNameNote + "\nrecords the state the evidence supports: ready, blocked or unresolved."},
	{path: "recovery release", line: "release a ready scope", synopsis: "recovery release <machine> [--fact name=value]... [--cluster <cluster>]",
		roles: "admin", person: true, notes: machineByNameNote + "\na release is not an approval."},
	{path: "identity", line: "identities of people and services"},
	{path: "identity revoke", line: "revoke an identity", roles: "admin", person: true,
		synopsis: "identity revoke (--identity <id> | --iss <iss> --sub <sub>) --reason <text>",
		notes:    "permanent; names the identity (or the subject and its issuer), then sends only after a y."},

	{path: "grant", line: "roles given to people, on the whole installation or on named clusters"},
	{path: "grant list", line: "list the grants with their state", roles: "viewer",
		synopsis: "grant list [--state active|revoked|subject-revoked|earlier-epoch]",
		notes:    "needs viewer on the whole installation. One page unless --all."},
	{path: "grant show", line: "show one grant", synopsis: "grant show <grant>", roles: "viewer",
		notes: "needs viewer on the whole installation. <grant> is a grant's ID (grt_...), which grant list prints."},
	{path: "grant create", line: "grant a role to a person", roles: "admin", person: true,
		synopsis: "grant create --iss <iss> --sub <sub> --role viewer|author|publisher|warden|admin\n" +
			"                  (--installation | --cluster <cluster> [--cluster <cluster>]...) --reason <text>",
		notes: "the person is named by their issuer and subject, which whoami shows them; they need not have signed in.\n" +
			"--cluster is a cluster's name or ID, once per cluster; admin takes --installation only.\n" +
			"Prints what will be granted on standard error, then asks Grant it? [y/N] and sends only on y or yes. There is\n" +
			"no --yes, and --no-input refuses."},
	{path: "grant revoke", line: "revoke a grant", synopsis: "grant revoke <grant> --reason <text>", roles: "admin", person: true,
		notes: "shows the grant and what its end records on standard error, then asks Revoke it? [y/N] and sends only on y or\n" +
			"yes. There is no --yes, and --no-input refuses. Revoking a warden or admin grant also ends the standing approval\n" +
			"rules that person wrote on the clusters it covered."},
}

// saveBaseNote and saveNote are the notes of the leaves that save in the library (§3.1.3).
const saveBaseNote = "--base is the revision ID you read, as `show <name>` or the last save printed it. Leave it out for a new name and for\n" +
	"one taken out. A save that names another revision is refused, so what another person saved is not overwritten.\n"

const saveNote = "Saving takes author on the whole installation, and a service takes publisher there; repeat a save with the\n" +
	"outcome-unknown block's flags."

// adoptNote is the note of the adopt leaves on what an adoption does not move.
const adoptNote = "A profile of this cluster that pins the name keeps its pin: set it again to use the new revision."

// baseNote is the note of the leaves that write a draft entry (§3.1, baseRevision).
const baseNote = "--base is the revision ID whose content you read, the current one show printed for the head. It is required where the\n" +
	"write would be the draft's first of that name or machine and something is published\n" +
	"there; leave it out where nothing is. A write that names another revision, or none where one is needed, is refused,\n" +
	"so a change published since you read is not overwritten; the refusal names the head.\n"

// followingNote is the note of the leaves that write over the cluster's adoption of a shared name
// (§3.1.1, adoptedRevision).
const followingNote = "--following is the revision ID of the shared name that this cluster follows, as `uses` prints it in the\n" +
	"cluster's row with - under VIA; leave it out where the whole `uses <name>` list has no such row. It must be the\n" +
	"revision the cluster holds now: a write that names another one, or none where one is held, is refused, so an\n" +
	"adoption changed since you read it is not replaced; the refusal names the shared head.\n"

// draftWrite is the note of every leaf that writes to a draft.
const draftWrite = "A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft\n" +
	"changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,\n" +
	"--if-match included."

// globalTopic is what `help global` prints: the flags every command takes and the exit codes. It moved
// here from the usage text, word for word.
const globalTopic = `global flags, before or after the command:
  --context <name>      else BRONZEWARD_CONTEXT, else the current context
  -o table|json|yaml    json and yaml print the API resource unchanged, but for drift adopt, which
                        prints one object for its steps; fragment uses, which joins two answers; and fragment list
                        and profile list, which keep the library's items only
  --token-file <path>   the automation token, from an owner-only file; else the context's
                        automation.tokenFile, else the path in BRONZEWARD_TOKEN_FILE
  --token-stdin         the automation token, from standard input
  --no-input            never prompt
  -v                    name a proxy a request goes through

a write whose outcome is unknown (exit 3) prints the command line that repeats it, or that carries a
composite on, unless a value holds a control or direction character.

fragment list and profile list read every page and take no page flags. Other lists, timeline,
observations and history read one page: --limit <n>, --cursor <next>; --all reads every
page, which -o json and yaml print as one {"items": [...]}; the draft and release filters apply to the items read.

exit codes: 0 success; 1 refused or failed; 2 usage error, refused repeat or approval not
confirmed; 3 outcome unknown, or an import's lease lapsed while its operation runs;
4 a waited-for operation ended failed, rejected or cancelled; 5 operation watch's --timeout
ended with the operation not ended; 6 the output cannot be written (a full disk, say), unless
a code above applies or the server refused the request (1); 130 a read command or operation watch stopped by Ctrl-C`

// lookup is the table entry for a command path, or nil.
func lookup(path string) *cmdEntry {
	for i := range cmdTable {
		if cmdTable[i].path == path {
			return &cmdTable[i]
		}
	}
	return nil
}

// verbsOf is the leaves of a group, in table order: the verbs its dispatcher accepts.
func verbsOf(group string) []string {
	var verbs []string
	for _, x := range cmdTable {
		if rest, ok := strings.CutPrefix(x.path, group+" "); ok && !strings.Contains(rest, " ") {
			verbs = append(verbs, rest)
		}
	}
	return verbs
}

// topLevel is the names the client takes first, in table order: a group, or a leaf with no group.
func topLevel() []string {
	var names []string
	for _, x := range cmdTable {
		if !strings.Contains(x.path, " ") {
			names = append(names, x.path)
		}
	}
	return names
}

const helpFooter = "Run bronzewardctl help <command> for a command's flags, notes and roles, and bronzewardctl help global for the global flags and the exit codes."

// indexText is the index: the usage line, then one line per top-level command, a group with its leaves
// on that line, no flags.
func indexText() string {
	var b strings.Builder
	b.WriteString("usage: bronzewardctl [global flags] <command> [arguments]\n\ncommands:\n")
	for _, name := range topLevel() {
		x := lookup(name)
		what := x.line
		switch verbs := verbsOf(name); {
		case len(verbs) == 0:
		case x.synopsis == "":
			what = strings.Join(verbs, ", ")
		default: // a command that also holds verbs says what each is, after its own line
			for _, v := range verbs {
				what += "; " + name + " " + v + ": " + lookup(name+" "+v).line
			}
		}
		b.WriteString("  " + pad(name, 13) + what + "\n")
	}
	b.WriteString(helpFooter)
	return b.String()
}

func pad(s string, n int) string {
	if len(s) >= n {
		return s + " "
	}
	return s + strings.Repeat(" ", n-len(s))
}

// groupText is the help of a group: its leaves, one line each.
func groupText(group string) string {
	var b strings.Builder
	b.WriteString("usage: bronzewardctl [global flags] " + group + " <command> [arguments]\n\n" + lookup(group).line + "\n\n")
	for _, v := range verbsOf(group) {
		b.WriteString("  " + pad(group+" "+v, 28) + lookup(group+" "+v).line + "\n")
	}
	b.WriteString("\nRun bronzewardctl help " + group + " <command> for a command's flags, notes and roles.")
	return b.String()
}

// leafText is the help of a leaf: its usage lines, notes, roles and, from the flag set the leaf built in
// parse (nil when none was read), its flags. The global flags every set carries are left out.
func leafText(x *cmdEntry, fs *flag.FlagSet) string {
	var b strings.Builder
	for i, l := range strings.Split(x.synopsis, "\n") {
		switch {
		case i == 0:
			b.WriteString("usage: bronzewardctl " + l + "\n")
		case strings.HasPrefix(l, " "): // the continuation of the line above
			b.WriteString(strings.Repeat(" ", 21) + strings.TrimLeft(l, " ") + "\n")
		default:
			b.WriteString("       bronzewardctl " + l + "\n")
		}
	}
	b.WriteString("\n" + x.line + ".\n")
	if x.notes != "" {
		b.WriteString("\n" + x.notes + "\n")
	}
	b.WriteString("\nRoles: " + x.roles + ".")
	if x.person {
		b.WriteString(" Needs a person signed in, not an automation token.")
	}
	b.WriteString("\n")
	if names := leafFlags(x, fs); len(names) > 0 {
		b.WriteString("\nFlags: " + strings.Join(names, ", ") + "\n")
	}
	b.WriteString("\nGlobal flags and exit codes: bronzewardctl help global.")
	return b.String()
}

// globalFlags are the flags parse adds to every flag set.
var globalFlags = []string{"context", "o", "token-file", "token-stdin", "no-input", "v"}

// visibleFlags are the flags a flag set holds that the leaf takes: not a global one, not one the entry hides.
func visibleFlags(x *cmdEntry, fs *flag.FlagSet) []*flag.Flag {
	if fs == nil {
		return nil
	}
	var shown []*flag.Flag
	fs.VisitAll(func(f *flag.Flag) {
		if !slices.Contains(globalFlags, f.Name) && !slices.Contains(strings.Fields(x.not), f.Name) && (f.Name != "if-match" || x.ifMatch) {
			shown = append(shown, f)
		}
	})
	return shown
}

// leafFlags are those flags, as they are written in help.
func leafFlags(x *cmdEntry, fs *flag.FlagSet) []string {
	var names []string
	for _, f := range visibleFlags(x, fs) {
		names = append(names, "--"+f.Name)
	}
	return names
}
