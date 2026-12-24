-- 0001 schema (persistence-api.md §3, §11). Bronzeward is unreleased: until a first release the
-- schema is this one migration, edited in place, and a database migrated from an earlier version of
-- it is refused at startup and recreated (§11 rules 2 and 6). Tables are created in dependency
-- order; the two cycles, a draft and the release that published it, and an operation and the plan
-- it executes, are each closed by an ALTER after the later table.

-- An immutable table refuses UPDATE, DELETE and TRUNCATE (§3, choice §17.3), with SQLSTATE BW001
-- so a test can tell this refusal from any other error. The one exception is a cluster's deletion
-- (§3.6): a transaction that set bronzeward.deleting_cluster may DELETE that cluster's rows, in the
-- tables whose trigger carries the SQL expression that yields a row's cluster from OLD ($1). The
-- expressions are at the end of this file.
CREATE FUNCTION refuse_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  deleting text := current_setting('bronzeward.deleting_cluster', true);
  owner text;
BEGIN
  IF TG_OP = 'DELETE' AND TG_NARGS = 1 AND deleting <> '' THEN
    EXECUTE 'SELECT ' || TG_ARGV[0] INTO owner USING OLD;
    IF owner = deleting THEN
      RETURN OLD;
    END IF;
  END IF;
  RAISE EXCEPTION 'table % is immutable: % refused', TG_TABLE_NAME, TG_OP USING ERRCODE = 'BW001';
END
$$;

-- Every immutable table is made so by this call, after the statement that creates it.
CREATE PROCEDURE make_immutable(t regclass) LANGUAGE plpgsql AS $$
BEGIN
  EXECUTE format('CREATE TRIGGER immutable_rows BEFORE UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION refuse_mutation()', t);
  EXECUTE format('CREATE TRIGGER immutable_truncate BEFORE TRUNCATE ON %s FOR EACH STATEMENT EXECUTE FUNCTION refuse_mutation()', t);
END
$$;

CALL make_immutable('schema_migrations');

-- Authentication (§10) -----------------------------------------------------------------------

-- A human is (iss, sub), created on first admitted use (§10); a service identity has a name and a
-- responsible human (§10.2, choice §17.18) and is created by the token tool. No principal row
-- stores roles: a human's come from each token's mapped groups and from stored grants (§10.6), a
-- service identity's from its token row. revoked is set once,
-- by identity revocation (§10.4, T5c). display is a human's display name, from the claim of its own
-- access token (§10, choice §17.40); it is kept nowhere else and goes with the row.
CREATE TABLE principal (
  id          text PRIMARY KEY CHECK (id ~ '^idn_[a-z2-7]{26}$'),
  kind        text NOT NULL CHECK (kind IN ('human', 'service')),
  iss         text,
  sub         text,
  name        text,
  display     text CHECK (display IS NULL OR (kind = 'human' AND display <> '')),
  responsible text,
  -- The responsible principal must be a human: the key below names its kind, as act's does.
  responsible_kind text GENERATED ALWAYS AS (CASE WHEN responsible IS NOT NULL THEN 'human' END) STORED,
  created_at  timestamptz NOT NULL,
  revoked     boolean NOT NULL DEFAULT false,
  UNIQUE (id, kind),
  FOREIGN KEY (responsible, responsible_kind) REFERENCES principal (id, kind),
  -- IS NOT NULL is spelled out: a CHECK passes when its expression is NULL.
  CHECK ((kind = 'human' AND iss IS NOT NULL AND sub IS NOT NULL AND iss <> '' AND sub <> ''
          AND name IS NULL AND responsible IS NULL)
      OR (kind = 'service' AND iss IS NULL AND sub IS NULL AND name IS NOT NULL AND name <> ''
          AND responsible IS NOT NULL))
);
-- The arbiter of §10's INSERT ... ON CONFLICT (iss, sub) DO NOTHING. Service rows have NULL
-- iss and sub, which never conflict.
CREATE UNIQUE INDEX principal_human ON principal (iss, sub);
CREATE UNIQUE INDEX principal_service_name ON principal (name);

-- Installation (§11, §12.1) ------------------------------------------------------------------

-- One row per epoch (§12.1): the installation's, then one per recovery-mode entry. entered_by
-- and reason are NULL for the installation epoch, and given for every entry.
CREATE TABLE recovery_epoch (
  epoch      text PRIMARY KEY CHECK (epoch ~ '^ep_[a-z2-7]{26}$'),
  entered_at timestamptz NOT NULL,
  entered_by text REFERENCES principal (id),
  reason     text CHECK (btrim(reason) <> '' AND octet_length(reason) <= 1024),
  -- When every pre-restoration instance was stopped, or established as stopped (execution and
  -- recovery §7.3 step 1): the stop the post-restore accounting decision counts its floor from.
  stopped_at timestamptz CHECK (stopped_at <= entered_at),
  CHECK ((entered_by IS NULL) = (reason IS NULL) AND (entered_by IS NULL) = (stopped_at IS NULL))
);
CALL make_immutable('recovery_epoch');

-- The backups an entry names as restored (§12.1): each family at most once, with the backup's
-- identity and the time it was taken, so that design §7.7's pairing duties can be checked.
CREATE TABLE recovery_restore (
  epoch    text NOT NULL REFERENCES recovery_epoch (epoch),
  family   text NOT NULL CHECK (family IN ('database', 'provider', 'credential-store')),
  backup   text NOT NULL CHECK (btrim(backup) <> '' AND octet_length(backup) <= 256 AND backup !~ '[[:cntrl:]]'),
  taken_at timestamptz NOT NULL,
  PRIMARY KEY (epoch, family)
);
CALL make_immutable('recovery_restore');

-- The single installation row (§12.1): the current epoch, recovery mode, the schema version.
CREATE TABLE installation_state (
  singleton      boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  epoch          text NOT NULL REFERENCES recovery_epoch (epoch),
  recovery_mode  boolean NOT NULL DEFAULT false,
  schema_version integer NOT NULL
);

-- The lowest program schema version the database still admits (§11 rule 7), written only by
-- migrate. Its own row: every new connection reads it, and raising it must not wait for the
-- transactions that hold the installation row FOR SHARE, so that a cut-off server's session can be
-- ended.
CREATE TABLE schema_floor (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  floor     integer NOT NULL
);

-- Only SHA-256 of the secret is stored (§10.2). Automation never holds warden or admin (§10.3.4;
-- design §13.7 item 2). Expiry is at most 90 days: 2160 hours, not '90 days',
-- so a DST change cannot make the bound differ from the tool's. permissions are the separate
-- rights of §10.3.1: none by default, never a role, and a token still names at least one role.
CREATE TABLE automation_token (
  id            text PRIMARY KEY CHECK (id ~ '^tok_[a-z2-7]{26}$'),
  -- Issuance order. Tokens are inserted under the principal lock, so seq follows the order in
  -- which an identity's tokens replaced each other; issued_at (a transaction's start) need not.
  seq           bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
  owner         text NOT NULL,
  -- Only a service identity holds a token: the key below names its kind.
  owner_kind    text NOT NULL GENERATED ALWAYS AS ('service') STORED,
  secret_sha256 bytea NOT NULL CHECK (length(secret_sha256) = 32),
  roles         text[] NOT NULL CHECK (cardinality(roles) > 0
                  AND roles <@ ARRAY['viewer', 'author', 'publisher']::text[]),
  permissions   text[] NOT NULL DEFAULT '{}'
                  CHECK (permissions <@ ARRAY['inventory', 'first-key', 'key-replacement']::text[]),
  epoch         text NOT NULL REFERENCES recovery_epoch (epoch),
  issued_at     timestamptz NOT NULL,
  expires_at    timestamptz NOT NULL CHECK (expires_at > issued_at
                  AND expires_at <= issued_at + interval '2160 hours'),
  -- No CHECK against issued_at: now() is the transaction's start, and a revocation that began
  -- before a rotation it then waited on writes a revoked_at earlier than that token's issued_at.
  revoked_at    timestamptz,
  FOREIGN KEY (owner, owner_kind) REFERENCES principal (id, kind)
);
-- One valid token per identity: at most one unrevoked, expired or not. It backs the principal
-- row lock every issuing transaction takes (§10.2).
CREATE UNIQUE INDEX automation_token_one_unrevoked ON automation_token (owner) WHERE revoked_at IS NULL;

-- Every mutating act (§10.5). via 'api' is a request, with its role and request id; via 'tool'
-- is the operator's token command, which exercises no API role (§10.2). seq orders acts inside
-- one database state and never leaves it (§2).
CREATE TABLE act (
  id              text PRIMARY KEY CHECK (id ~ '^act_[a-z2-7]{26}$'),
  seq             bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
  principal       text NOT NULL,
  principal_kind  text NOT NULL,
  via             text NOT NULL CHECK (via IN ('api', 'tool')),
  role            text CHECK (role IN ('viewer', 'author', 'publisher', 'warden', 'admin')),
  action          text NOT NULL CHECK (action <> ''),
  subjects        text[] NOT NULL,
  idempotency_key text,
  request_id      text CHECK (request_id ~ '^req_[a-z2-7]{26}$'),
  epoch           text NOT NULL REFERENCES recovery_epoch (epoch),
  at              timestamptz NOT NULL,
  FOREIGN KEY (principal, principal_kind) REFERENCES principal (id, kind),
  CHECK ((via = 'api' AND role IS NOT NULL AND request_id IS NOT NULL)
      OR (via = 'tool' AND role IS NULL AND request_id IS NULL AND idempotency_key IS NULL))
);
CALL make_immutable('act');

-- What a deleted cluster was and who deleted it (§3.6): written by the deleting transaction, with
-- no key to the cluster it removed, no configuration and no secret value, and never deleted.
CREATE TABLE cluster_deletion (
  id               text PRIMARY KEY CHECK (id ~ '^cdl_[a-z2-7]{26}$'),
  cluster          text NOT NULL UNIQUE CHECK (cluster ~ '^cl_[a-z2-7]{26}$'),
  name             text NOT NULL,
  endpoint         text NOT NULL,
  talos_cluster_id text NOT NULL,
  machines         jsonb NOT NULL CHECK (jsonb_typeof(machines) = 'array'),
  records          jsonb NOT NULL CHECK (jsonb_typeof(records) = 'array'),
  principal        text NOT NULL,
  principal_kind   text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role             text NOT NULL CHECK (role = 'admin'),
  epoch            text NOT NULL REFERENCES recovery_epoch (epoch),
  at               timestamptz NOT NULL,
  act              text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (principal, principal_kind) REFERENCES principal (id, kind)
);
CALL make_immutable('cluster_deletion');

-- Inventory (§3, §3.3, §7.3; execution and recovery choice §10.26) ----------------------------

-- An endpoint as ParseEndpoint (internal/talos) returns it: an IPv4 literal or a bracketed IPv6
-- literal, then a port from 1 to 65535. The application holds the grammar; this is the shape a
-- writer that bypassed it cannot get past (no DNS name, scheme, path, user part or whitespace).
CREATE DOMAIN talos_endpoint AS text
  CONSTRAINT talos_endpoint_form CHECK (
    octet_length(VALUE) <= 64
    AND VALUE ~ '^([0-9]{1,3}(\.[0-9]{1,3}){3}|\[[0-9a-f:.]+\]):[1-9][0-9]{0,4}$'
    AND substring(VALUE FROM ':([0-9]+)$')::integer <= 65535);

-- A cluster (§3): its name, its Kubernetes API endpoint, the Talos contract minor it runs
-- (compilation §10.2) and its Talos cluster ID. Not written through If-Match (§4.1), so its
-- revision never leaves the database and carries no ETag token. The Talos cluster ID is the
-- standard, padded base64 encoding of the 32 bytes `talosctl get info` prints, in its one canonical
-- spelling, compared byte for byte. Talos before v1.14 prints the URL-safe alphabet, and the API
-- converts that spelling before it is stored (§7.3).
CREATE TABLE cluster (
  id         text PRIMARY KEY CHECK (id ~ '^cl_[a-z2-7]{26}$'),
  name       text NOT NULL CHECK (btrim(name) <> '' AND octet_length(name) <= 128 AND name !~ '[[:cntrl:]]'),
  endpoint   text NOT NULL CHECK (endpoint ~ '^https://[^/?#@[:space:][:cntrl:]]+$' AND octet_length(endpoint) <= 512),
  contract   text NOT NULL CHECK (contract ~ '^v[0-9]{1,4}\.[0-9]{1,4}$'),
  revision   integer NOT NULL DEFAULT 1 CHECK (revision >= 1),
  created_at timestamptz NOT NULL,
  talos_cluster_id text NOT NULL CHECK (talos_cluster_id ~ '^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$')
);
-- §7.3's cluster key: one Talos cluster ID is one record across the installation.
CREATE UNIQUE INDEX cluster_talos_cluster_id ON cluster (talos_cluster_id);

-- A machine (§3): its cluster, its identity, its Talos endpoint (§3.3, choice §17.29), its current
-- freeze and recovery scope state (projected from their facts, execution and recovery §6, §7.4),
-- and the counter T7 allocates its scope's revisions from. A machine is keyed by its SMBIOS UUID
-- when it reports one and otherwise by its Talos node ID, exactly one of them, fixed at inventory.
-- The PostgreSQL uuid type compares values, so one UUID in two spellings is one key. SMBIOS's nil
-- and all-ones values are accepted as a UUID (§7.3): each can be recorded once, and a second
-- machine reporting it is recorded by node ID and refused at every comparison. The Talos node ID
-- is as `talosctl get identity` prints it: an opaque string of printable ASCII without spaces,
-- compared byte for byte, never normalised. Every machine has an endpoint, with no default, and
-- the platform mode its configuration validates in (compilation §6 step 8), with no default.
CREATE TABLE machine (
  id               text PRIMARY KEY CHECK (id ~ '^mch_[a-z2-7]{26}$'),
  cluster          text NOT NULL REFERENCES cluster (id),
  smbios_uuid      uuid,
  serial           text CHECK (serial IS NULL OR (btrim(serial) <> '' AND octet_length(serial) <= 128
                     AND serial !~ '[[:cntrl:]]')),
  -- An operator's label for the machine (persistence-api.md §3.5): a DNS hostname, one or more labels
  -- joined by a dot, 253 characters at most; a dotted name does not end in digits only. It is unique within
  -- its cluster by the partial index below. It is set at inventory or replaced by a name-change entry.
  name             text CONSTRAINT machine_name CHECK (name ~
                     '^(?=.{1,253}$)(?!.*\.[0-9]+$)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$'),
  frozen           boolean NOT NULL DEFAULT false,
  scope_state      text NOT NULL CHECK (scope_state IN ('normal', 'pre-restore-unaccounted', 'unresolved',
                     'blocked', 'ready', 'released')),
  revision_counter bigint NOT NULL DEFAULT 0 CHECK (revision_counter >= 0),
  created_at       timestamptz NOT NULL,
  talos_endpoint   talos_endpoint NOT NULL,
  talos_node_id    text CHECK (talos_node_id ~ '^[!-~]{1,128}$'),
  platform         text NOT NULL CONSTRAINT machine_platform CHECK (platform IN ('metal', 'container', 'cloud')),
  UNIQUE (id, cluster),
  UNIQUE (id, platform),
  CONSTRAINT machine_identity_key CHECK ((smbios_uuid IS NULL) <> (talos_node_id IS NULL))
);
-- §7.3's machine keys: one SMBIOS UUID, and one Talos node ID, is one record across the
-- installation.
CREATE UNIQUE INDEX machine_smbios_uuid ON machine (smbios_uuid);
CREATE UNIQUE INDEX machine_talos_node_id ON machine (talos_node_id);
-- A name is unique within its cluster, over the machines that have one (§3.5, §7.3).
CREATE UNIQUE INDEX machine_cluster_name ON machine (cluster, name) WHERE name IS NOT NULL;

-- A machine's identity and cluster, and a cluster's Talos cluster ID, are fixed when recorded
-- (choice §10.26 of execution and recovery), so a plan binds them by naming its machine (its §2).
-- A machine's platform is fixed too (persistence-api.md §3). An UPDATE that changes one of these is
-- refused like a write to an immutable table. The endpoint, the scope state and the counter stay
-- mutable.
CREATE FUNCTION refuse_identity_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'table %: its identity is fixed: UPDATE refused', TG_TABLE_NAME USING ERRCODE = 'BW001';
END
$$;
CREATE TRIGGER identity BEFORE UPDATE ON machine FOR EACH ROW
  WHEN ((NEW.id, NEW.cluster, NEW.smbios_uuid, NEW.talos_node_id, NEW.platform)
    IS DISTINCT FROM (OLD.id, OLD.cluster, OLD.smbios_uuid, OLD.talos_node_id, OLD.platform))
  EXECUTE FUNCTION refuse_identity_change();
CREATE TRIGGER identity BEFORE UPDATE ON cluster FOR EACH ROW
  WHEN ((NEW.id, NEW.talos_cluster_id) IS DISTINCT FROM (OLD.id, OLD.talos_cluster_id))
  EXECUTE FUNCTION refuse_identity_change();

-- A revision's writer: the transaction that wrote it, set here whatever the INSERT supplies.
-- pg_current_xact_id() is the top-level transaction's full ID, also inside a savepoint, and is
-- never reused, unlike a row's 32-bit xmin. make_immutable keeps it from changing.
CREATE FUNCTION stamp_revision_writer() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  NEW.writer := pg_current_xact_id();
  RETURN NEW;
END
$$;

-- A revision's rows are written in the transaction that writes the revision (§3): make_immutable
-- refuses UPDATE and DELETE, and this refuses an INSERT that would add to a committed revision,
-- with the same SQLSTATE. TG_ARGV[0] names the revision table; the row names it in `revision`. A
-- revision this transaction cannot see is refused here as the foreign key would, and at once: the
-- foreign key runs at the end of the statement and would accept one committed meanwhile.
CREATE FUNCTION refuse_late_revision_row() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  w xid8;
BEGIN
  EXECUTE format('SELECT writer FROM %I WHERE id = $1', TG_ARGV[0]) INTO w USING NEW.revision;
  IF w IS NULL THEN
    RAISE EXCEPTION 'table %: no such revision', TG_TABLE_NAME USING ERRCODE = 'foreign_key_violation';
  ELSIF w <> pg_current_xact_id() THEN
    RAISE EXCEPTION 'table %: a row of a committed revision is refused', TG_TABLE_NAME USING ERRCODE = 'BW001';
  END IF;
  RETURN NEW;
END
$$;

-- An import base revision (§3, §3.2; compilation §2.3 step 8, §6): the machine's sanitized
-- document, its baseline ciphertext, the baseline's keyed digest with the key identity and version
-- that computed it (compilation §4.1), and its unkeyed configuration digest (choice §16.26 there).
-- embedded holds the embedded documents the import identified (compilation §5.2), as a fragment
-- revision's does, so publication rebuilds the stored document with the authoring checks. Its
-- author is the human whose ingestion wrote it, whom an approval's self-approval mark names like a
-- fragment revision's author (execution and recovery §2; §10.5).
-- A thinned revision (§3.2.2) is derived from its parent's document and read no node: it names its
-- parent, and holds no baseline ciphertext, no keyed digest, no configuration digest and no removed
-- hostname, so those four columns and filled_hostname are null exactly when parent is set.
CREATE TABLE import_base_revision (
  id                   text PRIMARY KEY CHECK (id ~ '^ibr_[a-z2-7]{26}$'),
  machine              text NOT NULL REFERENCES machine (id),
  parent               text,
  document             text NOT NULL CHECK (document <> ''),
  embedded             jsonb NOT NULL CHECK (jsonb_typeof(embedded) = 'array'),
  baseline_ciphertext  bytea CHECK (length(baseline_ciphertext) > 0),
  baseline_digest      bytea CHECK (length(baseline_digest) = 32),
  baseline_digest_key  text CHECK (btrim(baseline_digest_key) <> '' AND octet_length(baseline_digest_key) <= 256),
  configuration_digest bytea CHECK (length(configuration_digest) = 32),
  CHECK (CASE WHEN parent IS NULL
    THEN baseline_ciphertext IS NOT NULL AND baseline_digest IS NOT NULL AND baseline_digest_key IS NOT NULL
      AND configuration_digest IS NOT NULL
    ELSE baseline_ciphertext IS NULL AND baseline_digest IS NULL AND baseline_digest_key IS NULL
      AND configuration_digest IS NULL AND filled_hostname IS NULL END),
  FOREIGN KEY (parent, machine) REFERENCES import_base_revision (id, machine),
  -- the machine's Talos type as this revision's document names it, read at import (ginsys/bronzeward#1096);
  -- null when it names no single one of the two. The reads serve as a machine's role the value of the
  -- newest revision written for it, published or not (persistence-api.md §3.2).
  machine_role         text CHECK (machine_role IN ('controlplane', 'worker')),
  -- the document kinds this revision's document sets, {"kinds": [sorted names], "legacy": whether a
  -- document has no kind and one of the legacy configuration's own keys: machine, cluster, debug,
  -- persist}, read when it is written so the kinds read never parses or shows the document
  -- (ginsys/bronzeward#1543); null for a revision that recorded none, which sets none.
  document_kinds       jsonb CHECK (jsonb_typeof(document_kinds) = 'object'),
  -- the machine name whose HostnameConfig the import removed (compilation §2.3 step 2a) and whether that
  -- document was exactly the fill's own; both null when nothing was removed (ginsys/bronzeward#1040)
  filled_hostname       text CHECK (btrim(filled_hostname) <> ''),
  filled_hostname_equal boolean,
  CHECK ((filled_hostname IS NULL) = (filled_hostname_equal IS NULL)),
  created_at           timestamptz NOT NULL,
  writer               xid8 NOT NULL,
  author               text NOT NULL REFERENCES principal (id),
  UNIQUE (id, machine)
);
CALL make_immutable('import_base_revision');
CREATE TRIGGER writer BEFORE INSERT ON import_base_revision FOR EACH ROW EXECUTE FUNCTION stamp_revision_writer();

-- The import base revision's reference rows: one declaration per name (compilation §5.1, §5.2)
-- and the provider generation it resolves to, whose path is gen/<cluster>/<claim>/<value id>
-- (§6.4, choice §17.8). The orphan report reads which generations a committed row names. The one
-- talos-ca-key row, the typed reference to the signer's key (compilation §5.1, choice §16.40),
-- has no version, generation or encoding; a fragment reference cannot be one.
CREATE TABLE import_base_reference (
  revision   text NOT NULL REFERENCES import_base_revision (id),
  name       text NOT NULL CHECK (name ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?(/[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$'
               AND octet_length(name) <= 256),
  kind       text NOT NULL CHECK (kind IN ('string', 'integer', 'boolean', 'mapping', 'talos-ca-key')),
  version    integer CHECK (version >= 1),
  encoding   text CHECK (encoding = 'base64'),
  generation text CHECK (generation ~ '^gen/cl_[a-z2-7]{26}/ing_[a-z2-7]{26}/[A-Za-z0-9_-]{1,128}$'),
  PRIMARY KEY (revision, name),
  CONSTRAINT import_base_reference_ca_key CHECK (CASE WHEN kind = 'talos-ca-key'
    THEN name = 'talos/ca-key' AND version IS NULL AND generation IS NULL
    ELSE version IS NOT NULL AND generation IS NOT NULL END),
  -- base64 places a string secret's UTF-8 bytes (compilation §5.2); no other kind takes it.
  CHECK (encoding IS NULL OR kind = 'string')
);
CALL make_immutable('import_base_reference');
CREATE TRIGGER with_revision BEFORE INSERT ON import_base_reference
  FOR EACH ROW EXECUTE FUNCTION refuse_late_revision_row('import_base_revision');

-- A warden's hide of a stored copy (§3.2.1, choice §17.67): at most one per import base revision,
-- who, why and the act. It changes no stored revision and no route removes it; reads ask it.
CREATE TABLE import_copy_hide (
  revision       text PRIMARY KEY REFERENCES import_base_revision (id),
  reason         text NOT NULL CHECK (btrim(reason) <> '' AND octet_length(reason) <= 1024),
  principal      text NOT NULL REFERENCES principal (id),
  principal_kind text NOT NULL CHECK (principal_kind = 'human'),
  role           text NOT NULL CHECK (role = 'warden'),
  act            text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  epoch          text NOT NULL REFERENCES recovery_epoch (epoch),
  at             timestamptz NOT NULL
);
CALL make_immutable('import_copy_hide');

-- The revision that hides rev: rev itself or the nearest ancestor of a thinned one that a warden hid
-- (§3.2.1, §3.2.2), null when none is. A hide recorded before or after the thinned revision hides it,
-- and hiding it hides no ancestor. Read at the moment of the question, like the hide itself.
CREATE FUNCTION import_base_hider(rev text) RETURNS text LANGUAGE sql STABLE AS $$
  WITH RECURSIVE chain(id, parent, depth) AS (
    SELECT id, parent, 0 FROM import_base_revision WHERE id = rev
    UNION ALL
    SELECT r.id, r.parent, c.depth + 1 FROM import_base_revision r JOIN chain c ON r.id = c.parent)
  SELECT c.id FROM chain c JOIN import_copy_hide h ON h.revision = c.id ORDER BY c.depth LIMIT 1
$$;

CREATE FUNCTION import_base_hidden(rev text) RETURNS boolean LANGUAGE sql STABLE AS $$
  SELECT import_base_hider(rev) IS NOT NULL
$$;

-- Drafts and ingestion (§3.1, §5, §7.2, §7.3; compilation §2.3, §3) ---------------------------

-- A draft (§3.1): one cluster's change set, revisioned, with the random token of its ETag
-- (§4.1, choice §17.2). A draft names the release that published it, and only then (§6.2); that
-- key is added after the release table.
CREATE TABLE draft (
  id         text PRIMARY KEY CHECK (id ~ '^drf_[a-z2-7]{26}$'),
  cluster    text NOT NULL REFERENCES cluster (id),
  title      text NOT NULL CHECK (btrim(title) <> '' AND octet_length(title) <= 256 AND title !~ '[[:cntrl:]]'),
  state      text NOT NULL CHECK (state IN ('open', 'published', 'discarded')),
  revision   integer NOT NULL CHECK (revision >= 1),
  etag_token text NOT NULL CHECK (etag_token ~ '^[a-z2-7]{26}$'),
  created_at timestamptz NOT NULL,
  release    text,
  UNIQUE (id, cluster),
  CONSTRAINT draft_published_release CHECK ((state = 'published') = (release IS NOT NULL))
);

-- A draft's import base entries, set by its draft transaction (T1). An import or drift adoption
-- carries the machine's new import base revision as an entry (§3.2); fragment, profile and
-- assignment entries are draft_source_entry's. The keys hold the entry to the draft's cluster and
-- the revision to the entry's machine.
CREATE TABLE draft_entry (
  draft                text NOT NULL,
  cluster              text NOT NULL,
  kind                 text NOT NULL CHECK (kind = 'import-base'),
  machine              text NOT NULL,
  import_base_revision text NOT NULL,
  PRIMARY KEY (draft, machine),
  FOREIGN KEY (draft, cluster) REFERENCES draft (id, cluster),
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster),
  FOREIGN KEY (import_base_revision, machine) REFERENCES import_base_revision (id, machine)
);

-- A staging claim (compilation §3.1, §3.2; §5.1): its mode, state and fence, with the epoch the
-- owner generation was issued in, a server-clock lease and an absolute expiry. A transient claim
-- never has a payload, and a released or abandoned one has it cleared (§3). A draft entry route's
-- claim names the request's principal and key (§7.2): of two live claims for one key, only one
-- commits. Its subject (compilation §2.3 step 6, §3.1, §3.4) is the cluster its provider
-- generations are created under (gen/<cluster>/<claim id>/<value id>), and either the machine an
-- import imports or the draft a draft update (a fragment PUT, §9.3) updates. payload_digest is the
-- SHA-256 of the envelope's plaintext, which a resume checks its decrypted envelope against.
CREATE TABLE staging_claim (
  id              text PRIMARY KEY CHECK (id ~ '^ing_[a-z2-7]{26}$'),
  mode            text NOT NULL CHECK (mode IN ('transient', 'encrypted')),
  state           text NOT NULL CHECK (state IN ('held', 'paused', 'resumed', 'released', 'abandoned')),
  owner           text NOT NULL CHECK (btrim(owner) <> '' AND octet_length(owner) <= 512),
  owner_gen       bigint NOT NULL CHECK (owner_gen >= 1),
  owner_epoch     text NOT NULL REFERENCES recovery_epoch (epoch),
  lease_until     timestamptz NOT NULL,
  expires_at      timestamptz NOT NULL,
  payload         bytea,
  principal       text REFERENCES principal (id),
  idempotency_key text CHECK (idempotency_key ~ '^[A-Za-z0-9_-]{16,128}$'),
  created_at      timestamptz NOT NULL,
  cluster         text NOT NULL REFERENCES cluster (id),
  machine         text,
  -- A drift adoption (execution and recovery §6.3) ingests a machine's node as an import does.
  kind            text NOT NULL CONSTRAINT staging_claim_kind CHECK (kind IN ('import', 'drift-adoption', 'draft-update')),
  payload_digest  bytea CHECK (octet_length(payload_digest) = 32),
  draft           text,
  -- The operator review (compilation §3.6): requested at the start, `continued` once the operator
  -- continues it. Only encrypted staging can request one; a paused claim holds its envelope and
  -- awaits a pending review.
  review          text CHECK (review IN ('pending', 'continued')),
  -- The principal that continued the review (compilation §3.6 item 5), recorded by the continuation
  -- itself in the UPDATE that sets review to continued: a mark leaves it null. The import base text
  -- read of a file import answers only the import's author when this names that author
  -- (persistence-api §9.2); a continuation before the column existed has none, and that read refuses
  -- it. An import read from a node does not consult it.
  continued_by    text REFERENCES principal (id),
  -- Where an import's configuration came from, as its request named it: `document`, a file a person
  -- provided, or `machine`, read from the node. Written by the claim's creation; a draft update has
  -- none. The import base text read tells the two apart (persistence-api §9.2, choice §17.41): a
  -- `machine` import is read by any author, a `document` import by its importer, and a claim with no
  -- source refuses it.
  source          text CHECK (source IN ('document', 'machine')),
  CHECK (payload IS NULL OR (mode = 'encrypted' AND state IN ('held', 'paused', 'resumed'))),
  CHECK (review IS NULL OR mode = 'encrypted'),
  CHECK (continued_by IS NULL OR review IS NOT DISTINCT FROM 'continued'),
  CHECK (state <> 'paused' OR (review IS NOT DISTINCT FROM 'pending' AND payload IS NOT NULL)),
  -- Only an encrypted claim can be taken over (§3.2, §3.4): transient staging has no recovery owner.
  CHECK (state <> 'resumed' OR mode = 'encrypted'),
  CHECK ((principal IS NULL) = (idempotency_key IS NULL)),
  CHECK ((payload IS NULL) = (payload_digest IS NULL)),
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster),
  FOREIGN KEY (draft, cluster) REFERENCES draft (id, cluster),
  -- An import or a drift adoption names its machine, a draft update its draft; neither names the other.
  CONSTRAINT staging_claim_subject CHECK ((kind IN ('import', 'drift-adoption')) = (machine IS NOT NULL)
    AND (kind = 'draft-update') = (draft IS NOT NULL)),
  -- A draft update answers its request: no review outlives its process (compilation §3.1).
  CONSTRAINT staging_claim_draft_update_transient CHECK (kind <> 'draft-update' OR mode = 'transient')
);
CREATE UNIQUE INDEX staging_claim_live_key ON staging_claim (principal, idempotency_key)
  WHERE state IN ('held', 'paused', 'resumed');
-- The sweep's scan (compilation §3.5): the live claims, by the time they become due.
CREATE INDEX staging_claim_live_expiry ON staging_claim (expires_at) WHERE state IN ('held', 'paused', 'resumed');

-- Instance registrations (execution-recovery.md §3.4; persistence-api.md §5.1) ----------------

-- A serving process that runs an executor, under its owner identity: the lease it renews and the
-- database time its registration expires. Its owner is lapsed once that time has passed, or with no
-- row. It grants no authority and is never deleted (§17.9).
CREATE TABLE instance (
  id         text PRIMARY KEY CHECK (btrim(id) <> ''),
  lease      interval NOT NULL CHECK (lease > interval '0'),
  expires_at timestamptz NOT NULL
);
CREATE TRIGGER no_delete BEFORE DELETE ON instance FOR EACH ROW EXECUTE FUNCTION refuse_mutation();
CREATE TRIGGER no_truncate BEFORE TRUNCATE ON instance FOR EACH STATEMENT EXECUTE FUNCTION refuse_mutation();

-- Operations (§8; execution-recovery.md §3.2, §3.4) --------------------------------------------

-- An operation (§8): a mutable projection under a fence (§5.1). Its states are the job states for
-- publish and ingest (§8.2; an ingest is never queued) and execution and recovery's for
-- apply-config (its §4); an adopt operation is created completed. A publish or ingest operation
-- binds a draft revision and has a creator; an ingest operation is its staging claim's, one to
-- one. seq orders the publish job claim (§5.1). An apply-config or adopt operation is its plan's
-- one operation (execution and recovery §3.2 comparison 0), on the plan's machine and cluster,
-- which are its machine and rollout scopes (comparisons 4 and 5); the key naming the plan is added
-- after the plan table.
CREATE TABLE operation (
  id              text PRIMARY KEY CHECK (id ~ '^op_[a-z2-7]{26}$'),
  seq             bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
  kind            text NOT NULL CHECK (kind IN ('publish', 'ingest', 'apply-config', 'adopt')),
  state           text NOT NULL,
  -- The epoch the operation was created in (§8.3).
  epoch           text NOT NULL REFERENCES recovery_epoch (epoch),
  owner           text CHECK (btrim(owner) <> '' AND octet_length(owner) <= 512),
  owner_gen       bigint NOT NULL DEFAULT 0 CHECK (owner_gen >= 0),
  owner_epoch     text REFERENCES recovery_epoch (epoch),
  lease_until     timestamptz,
  last_event      integer NOT NULL DEFAULT 0 CHECK (last_event >= 0),
  draft           text REFERENCES draft (id),
  draft_revision  integer CHECK (draft_revision >= 1),
  ingestion       text UNIQUE REFERENCES staging_claim (id),
  created_by      text,
  created_by_kind text,
  created_role    text CHECK (created_role IN ('viewer', 'author', 'publisher', 'warden', 'admin')),
  created_at      timestamptz NOT NULL,
  result          jsonb,
  error           jsonb,
  plan            text UNIQUE,
  machine         text,
  cluster         text,
  FOREIGN KEY (created_by, created_by_kind) REFERENCES principal (id, kind),
  CONSTRAINT operation_plan CHECK ((kind IN ('apply-config', 'adopt')) = (plan IS NOT NULL)
    AND (plan IS NULL) = (machine IS NULL) AND (plan IS NULL) = (cluster IS NULL)),
  CHECK (CASE kind
           WHEN 'publish' THEN state IN ('queued', 'running', 'succeeded', 'failed')
           WHEN 'ingest' THEN state IN ('running', 'succeeded', 'failed')
           WHEN 'apply-config' THEN state IN ('committed', 'sending', 'verifying', 'completed', 'rejected',
             'failed', 'cancelled', 'unresolved')
           WHEN 'adopt' THEN state = 'completed'
           ELSE false
         END),
  CHECK ((owner IS NULL) = (owner_epoch IS NULL) AND (owner IS NULL OR owner_gen >= 1)),
  CHECK (state <> 'running' OR (owner IS NOT NULL AND lease_until IS NOT NULL)),
  CHECK ((draft IS NULL) = (draft_revision IS NULL) AND (kind IN ('publish', 'ingest')) = (draft IS NOT NULL)),
  CHECK ((kind = 'ingest') = (ingestion IS NOT NULL)),
  CHECK ((created_by IS NULL) = (created_by_kind IS NULL) AND (created_by IS NULL) = (created_role IS NULL)),
  CHECK (kind NOT IN ('publish', 'ingest') OR created_by IS NOT NULL),
  CHECK (kind NOT IN ('publish', 'ingest')
      OR ((result IS NOT NULL) = (state = 'succeeded') AND (error IS NOT NULL) = (state = 'failed'))),
  -- An apply-config operation's outcome (execution and recovery §4): a completed one names what it
  -- applied, a rejected or failed one why.
  CONSTRAINT operation_apply_outcome
    CHECK (kind <> 'apply-config'
      OR ((result IS NOT NULL) = (state = 'completed') AND (error IS NOT NULL) = (state IN ('rejected', 'failed')))),
  -- An outcome is a JSON object (a result, a problem document), never JSON null, which is not SQL
  -- NULL and would pass the check above with nothing to answer.
  CHECK ((result IS NULL OR jsonb_typeof(result) = 'object') AND (error IS NULL OR jsonb_typeof(error) = 'object')),
  -- execution-recovery §3.2 creates an apply-config operation in `committed` owned by the
  -- committing instance at generation 1, and §3.4's takeover and attempt comparisons read that
  -- owner until the operation is terminal. The pairing check above makes an owner carry its epoch
  -- and a generation of at least 1. No lease: no timer takes an apply-config operation over
  -- (choice §10.7).
  CONSTRAINT operation_apply_config_owned
    CHECK (kind <> 'apply-config' OR state NOT IN ('committed', 'sending', 'verifying', 'unresolved')
      OR owner IS NOT NULL),
  -- The key operation events name their operation's kind by.
  CONSTRAINT operation_id_kind UNIQUE (id, kind),
  -- The key a release names its publish operation by (§6.2).
  CONSTRAINT operation_publication UNIQUE (id, kind, draft, draft_revision, created_by, created_role),
  -- The key a plan state, an observation and an adoption record name their plan's operation by;
  -- an adoption record also names the epoch it was created in.
  CONSTRAINT operation_id_plan UNIQUE (id, plan),
  CONSTRAINT operation_id_plan_epoch UNIQUE (id, plan, epoch),
  -- The key a classification names its operation's machine by.
  CONSTRAINT operation_id_machine UNIQUE (id, machine)
);
-- Execution and recovery §3.2 comparison 4: one committed, sending, verifying or unresolved
-- apply-config operation per machine scope; comparison 5: one per rollout scope, the machine's
-- cluster, at the PoC's rollout limit of one (choice §10.5). An adopt operation is created
-- completed and holds neither (§6.3).
CREATE UNIQUE INDEX operation_machine_scope ON operation (machine)
  WHERE kind = 'apply-config' AND state IN ('committed', 'sending', 'verifying', 'unresolved');
CREATE UNIQUE INDEX operation_rollout_scope ON operation (cluster)
  WHERE kind = 'apply-config' AND state IN ('committed', 'sending', 'verifying', 'unresolved');
-- §7.3: at most one running ingest per draft revision it binds.
CREATE UNIQUE INDEX operation_running_ingest ON operation (draft, draft_revision)
  WHERE kind = 'ingest' AND state = 'running';
-- §7.3: at most one queued or running publish operation per draft revision, over kind = 'publish'
-- only, so a publish and an ingest of one draft revision never collide.
CREATE UNIQUE INDEX operation_active_publish ON operation (draft, draft_revision)
  WHERE kind = 'publish' AND state IN ('queued', 'running');

-- A publish or ingest operation's timeline entries (§3 TimelineEvent, §8.3), numbered from 1 under
-- the operation's row lock (T7), each with the epoch it was appended in. apply-config and adopt
-- operations are on the machine timeline: the event names its operation's kind, and the key on
-- (operation, kind) holds it to the truth, which also keeps an operation with events from changing
-- kind.
CREATE TABLE operation_event (
  operation text NOT NULL REFERENCES operation (id),
  number    integer NOT NULL CHECK (number >= 1),
  epoch     text NOT NULL REFERENCES recovery_epoch (epoch),
  -- A JSON object: JSON null is not SQL NULL, and an immutable event cannot be corrected later.
  entry     jsonb NOT NULL CHECK (jsonb_typeof(entry) = 'object'),
  at        timestamptz NOT NULL,
  kind      text NOT NULL CONSTRAINT operation_event_job_kind CHECK (kind IN ('publish', 'ingest')),
  PRIMARY KEY (operation, number),
  CONSTRAINT operation_event_operation_kind FOREIGN KEY (operation, kind) REFERENCES operation (id, kind)
);
CALL make_immutable('operation_event');

-- Requests (§7, §10.4) ---------------------------------------------------------------------------

-- The idempotency record every committed mutating request writes with its effect.
CREATE TABLE idempotency_record (
  principal text NOT NULL REFERENCES principal (id),
  key text NOT NULL CHECK (key ~ '^[A-Za-z0-9_-]{16,128}$'),
  -- SHA-256, or HMAC-SHA-256 for a keyed route (§7.1), whose key identity and version
  -- fingerprint_key names; empty for SHA-256.
  fingerprint bytea NOT NULL CHECK (length(fingerprint) = 32),
  fingerprint_key text NOT NULL DEFAULT '',
  request_id text NOT NULL CHECK (request_id ~ '^req_[a-z2-7]{26}$'),
  epoch text NOT NULL REFERENCES recovery_epoch (epoch),
  -- The response to replay; never a secret value (design §11.1).
  status integer NOT NULL CHECK (status BETWEEN 200 AND 599),
  location text,
  etag text,
  body bytea NOT NULL,
  -- A 202's operation.
  operation_id text CHECK (operation_id ~ '^op_[a-z2-7]{26}$') REFERENCES operation (id),
  created_at timestamptz NOT NULL,
  PRIMARY KEY (principal, key)
);
CALL make_immutable('idempotency_record');

-- Identity revocation's row (T5c), one per identity: a revocation is permanent (§10.4). The act is
-- written after the effect in the same transaction, so its reference is checked at commit.
CREATE TABLE identity_revocation (
  identity text PRIMARY KEY REFERENCES principal (id),
  revoked_by text NOT NULL,
  revoked_by_kind text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role text NOT NULL CHECK (role = 'admin'),
  reason text NOT NULL CHECK (btrim(reason) <> '' AND octet_length(reason) <= 1024),
  act text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  epoch text NOT NULL REFERENCES recovery_epoch (epoch),
  at timestamptz NOT NULL,
  FOREIGN KEY (revoked_by, revoked_by_kind) REFERENCES principal (id, kind)
);
CALL make_immutable('identity_revocation');

-- Stored grants (§10.6) -----------------------------------------------------------------------

-- A role granted to a human, for the installation or for 1 to 256 clusters; admin takes the
-- installation only, and a service's roles stay on its token row. granted_role is NULL for the
-- server's tool, which grants installation-wide admin and nothing else. A grant is never edited,
-- and two may hold the same subject, role and scope. That each cluster exists is the writer's
-- check: a deleted cluster's grants stay and give no role there (§3.6). The act is checked at
-- commit, as above.
CREATE TABLE role_grant (
  id              text PRIMARY KEY CHECK (id ~ '^grt_[a-z2-7]{26}$'),
  subject         text NOT NULL,
  subject_kind    text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role            text NOT NULL CHECK (role IN ('viewer', 'author', 'publisher', 'warden', 'admin')),
  installation    boolean NOT NULL,
  clusters        text[] CHECK (cardinality(clusters) BETWEEN 1 AND 256 AND array_position(clusters, NULL) IS NULL),
  reason          text NOT NULL CHECK (btrim(reason) <> '' AND octet_length(reason) <= 1024),
  granted_by      text NOT NULL,
  granted_by_kind text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  granted_role    text CHECK (granted_role = 'admin'),
  epoch           text NOT NULL REFERENCES recovery_epoch (epoch),
  at              timestamptz NOT NULL,
  act             text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (subject, subject_kind) REFERENCES principal (id, kind),
  FOREIGN KEY (granted_by, granted_by_kind) REFERENCES principal (id, kind),
  CHECK (installation = (clusters IS NULL)),
  CHECK (role <> 'admin' OR installation),
  CHECK (granted_role IS NOT NULL OR (role = 'admin' AND installation))
);
CREATE INDEX role_grant_subject ON role_grant (subject);
CALL make_immutable('role_grant');

-- A grant's one end: its revocation by an admin. A grant gives its role while it has none, its
-- epoch is the current one and its subject is neither revoked nor denied.
CREATE TABLE role_grant_end (
  role_grant      text PRIMARY KEY REFERENCES role_grant (id),
  revoked_by      text NOT NULL,
  revoked_by_kind text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role            text NOT NULL CHECK (role = 'admin'),
  reason          text NOT NULL CHECK (btrim(reason) <> '' AND octet_length(reason) <= 1024),
  epoch           text NOT NULL REFERENCES recovery_epoch (epoch),
  at              timestamptz NOT NULL,
  act             text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (revoked_by, revoked_by_kind) REFERENCES principal (id, kind)
);
CALL make_immutable('role_grant_end');

-- Machine timeline (§3 TimelineEvent, §3.3; execution-recovery.md §4.1) -----------------------

-- A machine's timeline: its plans, operations and machine-scope facts, each at a revision T7
-- allocates from the machine's revision counter under its row lock, with the epoch it was appended
-- in. Kinds are added with the issues that write them: an endpoint change, then a plan's entries
-- from creation to commitment or a terminal state, observations and their starts, adoption records
-- and Applied changes, commitments, refusals, attempts and operation state changes (execution and
-- recovery §4.1). A record of one
-- entry is keyed by it. A refusal names the transaction and the comparison that failed.
CREATE TABLE machine_event (
  machine  text NOT NULL REFERENCES machine (id),
  revision bigint NOT NULL CHECK (revision >= 1),
  epoch    text NOT NULL REFERENCES recovery_epoch (epoch),
  kind     text NOT NULL CONSTRAINT machine_event_kind CHECK (kind IN ('endpoint-change', 'plan', 'approval',
             'approval-revocation', 'identity-revocation', 'plan-cancellation', 'plan-expiry', 'observation-started',
             'observation', 'adoption', 'applied-change', 'commitment', 'refusal', 'attempt', 'operation-state',
             'response', 'accounting', 'classification', 'ownership-transition', 'use-time-check', 'freeze',
             'unfreeze', 'drift', 'scope-state', 'name-change', 'apply-start')),
  -- A name change holds the machine's previous name (JSON null when it had none), its new name and
  -- who changed it, in which role (persistence-api.md §3.5).
  CONSTRAINT machine_event_name_change CHECK (kind <> 'name-change'
    OR (entry ? 'previous' AND jsonb_typeof(entry->'previous') IN ('string', 'null')
      AND jsonb_typeof(entry->'new') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'principal') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'role') IS NOT DISTINCT FROM 'string')),
  -- A scope state change names the states it moved between and its cause (execution and recovery
  -- §7.4): an entry's marks every scope pre-restore unaccounted.
  CONSTRAINT machine_event_scope_state CHECK (kind <> 'scope-state'
    OR (jsonb_typeof(entry->'from') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'to') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'cause') IS NOT DISTINCT FROM 'string')),
  -- A drift entry names the record it changes, by the revision of its opening entry, the change and
  -- the observation it rests on (§6.1, §6.5).
  CONSTRAINT machine_event_drift CHECK (kind <> 'drift'
    OR (jsonb_typeof(entry->'record') IS NOT DISTINCT FROM 'number'
      AND entry->>'change' IN ('opened', 'observed', 'closed')
      AND jsonb_typeof(entry->'observation') IS NOT DISTINCT FROM 'string')),
  -- A use-time check names the plan it was made for and the result of each dependency (§3.1, §4.1).
  CONSTRAINT machine_event_use_time_check CHECK (kind <> 'use-time-check'
    OR (jsonb_typeof(entry->'plan') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'dependencies') IS NOT DISTINCT FROM 'object')),
  -- A JSON object: JSON null is not SQL NULL, and an immutable entry cannot be corrected later.
  entry    jsonb NOT NULL CHECK (jsonb_typeof(entry) = 'object'),
  CONSTRAINT machine_event_refusal CHECK (kind <> 'refusal'
    OR (jsonb_typeof(entry->'transaction') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'comparison') IS NOT DISTINCT FROM 'string')),
  -- A commitment names the operation it created, its plan and the evidence observation it links
  -- (execution and recovery §3.2, §4.1).
  CONSTRAINT machine_event_commitment CHECK (kind <> 'commitment'
    OR (jsonb_typeof(entry->'operation') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'plan') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'observation') IS NOT DISTINCT FROM 'string')),
  -- An operation's state change names the operation and the states it moved between (§4, §4.1).
  CONSTRAINT machine_event_operation_state CHECK (kind <> 'operation-state'
    OR (jsonb_typeof(entry->'operation') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'from') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'to') IS NOT DISTINCT FROM 'string')),
  -- What follows a recorded attempt names its operation (execution and recovery §4.1), and a
  -- response or an accounting the attempt it is for. A comparison 8 read of the timeline finds an
  -- operation's entries by that name.
  CONSTRAINT machine_event_operation_entry CHECK (kind NOT IN ('response', 'accounting', 'classification',
      'ownership-transition') OR jsonb_typeof(entry->'operation') IS NOT DISTINCT FROM 'string'),
  CONSTRAINT machine_event_attempt_entry CHECK (kind NOT IN ('response', 'accounting')
    OR jsonb_typeof(entry->'attempt') IS NOT DISTINCT FROM 'string'),
  -- A classification entry names its outcome, the observation it rests on or null, and the entries
  -- it relied on (§4.1).
  CONSTRAINT machine_event_classification CHECK (kind <> 'classification'
    OR (jsonb_typeof(entry->'outcome') IS NOT DISTINCT FROM 'string'
      AND COALESCE(jsonb_typeof(entry->'observation'), '') IN ('string', 'null')
      AND jsonb_typeof(entry->'relied') IS NOT DISTINCT FROM 'array')),
  -- An ownership transition names the owner token it moved from and to, the generation and epoch
  -- it moved from and to, and why (§4.1).
  CONSTRAINT machine_event_ownership_transition CHECK (kind <> 'ownership-transition'
    OR (jsonb_typeof(entry->'from') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'to') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'generation') IS NOT DISTINCT FROM 'number'
      AND jsonb_typeof(entry->'fromGeneration') IS NOT DISTINCT FROM 'number'
      AND jsonb_typeof(entry->'fromEpoch') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'epoch') IS NOT DISTINCT FROM 'string'
      AND jsonb_typeof(entry->'reason') IS NOT DISTINCT FROM 'string')),
  at       timestamptz NOT NULL,
  PRIMARY KEY (machine, revision),
  UNIQUE (machine, revision, kind)
);
CALL make_immutable('machine_event');

-- A replaced endpoint (§3.3): the previous and new endpoint and the act that replaced it, which
-- holds who, role, epoch and time (§10.5). It is exactly one endpoint-change entry on the
-- machine's timeline, keyed by that entry's revision, so the record and the entry cannot part. The
-- act is written after the effect in the same transaction, so its reference is checked at commit.
CREATE TABLE machine_endpoint_change (
  machine           text NOT NULL,
  revision          bigint NOT NULL,
  kind              text NOT NULL DEFAULT 'endpoint-change' CHECK (kind = 'endpoint-change'),
  previous_endpoint talos_endpoint NOT NULL,
  new_endpoint      talos_endpoint NOT NULL,
  act               text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  CONSTRAINT machine_endpoint_change_pkey PRIMARY KEY (machine, revision),
  CONSTRAINT machine_endpoint_change_entry FOREIGN KEY (machine, revision, kind)
    REFERENCES machine_event (machine, revision, kind),
  CONSTRAINT machine_endpoint_change_changes CHECK (previous_endpoint <> new_endpoint)
);
CALL make_immutable('machine_endpoint_change');

-- A first-key supply or replacement of a cluster's Talos CA key (persistence-api.md §3.4): the
-- cluster, the kind of first key, whether it replaced a key, the CA certificate's SHA-256
-- fingerprint, the stored key's version identity (path, KV version, created_time), that of the
-- secrets set stored with it and the names of the parts that set does not hold. Who, in which
-- role, the epoch and the time are the act's (§10.5). It holds no value: no key, no certificate and
-- no document. The act is written after the effect in the same transaction, so its reference is
-- checked at commit.
CREATE TABLE first_key_act (
  act              text NOT NULL PRIMARY KEY REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  cluster          text NOT NULL REFERENCES cluster (id),
  kind             text NOT NULL CHECK (kind IN ('machine-config', 'secrets-bundle', 'talosconfig')),
  replaced         boolean NOT NULL,
  ca_fingerprint   text NOT NULL CHECK (ca_fingerprint ~ '^[0-9a-f]{64}$'),
  key_path         text NOT NULL CHECK (key_path = 'access/talos-ca/' || cluster),
  key_version      integer NOT NULL CHECK (key_version >= 1 AND (NOT replaced OR key_version >= 2)),
  key_created_time timestamptz NOT NULL,
  secrets_path         text NOT NULL CHECK (secrets_path = 'access/talos-secrets/' || cluster),
  secrets_version      integer NOT NULL CHECK (secrets_version >= 1),
  secrets_created_time timestamptz NOT NULL,
  secrets_missing      text[] NOT NULL
);
CALL make_immutable('first_key_act');

-- An admin talosconfig handed to a person (persistence-api.md §3.4): the cluster, the version
-- identity of the CA key that signed its certificate, and that certificate's serial, NotAfter and the
-- lifetime asked for. Who, in which role, the epoch and the time are the act's (§10.5). It holds no
-- certificate and no key. The certificate stays valid when the cluster's deletion removes the row.
CREATE TABLE talosconfig_handout (
  act              text NOT NULL PRIMARY KEY REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  cluster          text NOT NULL REFERENCES cluster (id),
  key_path         text NOT NULL CHECK (key_path = 'access/talos-ca/' || cluster),
  key_version      integer NOT NULL CHECK (key_version >= 1),
  key_created_time timestamptz NOT NULL,
  serial           text NOT NULL CHECK (serial ~ '^[0-9a-f]+$' AND octet_length(serial) <= 64),
  not_after        timestamptz NOT NULL,
  lifetime_seconds integer NOT NULL CHECK (lifetime_seconds BETWEEN 1 AND 31536000)
);
CALL make_immutable('talosconfig_handout');

-- An admin kubeconfig handed to a person (§3.4), as talosconfig_handout records its file: the version
-- identity is that of the secrets set whose Kubernetes CA signed the certificate, whose user name
-- carries the act's id. It holds no certificate and no key.
CREATE TABLE kubeconfig_handout (
  act                  text NOT NULL PRIMARY KEY REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  cluster              text NOT NULL REFERENCES cluster (id),
  secrets_path         text NOT NULL CHECK (secrets_path = 'access/talos-secrets/' || cluster),
  secrets_version      integer NOT NULL CHECK (secrets_version >= 1),
  secrets_created_time timestamptz NOT NULL,
  serial               text NOT NULL CHECK (serial ~ '^[0-9a-f]+$' AND octet_length(serial) <= 64),
  not_after            timestamptz NOT NULL,
  lifetime_seconds     integer NOT NULL CHECK (lifetime_seconds BETWEEN 1 AND 31536000)
);
CALL make_immutable('kubeconfig_handout');

-- A freeze or an unfreeze of a machine scope (execution and recovery §6.2; §3): who, in which role,
-- why, and the act. It is exactly one freeze or unfreeze entry on the machine's timeline, keyed by
-- that entry's revision; the machine's frozen column projects the latest one.
CREATE TABLE machine_freeze (
  machine    text NOT NULL,
  revision   bigint NOT NULL,
  entry_kind text NOT NULL CHECK (entry_kind IN ('freeze', 'unfreeze')),
  frozen     boolean NOT NULL CHECK (frozen = (entry_kind = 'freeze')),
  principal  text NOT NULL REFERENCES principal (id),
  -- Every freeze records author and every unfreeze warden, the lowest role that admits each.
  role       text NOT NULL CHECK (role = CASE WHEN frozen THEN 'author' ELSE 'warden' END),
  reason     text NOT NULL CHECK (btrim(reason) <> '' AND octet_length(reason) <= 1024),
  act        text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  epoch      text NOT NULL REFERENCES recovery_epoch (epoch),
  at         timestamptz NOT NULL,
  PRIMARY KEY (machine, revision),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('machine_freeze');

-- Sources (§3, §3.1, choice §17.31) --------------------------------------------------------------

-- Fragment, profile and assignment revisions and their heads, and a draft's entries for them.
-- Heads are inserted and advanced only by the publication commit (§6.2, T3); a draft update
-- inserts revisions and sets entries (T1). A fragment or profile belongs to one cluster or is
-- shared in the library (choice §17.28); an assignment is always a cluster's.

-- A fragment or profile name.
CREATE DOMAIN source_name AS text
  CONSTRAINT source_name_form CHECK (VALUE ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?$' AND octet_length(VALUE) <= 63);

-- The six fragment layers, in composition order: design §6.2's seven minus machine-intrinsic,
-- which is the import base (compilation §6).
CREATE DOMAIN fragment_layer AS text
  CONSTRAINT fragment_layer_known CHECK (VALUE IN ('global', 'site', 'cluster', 'role', 'workload', 'override'));

-- A source revision's number (§3.1): the next of its series, set whatever the INSERT supplies, so
-- no insert site assigns one. A series is a fragment's or a profile's name in one cluster or in the
-- library, or one machine's assignments; the unique index of each table is its backstop. The
-- advisory lock (class 0x62777276, "bwrv") is held to the end of the transaction, so a second store
-- of the series waits for the first to commit and then reads its number: numbers grow in commit
-- order and none repeats. The number is read by its own statement after the lock: at read committed,
-- the level of every request transaction (§5 rule 3), that statement takes a fresh snapshot and sees
-- the store it waited for. At REPEATABLE READ the old snapshot would miss it, and the unique index
-- refuses the duplicate. NEW.owner is not generated yet in a BEFORE trigger, hence the coalesce.
CREATE FUNCTION stamp_revision_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_TABLE_NAME = 'fragment_revision' THEN
    PERFORM pg_advisory_xact_lock(1651995254, hashtext('fragment/' || coalesce(NEW.cluster, 'library') || '/' || NEW.name));
    SELECT coalesce(max(number), 0) + 1 INTO NEW.number FROM fragment_revision
      WHERE owner = coalesce(NEW.cluster, 'library') AND name = NEW.name;
  ELSIF TG_TABLE_NAME = 'profile_revision' THEN
    PERFORM pg_advisory_xact_lock(1651995254, hashtext('profile/' || coalesce(NEW.cluster, 'library') || '/' || NEW.name));
    SELECT coalesce(max(number), 0) + 1 INTO NEW.number FROM profile_revision
      WHERE owner = coalesce(NEW.cluster, 'library') AND name = NEW.name;
  ELSE
    PERFORM pg_advisory_xact_lock(1651995254, hashtext('assignment/' || NEW.machine));
    SELECT coalesce(max(number), 0) + 1 INTO NEW.number FROM assignment_revision WHERE machine = NEW.machine;
  END IF;
  RETURN NEW;
END
$$;

-- A fragment revision (§3; compilation §2, §5): its sanitized document, written by a draft update,
-- and the embedded documents it identifies, as compilation §5.2 declares them: a JSON array of
-- {"path", "format"}, which its reference rows do not hold. It names its fragment by cluster and
-- name, since the head may not exist until publication.
--
-- A shared (library) fragment or profile, its heads and revisions, belongs to no cluster
-- (persistence-api.md §3.1.1). A composite key over a null column is not checked, so every key
-- that must hold for them too is over `owner`: the cluster, or 'library', which no cluster id is.
CREATE TABLE fragment_revision (
  id         text PRIMARY KEY CHECK (id ~ '^frv_[a-z2-7]{26}$'),
  cluster    text REFERENCES cluster (id),
  owner      text NOT NULL GENERATED ALWAYS AS (coalesce(cluster, 'library')) STORED,
  name       source_name NOT NULL,
  layer      fragment_layer NOT NULL,
  document   text NOT NULL CHECK (document <> ''),
  author     text NOT NULL REFERENCES principal (id),
  created_at timestamptz NOT NULL,
  writer     xid8 NOT NULL,
  number     integer NOT NULL CHECK (number >= 1),
  embedded   jsonb NOT NULL CHECK (jsonb_typeof(embedded) = 'array'),
  -- The Talos configuration contract a shared revision is made for, in a cluster's own form
  -- (`v1.14`); null for a cluster's own revision, whose cluster decides. The write route requires it
  -- with a shared name's first revision (persistence-api.md §3.1.1).
  contract   text CHECK (contract IS NULL OR (contract ~ '^v[0-9]{1,4}\.[0-9]{1,4}$' AND cluster IS NULL)),
  UNIQUE (id, owner),
  UNIQUE (id, owner, name),
  UNIQUE (id, owner, name, layer),
  UNIQUE (owner, name, number)
);
CALL make_immutable('fragment_revision');
CREATE TRIGGER writer BEFORE INSERT ON fragment_revision FOR EACH ROW EXECUTE FUNCTION stamp_revision_writer();
CREATE TRIGGER number BEFORE INSERT ON fragment_revision FOR EACH ROW EXECUTE FUNCTION stamp_revision_number();

-- A fragment revision's reference rows, as import_base_reference's (compilation §5.1, §5.2; §6.4).
CREATE TABLE fragment_reference (
  revision   text NOT NULL REFERENCES fragment_revision (id),
  name       text NOT NULL CHECK (name ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?(/[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$'
               AND octet_length(name) <= 256),
  kind       text NOT NULL CHECK (kind IN ('string', 'integer', 'boolean', 'mapping')),
  version    integer NOT NULL CHECK (version >= 1),
  encoding   text CHECK (encoding = 'base64'),
  generation text NOT NULL CHECK (generation ~ '^gen/cl_[a-z2-7]{26}/ing_[a-z2-7]{26}/[A-Za-z0-9_-]{1,128}$'),
  PRIMARY KEY (revision, name),
  CHECK (encoding IS NULL OR kind = 'string')
);
CALL make_immutable('fragment_reference');
CREATE TRIGGER with_revision BEFORE INSERT ON fragment_reference
  FOR EACH ROW EXECUTE FUNCTION refuse_late_revision_row('fragment_revision');

-- A profile revision: fragment revisions in order (§3.1). A pin stays in its profile's cluster, or
-- is a shared revision, which a cluster's profile says (`library`) and a shared profile can only.
CREATE TABLE profile_revision (
  id         text PRIMARY KEY CHECK (id ~ '^prv_[a-z2-7]{26}$'),
  cluster    text REFERENCES cluster (id),
  owner      text NOT NULL GENERATED ALWAYS AS (coalesce(cluster, 'library')) STORED,
  name       source_name NOT NULL,
  author     text NOT NULL REFERENCES principal (id),
  created_at timestamptz NOT NULL,
  writer     xid8 NOT NULL,
  number     integer NOT NULL CHECK (number >= 1),
  UNIQUE (id, owner),
  UNIQUE (id, owner, name),
  UNIQUE (owner, name, number)
);
CALL make_immutable('profile_revision');
CREATE TRIGGER writer BEFORE INSERT ON profile_revision FOR EACH ROW EXECUTE FUNCTION stamp_revision_writer();
CREATE TRIGGER number BEFORE INSERT ON profile_revision FOR EACH ROW EXECUTE FUNCTION stamp_revision_number();

CREATE TABLE profile_revision_fragment (
  revision          text NOT NULL,
  cluster           text,
  library           boolean NOT NULL DEFAULT false,
  position          integer NOT NULL CHECK (position >= 0),
  fragment_revision text NOT NULL,
  owner             text NOT NULL GENERATED ALWAYS AS (coalesce(cluster, 'library')) STORED,
  fragment_owner    text NOT NULL
    GENERATED ALWAYS AS (CASE WHEN library OR cluster IS NULL THEN 'library' ELSE cluster END) STORED,
  PRIMARY KEY (revision, position),
  UNIQUE (revision, fragment_revision),
  FOREIGN KEY (revision, owner) REFERENCES profile_revision (id, owner),
  FOREIGN KEY (fragment_revision, fragment_owner) REFERENCES fragment_revision (id, owner)
);
CALL make_immutable('profile_revision_fragment');
CREATE TRIGGER with_revision BEFORE INSERT ON profile_revision_fragment
  FOR EACH ROW EXECUTE FUNCTION refuse_late_revision_row('profile_revision');

-- An assignment revision: a machine's profiles, then its fragments per layer, each by name (§3.1).
CREATE TABLE assignment_revision (
  id         text PRIMARY KEY CHECK (id ~ '^asr_[a-z2-7]{26}$'),
  cluster    text NOT NULL,
  machine    text NOT NULL,
  author     text NOT NULL REFERENCES principal (id),
  created_at timestamptz NOT NULL,
  writer     xid8 NOT NULL,
  number     integer NOT NULL CHECK (number >= 1),
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster),
  UNIQUE (id, cluster),
  UNIQUE (id, cluster, machine),
  UNIQUE (machine, number)
);
CALL make_immutable('assignment_revision');
CREATE TRIGGER writer BEFORE INSERT ON assignment_revision FOR EACH ROW EXECUTE FUNCTION stamp_revision_writer();
CREATE TRIGGER number BEFORE INSERT ON assignment_revision FOR EACH ROW EXECUTE FUNCTION stamp_revision_number();

CREATE TABLE assignment_revision_profile (
  revision text NOT NULL REFERENCES assignment_revision (id),
  position integer NOT NULL CHECK (position >= 0),
  profile  source_name NOT NULL,
  PRIMARY KEY (revision, position),
  UNIQUE (revision, profile)
);
CALL make_immutable('assignment_revision_profile');
CREATE TRIGGER with_revision BEFORE INSERT ON assignment_revision_profile
  FOR EACH ROW EXECUTE FUNCTION refuse_late_revision_row('assignment_revision');

CREATE TABLE assignment_revision_fragment (
  revision text NOT NULL REFERENCES assignment_revision (id),
  layer    fragment_layer NOT NULL,
  position integer NOT NULL CHECK (position >= 0),
  fragment source_name NOT NULL,
  PRIMARY KEY (revision, layer, position),
  UNIQUE (revision, fragment)
);
CALL make_immutable('assignment_revision_fragment');
CREATE TRIGGER with_revision BEFORE INSERT ON assignment_revision_fragment
  FOR EACH ROW EXECUTE FUNCTION refuse_late_revision_row('assignment_revision');

-- Heads (§3.1, §4.1): one per name in a cluster or in the library, or per machine, pointing at a
-- revision of that name (and, for a fragment, layer) in that scope; a removal sets the pointer to
-- NULL and keeps the head. The (id, owner, name) and (id, cluster, machine) keys are the ones a
-- release's sources name.
CREATE TABLE fragment (
  id               text PRIMARY KEY CHECK (id ~ '^frg_[a-z2-7]{26}$'),
  cluster          text REFERENCES cluster (id),
  scope            text NOT NULL CONSTRAINT fragment_cluster_scope
                     CHECK (scope IN ('cluster', 'library') AND (scope = 'cluster') = (cluster IS NOT NULL)),
  name             source_name NOT NULL,
  layer            fragment_layer NOT NULL,
  head_revision_id text,
  head_revision    integer NOT NULL CHECK (head_revision >= 1),
  etag_token       text NOT NULL CHECK (etag_token ~ '^[a-z2-7]{26}$'),
  created_at       timestamptz NOT NULL,
  owner            text NOT NULL GENERATED ALWAYS AS (coalesce(cluster, 'library')) STORED,
  UNIQUE (owner, name),
  UNIQUE (id, owner, name),
  CONSTRAINT fragment_head_revision FOREIGN KEY (head_revision_id, owner, name, layer)
    REFERENCES fragment_revision (id, owner, name, layer)
);

CREATE TABLE profile (
  id               text PRIMARY KEY CHECK (id ~ '^prf_[a-z2-7]{26}$'),
  cluster          text REFERENCES cluster (id),
  scope            text NOT NULL CONSTRAINT profile_cluster_scope
                     CHECK (scope IN ('cluster', 'library') AND (scope = 'cluster') = (cluster IS NOT NULL)),
  name             source_name NOT NULL,
  head_revision_id text,
  head_revision    integer NOT NULL CHECK (head_revision >= 1),
  etag_token       text NOT NULL CHECK (etag_token ~ '^[a-z2-7]{26}$'),
  created_at       timestamptz NOT NULL,
  owner            text NOT NULL GENERATED ALWAYS AS (coalesce(cluster, 'library')) STORED,
  UNIQUE (owner, name),
  UNIQUE (id, owner, name),
  FOREIGN KEY (head_revision_id, owner, name) REFERENCES profile_revision (id, owner, name)
);

-- A cluster's adoption of a shared fragment or profile (§3, §3.1.1): the shared revision the cluster
-- compiles under that name, and its own counter and token (§4.1). A removal sets the revision to
-- NULL and keeps the row. Its head and revision are shared ones of that name.
CREATE TABLE library_adoption (
  cluster           text NOT NULL REFERENCES cluster (id),
  kind              text NOT NULL CHECK (kind IN ('fragment', 'profile')),
  name              source_name NOT NULL,
  fragment          text,
  profile           text,
  fragment_revision text,
  profile_revision  text,
  adoption_revision integer NOT NULL CHECK (adoption_revision >= 1),
  etag_token        text NOT NULL CHECK (etag_token ~ '^[a-z2-7]{26}$'),
  owner             text NOT NULL GENERATED ALWAYS AS ('library') STORED,
  PRIMARY KEY (cluster, kind, name),
  CONSTRAINT library_adoption_shape CHECK (
    (kind <> 'fragment' OR (fragment IS NOT NULL AND profile IS NULL AND profile_revision IS NULL)) AND
    (kind <> 'profile' OR (profile IS NOT NULL AND fragment IS NULL AND fragment_revision IS NULL))),
  FOREIGN KEY (fragment, owner, name) REFERENCES fragment (id, owner, name),
  FOREIGN KEY (profile, owner, name) REFERENCES profile (id, owner, name),
  FOREIGN KEY (fragment_revision, owner, name) REFERENCES fragment_revision (id, owner, name),
  FOREIGN KEY (profile_revision, owner, name) REFERENCES profile_revision (id, owner, name)
);

CREATE TABLE assignment (
  id               text PRIMARY KEY CHECK (id ~ '^asg_[a-z2-7]{26}$'),
  cluster          text NOT NULL,
  machine          text NOT NULL UNIQUE,
  head_revision_id text,
  head_revision    integer NOT NULL CHECK (head_revision >= 1),
  etag_token       text NOT NULL CHECK (etag_token ~ '^[a-z2-7]{26}$'),
  created_at       timestamptz NOT NULL,
  UNIQUE (id, cluster, machine),
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster),
  FOREIGN KEY (head_revision_id, cluster, machine) REFERENCES assignment_revision (id, cluster, machine)
);

-- A draft's fragment, profile and assignment entries (§3.1), set by T1: the proposed revision, or
-- none for a removal, and the base, the head revision the author edited from (NULL: absent). One
-- entry per machine, and per name one at cluster scope and one at shared (library) scope
-- (§3.1.1), whose revision belongs to no cluster; a shared edit's adoption_base is the counter of
-- the cluster's adoption it was edited from (NULL: no adoption). The shared slot of a name holds a
-- shared edit or, with adoption, an adoption entry (a revision) or removal (none), whose base is
-- the cluster's adoption counter. detached marks the cluster entry a detachment wrote, whose pins
-- publication refuses under its own rule. Import base entries stay in draft_entry.
CREATE TABLE draft_source_entry (
  draft               text NOT NULL,
  cluster             text NOT NULL,
  kind                text NOT NULL,
  name                source_name,
  machine             text,
  fragment_revision   text,
  profile_revision    text,
  assignment_revision text,
  base                integer CHECK (base >= 1),
  scope               text NOT NULL DEFAULT 'cluster' CHECK (scope IN ('cluster', 'library')),
  adoption_base       integer CHECK (adoption_base >= 1),
  adoption            boolean NOT NULL DEFAULT false,
  detached            boolean NOT NULL DEFAULT false,
  owner               text NOT NULL GENERATED ALWAYS AS (CASE scope WHEN 'library' THEN 'library' ELSE cluster END) STORED,
  CONSTRAINT draft_source_entry_library CHECK (
    (scope <> 'library' OR kind <> 'assignment') AND
    (adoption_base IS NULL OR (scope = 'library' AND coalesce(fragment_revision, profile_revision) IS NOT NULL))),
  -- A removal of an adoption always has the counter it was staged from.
  CONSTRAINT draft_source_entry_adoption CHECK (NOT adoption OR (scope = 'library' AND adoption_base IS NULL
    AND (base IS NOT NULL OR coalesce(fragment_revision, profile_revision) IS NOT NULL))),
  CONSTRAINT draft_source_entry_detached CHECK (NOT detached OR
    (scope = 'cluster' AND coalesce(fragment_revision, profile_revision) IS NOT NULL)),
  CONSTRAINT draft_source_entry_shape CHECK (
    (kind = 'fragment' AND name IS NOT NULL AND machine IS NULL
      AND profile_revision IS NULL AND assignment_revision IS NULL) OR
    (kind = 'profile' AND name IS NOT NULL AND machine IS NULL
      AND fragment_revision IS NULL AND assignment_revision IS NULL) OR
    (kind = 'assignment' AND name IS NULL AND machine IS NOT NULL
      AND fragment_revision IS NULL AND profile_revision IS NULL)),
  FOREIGN KEY (draft, cluster) REFERENCES draft (id, cluster),
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster),
  FOREIGN KEY (fragment_revision, owner, name) REFERENCES fragment_revision (id, owner, name),
  FOREIGN KEY (profile_revision, owner, name) REFERENCES profile_revision (id, owner, name),
  FOREIGN KEY (assignment_revision, cluster, machine) REFERENCES assignment_revision (id, cluster, machine)
);
CREATE UNIQUE INDEX draft_source_entry_name ON draft_source_entry (draft, kind, name, scope) WHERE kind <> 'assignment';
CREATE UNIQUE INDEX draft_source_entry_machine ON draft_source_entry (draft, machine) WHERE kind = 'assignment';

-- Releases (§3, §6.2, §7.3; compilation.md §9, §10.2, §11; dependency monitor §5.1) -------------

-- A release and its machines, sources and dependency records, written only by the publication
-- commit (T3), and the dependency status it seeds.

-- A release's rows are written in the transaction that writes the release (§3), as a revision's
-- are: this refuses an INSERT that would add to a committed release, with make_immutable's
-- SQLSTATE, and one naming a release this transaction cannot see, at once.
CREATE FUNCTION refuse_late_release_row() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  w xid8;
BEGIN
  SELECT writer INTO w FROM release WHERE id = NEW.release;
  IF w IS NULL THEN
    RAISE EXCEPTION 'table %: no such release', TG_TABLE_NAME USING ERRCODE = 'foreign_key_violation';
  ELSIF w <> pg_current_xact_id() THEN
    RAISE EXCEPTION 'table %: a row of a committed release is refused', TG_TABLE_NAME USING ERRCODE = 'BW001';
  END IF;
  RETURN NEW;
END
$$;

-- A release (§3, §6.2): one cluster's draft revision, published once (choice §17.10), by the
-- publish operation that committed it. digest is the content digest over its metadata and its
-- machines' configuration digests, never over ciphertext (§6.2). The renderer and contract record
-- (compilation §10.2): the target contract, the machinery module's version and checksum, and the
-- Kubernetes version; each machine's validation mode is its row's. Its publisher is the principal
-- that requested the publish operation, in the role it requested it in.
CREATE TABLE release (
  id                 text PRIMARY KEY CHECK (id ~ '^rel_[a-z2-7]{26}$'),
  cluster            text NOT NULL REFERENCES cluster (id),
  draft              text NOT NULL,
  draft_revision     integer NOT NULL CHECK (draft_revision >= 1),
  digest             bytea NOT NULL CHECK (length(digest) = 32),
  contract           text NOT NULL CHECK (contract ~ '^v[0-9]{1,4}\.[0-9]{1,4}$'),
  -- A canonical Go module version (semver): no empty part, no leading zero in a numeric part.
  machinery_version  text NOT NULL CHECK (length(machinery_version) <= 80 AND machinery_version ~
                       '^v(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})(-(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(\.(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*)?$'),
  -- The go.sum hash of the machinery module: h1: and the base64 of a SHA-256.
  machinery_checksum text NOT NULL CHECK (machinery_checksum ~ '^h1:[A-Za-z0-9+/]{43}=$'),
  kubernetes_version text NOT NULL CHECK (kubernetes_version ~ '^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$'),
  operation          text NOT NULL UNIQUE,
  operation_kind     text NOT NULL DEFAULT 'publish' CHECK (operation_kind = 'publish'),
  published_by       text NOT NULL REFERENCES principal (id),
  published_role     text NOT NULL CHECK (published_role = 'publisher'),
  epoch              text NOT NULL REFERENCES recovery_epoch (epoch),
  published_at       timestamptz NOT NULL,
  writer             xid8 NOT NULL,
  UNIQUE (draft, draft_revision),
  UNIQUE (id, cluster),
  UNIQUE (id, draft),
  FOREIGN KEY (draft, cluster) REFERENCES draft (id, cluster),
  -- The publish operation of this draft revision, so a retry finds the release by its operation's
  -- natural key (§6.2), requested by its publisher.
  CONSTRAINT release_operation FOREIGN KEY (operation, operation_kind, draft, draft_revision, published_by, published_role)
    REFERENCES operation (id, kind, draft, draft_revision, created_by, created_role)
);
CALL make_immutable('release');
CREATE TRIGGER writer BEFORE INSERT ON release FOR EACH ROW EXECUTE FUNCTION stamp_revision_writer();

-- The one cycle: a draft names the release that published it (§6.2), and the release its draft.
ALTER TABLE draft ADD FOREIGN KEY (release, id) REFERENCES release (id, draft);

-- A release names each head it used once, as its sources (§6.2): the revision (NULL: removed) and
-- the head revision the release left it at. A head the release introduces is inserted later in the
-- same transaction, so the head keys are checked at commit.
--
-- A shared name's source (scope library, §3.1.1) has no head revision: it records the cluster's
-- adoption, as its counter and the revision adopted before the release (`previous_*`). A fragment
-- that only a shared profile revision pins has no adoption, so neither.
CREATE TABLE release_source (
  release             text NOT NULL,
  cluster             text NOT NULL,
  kind                text NOT NULL CHECK (kind IN ('fragment', 'profile', 'assignment')),
  fragment            text,
  profile             text,
  assignment          text,
  name                source_name,
  machine             text,
  fragment_revision   text,
  profile_revision    text,
  assignment_revision text,
  head_revision       integer CHECK (head_revision >= 1),
  scope               text NOT NULL DEFAULT 'cluster' CHECK (scope IN ('cluster', 'library')),
  adoption_revision   integer CHECK (adoption_revision >= 1),
  previous_fragment_revision text,
  previous_profile_revision  text,
  owner               text NOT NULL GENERATED ALWAYS AS (CASE scope WHEN 'library' THEN 'library' ELSE cluster END) STORED,
  CONSTRAINT release_source_scope CHECK (
    (scope <> 'cluster' OR (head_revision IS NOT NULL AND adoption_revision IS NULL
      AND previous_fragment_revision IS NULL AND previous_profile_revision IS NULL)) AND
    (scope <> 'library' OR (head_revision IS NULL AND kind <> 'assignment'
      AND (adoption_revision IS NOT NULL
        OR (kind = 'fragment' AND fragment_revision IS NOT NULL AND previous_fragment_revision IS NULL))))),
  CONSTRAINT release_source_previous CHECK (
    (previous_fragment_revision IS NULL OR kind = 'fragment') AND
    (previous_profile_revision IS NULL OR kind = 'profile')),
  -- Each kind's shape is an implication, so a row of an unknown kind is refused by the kind check
  -- alone.
  CONSTRAINT release_source_shape CHECK (
    (kind <> 'fragment' OR (fragment IS NOT NULL AND name IS NOT NULL AND profile IS NULL AND assignment IS NULL
      AND machine IS NULL AND profile_revision IS NULL AND assignment_revision IS NULL)) AND
    (kind <> 'profile' OR (profile IS NOT NULL AND name IS NOT NULL AND fragment IS NULL AND assignment IS NULL
      AND machine IS NULL AND fragment_revision IS NULL AND assignment_revision IS NULL)) AND
    (kind <> 'assignment' OR (assignment IS NOT NULL AND machine IS NOT NULL AND fragment IS NULL AND profile IS NULL
      AND name IS NULL AND fragment_revision IS NULL AND profile_revision IS NULL))),
  UNIQUE (release, profile),
  UNIQUE (release, assignment),
  UNIQUE (release, fragment_revision),
  UNIQUE (release, machine, assignment_revision),
  FOREIGN KEY (release, cluster) REFERENCES release (id, cluster),
  FOREIGN KEY (fragment, owner, name) REFERENCES fragment (id, owner, name) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (profile, owner, name) REFERENCES profile (id, owner, name) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (assignment, cluster, machine) REFERENCES assignment (id, cluster, machine) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (fragment_revision, owner, name) REFERENCES fragment_revision (id, owner, name),
  FOREIGN KEY (profile_revision, owner, name) REFERENCES profile_revision (id, owner, name),
  FOREIGN KEY (previous_fragment_revision, owner, name) REFERENCES fragment_revision (id, owner, name),
  FOREIGN KEY (previous_profile_revision, owner, name) REFERENCES profile_revision (id, owner, name),
  FOREIGN KEY (assignment_revision, cluster, machine) REFERENCES assignment_revision (id, cluster, machine)
);
-- A release names each fragment head once, except that a shared head may also carry pin-only rows
-- (scope library, no adoption counter): the other revisions its shared profile revisions pin
-- (§3.1.1), which need not be the one the release composes.
CREATE UNIQUE INDEX release_source_fragment ON release_source (release, fragment)
  WHERE scope = 'cluster' OR adoption_revision IS NOT NULL;
CALL make_immutable('release_source');
CREATE TRIGGER with_release BEFORE INSERT ON release_source
  FOR EACH ROW EXECUTE FUNCTION refuse_late_release_row();

-- A release's sources are the ones its compilation used (§3.1): each fragment revision a profile
-- source pins is a fragment source of the release, and each name an assignment source selects is a
-- source of the release with a revision, a fragment one under the layer its revision carries. The
-- sources are written in any order, so this is checked at commit.
CREATE FUNCTION require_release_selection() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.profile_revision IS NOT NULL AND EXISTS (
       SELECT FROM profile_revision_fragment p WHERE p.revision = NEW.profile_revision AND NOT EXISTS (
         SELECT FROM release_source s WHERE s.release = NEW.release AND s.fragment_revision = p.fragment_revision)) THEN
    RAISE EXCEPTION 'release_source: a profile pinning a fragment revision the release does not name is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_source_pin', TABLE = 'release_source';
  END IF;
  IF NEW.assignment_revision IS NOT NULL AND (EXISTS (
       SELECT FROM assignment_revision_profile a WHERE a.revision = NEW.assignment_revision AND NOT EXISTS (
         SELECT FROM release_source s WHERE s.release = NEW.release AND s.kind = 'profile' AND s.name = a.profile
           AND s.profile_revision IS NOT NULL))
     OR EXISTS (
       SELECT FROM assignment_revision_fragment a WHERE a.revision = NEW.assignment_revision AND NOT EXISTS (
         SELECT FROM release_source s JOIN fragment_revision f ON f.id = s.fragment_revision
         WHERE s.release = NEW.release AND s.name = a.fragment AND f.layer = a.layer
           AND (s.scope = 'cluster' OR s.adoption_revision IS NOT NULL)))) THEN
    RAISE EXCEPTION 'release_source: an assignment selecting a name the release does not name is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_source_selection', TABLE = 'release_source';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER selection AFTER INSERT ON release_source DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION require_release_selection();

-- A machine of a release (§3; compilation §11): its import base and assignment revisions, the
-- mode it was validated in, its artifact ciphertext and the ciphertext's SHA-256, the SHA-256 of
-- the plaintext configuration (§1.1), and its review data: the redacted configuration and the
-- provenance records (compilation §8.2, §8.3), which hold no value. A configuration that could
-- not be redacted is NULL: it shows nothing and says so (§8.3). key_version is the Transit key
-- version the ciphertext names, of up to 19 digits; one past the bigint range is NULL and refused.
-- key_name is the Transit key the ciphertext was encrypted under, which the ciphertext names only
-- by version (compilation §9); its encryption dependency names that key at that version, not
-- another key retained at the same version, which the monitor would report while the artifact's
-- own key is blocked or lost (dependency monitor §3). The key name's form is its status row's,
-- which the dependency's status key binds. Its assignment revision is the one its release's
-- assignment source names, inserted later in the transaction.
CREATE TABLE release_machine (
  publication_observation text NOT NULL,
  release              text NOT NULL,
  cluster              text NOT NULL,
  machine              text NOT NULL,
  import_base_revision text NOT NULL,
  assignment_revision  text,
  mode                 text NOT NULL CHECK (mode IN ('metal', 'container', 'cloud')),
  ciphertext           text NOT NULL CHECK (ciphertext ~ '^vault:v[1-9][0-9]{0,18}:[A-Za-z0-9+/]+={0,2}$'),
  key_version          bigint GENERATED ALWAYS AS (CASE
                         WHEN substring(ciphertext FROM '^vault:v([0-9]{1,19}):')::numeric <= 9223372036854775807
                         THEN substring(ciphertext FROM '^vault:v([0-9]{1,19}):')::bigint END) STORED,
  CONSTRAINT release_machine_key_version CHECK (key_version IS NOT NULL),
  ciphertext_digest    bytea NOT NULL CHECK (length(ciphertext_digest) = 32),
  configuration_digest bytea NOT NULL CHECK (length(configuration_digest) = 32),
  redacted             text CHECK (redacted <> ''),
  provenance           jsonb NOT NULL CHECK (jsonb_typeof(provenance) = 'array'),
  key_name             text NOT NULL,
  -- Whether the compiled configuration and the import base hold the same documents, keys and
  -- values and differ in form only (compilation.md §6), decided at publication on the plaintext.
  -- A release published before this column existed reads false: it differs.
  form_only            boolean NOT NULL DEFAULT false,
  -- Where the machine's hostname came from (compilation §6.1 item 2) and, for machine-name, the
  -- name used: a fact about the release, never read again from the machine. A release is
  -- immutable, so a value outside the enumeration is refused at commit; the release read checks it
  -- again and answers 500 (persistence-api.md §9.2). Nothing writes unrecorded: it is the value a
  -- release made before the record would read.
  hostname_source      text NOT NULL
    CONSTRAINT release_machine_hostname_source CHECK (hostname_source IN ('machine-name', 'configuration', 'none', 'legacy-stable', 'unrecorded')),
  hostname_name        text CHECK (hostname_name <> ''),
  CONSTRAINT release_machine_hostname_name CHECK ((hostname_source = 'machine-name') = (hostname_name IS NOT NULL)),
  -- The Kubernetes node name the release gives the machine (compilation §6.1 item 6, persistence-api.md
  -- §9.3), and whether it was recorded: a release made before the record reads false, which the column
  -- default gives and nothing updates (the table is immutable). A recorded NULL is "not compared" (a
  -- secret or a redacted value is an input, the review is withheld in whole, or nothing sets a hostname);
  -- a name implies recorded.
  node_name_recorded   boolean NOT NULL DEFAULT false,
  node_name            text CHECK (node_name <> ''),
  CONSTRAINT release_machine_node_name CHECK (node_name IS NULL OR node_name_recorded),
  -- The compiled artifact's role: the machine.type of the composed configuration, read at publication
  -- (persistence-api.md §10.3.3), which the import base's role does not decide, since a fragment can
  -- change the type; null when it names no single one of the two.
  machine_role         text CHECK (machine_role IN ('controlplane', 'worker')),
  -- The Applied digest this release was found equal to in content when it was published
  -- (persistence-api.md §17.87): the machine's Applied release held the same import base, assignment
  -- and source revisions, and the two redacted configurations hold the same documents, keys and
  -- values. Null when it was not found equal, or was published before the column existed. A machine
  -- read uses it only while it still equals the machine's Applied digest.
  content_equal_applied bytea CHECK (length(content_equal_applied) = 32),
  PRIMARY KEY (release, machine),
  UNIQUE (release, machine, import_base_revision),
  UNIQUE (release, machine, key_name, key_version),
  FOREIGN KEY (release, cluster) REFERENCES release (id, cluster),
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster),
  -- Each machine validates in its recorded platform mode (§3.3).
  CONSTRAINT release_machine_platform FOREIGN KEY (machine, mode) REFERENCES machine (id, platform),
  FOREIGN KEY (import_base_revision, machine) REFERENCES import_base_revision (id, machine),
  FOREIGN KEY (assignment_revision, cluster, machine) REFERENCES assignment_revision (id, cluster, machine),
  CONSTRAINT release_machine_assignment_source
    FOREIGN KEY (release, machine, assignment_revision) REFERENCES release_source (release, machine, assignment_revision)
    DEFERRABLE INITIALLY DEFERRED
);
CALL make_immutable('release_machine');
CREATE TRIGGER with_release BEFORE INSERT ON release_machine
  FOR EACH ROW EXECUTE FUNCTION refuse_late_release_row();

-- Each machine's artifact has its encryption dependency (compilation §9), written later in the
-- release's transaction, so this is checked at commit; the dependency key binds its key and version.
CREATE FUNCTION require_encryption_dependency() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT FROM dependency
                 WHERE release = NEW.release AND machine = NEW.machine AND kind = 'encryption') THEN
    RAISE EXCEPTION 'release_machine: a machine without its encryption dependency is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_machine_encryption', TABLE = 'release_machine';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER encryption AFTER INSERT ON release_machine DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION require_encryption_dependency();

-- A machine's Desired, Applied (release, verified configuration digest and source) and baseline
-- revision (§3; execution and recovery, Desired, Applied and Observed). The baseline revision is
-- a per-machine counter that every change of Applied advances, by a completed operation or an
-- adoption record, and a machine with no Applied has none (execution and recovery §2). Desired and
-- Applied each name a release that covers the machine. drift_due is the time from which the next
-- drift observation of the loop may start (PA §5.1, drift claim): scheduling state, which no revision
-- covers.
CREATE TABLE machine_state (
  machine           text PRIMARY KEY REFERENCES machine (id),
  revision          integer NOT NULL DEFAULT 1 CHECK (revision >= 1),
  desired           text CHECK (desired ~ '^rel_[a-z2-7]{26}$'),
  applied_release   text CHECK (applied_release ~ '^rel_[a-z2-7]{26}$'),
  applied_digest    bytea CHECK (length(applied_digest) = 32),
  applied_source    text CHECK (applied_source IN ('operation', 'adoption')),
  baseline_revision integer CHECK (baseline_revision >= 1),
  drift_due         timestamptz,
  CHECK ((applied_release IS NULL) = (applied_digest IS NULL)
     AND (applied_release IS NULL) = (applied_source IS NULL)
     AND (applied_release IS NULL) = (baseline_revision IS NULL)),
  FOREIGN KEY (desired, machine) REFERENCES release_machine (release, machine),
  FOREIGN KEY (applied_release, machine) REFERENCES release_machine (release, machine)
);

-- Plans and approvals (§3, §8.1; execution and recovery §2, §3, §4.1, §6.3) ----------------------

-- A plan (execution and recovery §2): an immutable binding of one machine to one release, created
-- by a publisher, approved once per epoch, and committed to at most one operation. What it binds
-- that an immutable record already holds (the release's machine digests and key, its import base,
-- its contract, the machine's identity and cluster) it names by reference; what can change later
-- (the endpoint, the assignment revision, the desired release, the baseline revision and the
-- expected pre-dispatch configuration digest) it copies. An apply-config plan carries its mode,
-- its deadlines and attempt limit, and the baseline it was planned against; an adopt plan (§6.3)
-- carries none of them, except that a drifted machine's binds its baseline revision with its open
-- drift record. An apply-config plan binding a drift record is a revert (§6.4), expecting the
-- drifted digest. The PoC's approval policy is one approver and its rollout limit one
-- (choice §10.5). Each plan is exactly one plan entry on its machine's timeline.
CREATE TABLE plan (
  id                    text PRIMARY KEY CHECK (id ~ '^pln_[a-z2-7]{26}$'),
  cluster               text NOT NULL,
  machine               text NOT NULL,
  kind                  text NOT NULL CHECK (kind IN ('apply-config', 'adopt')),
  mode                  text CHECK (mode = 'no-reboot'),
  release               text NOT NULL,
  assignment_revision   text NOT NULL,
  desired_release       text,
  baseline_revision     integer CHECK (baseline_revision >= 1),
  -- The open drift record an adopt plan of a drifted machine or a revert binds, by its opening
  -- entry's revision.
  drift_record          bigint,
  expected_digest       bytea CHECK (length(expected_digest) = 32),
  route                 talos_endpoint NOT NULL,
  max_observation_age   interval NOT NULL CHECK (max_observation_age > interval '0'),
  check_validity        interval NOT NULL CHECK (check_validity > interval '0'),
  transport_deadline    interval CHECK (transport_deadline > interval '0'),
  verification_deadline interval CHECK (verification_deadline > interval '0'),
  max_attempts          integer CHECK (max_attempts >= 1),
  rollout_limit         integer NOT NULL DEFAULT 1 CHECK (rollout_limit = 1),
  expires_at            timestamptz NOT NULL,
  idempotency_key       text NOT NULL CHECK (idempotency_key ~ '^[A-Za-z0-9_-]{16,128}$'),
  approval_policy       text NOT NULL CHECK (approval_policy = 'one-approver'),
  created_by            text NOT NULL,
  created_by_kind       text NOT NULL,
  created_role          text NOT NULL CHECK (created_role = 'publisher'),
  epoch                 text NOT NULL REFERENCES recovery_epoch (epoch),
  created_at            timestamptz NOT NULL,
  -- The evidence the plan was created on: a JSON object, never JSON null.
  evidence              jsonb NOT NULL CHECK (jsonb_typeof(evidence) = 'object'),
  revision              bigint NOT NULL,
  entry_kind            text NOT NULL GENERATED ALWAYS AS ('plan') STORED,
  CHECK (expires_at > created_at),
  -- IS NOT NULL is spelled out: a CHECK passes when its expression is NULL.
  CONSTRAINT plan_kind_bindings CHECK (
    (kind <> 'apply-config' OR (mode IS NOT NULL AND desired_release IS NOT NULL AND desired_release = release
      AND baseline_revision IS NOT NULL AND expected_digest IS NOT NULL AND transport_deadline IS NOT NULL
      AND verification_deadline IS NOT NULL AND transport_deadline <= verification_deadline
      AND max_attempts IS NOT NULL)) AND
    (kind <> 'adopt' OR (mode IS NULL AND (baseline_revision IS NULL) = (drift_record IS NULL) AND expected_digest IS NULL
      AND transport_deadline IS NULL AND verification_deadline IS NULL AND max_attempts IS NULL))),
  UNIQUE (created_by, idempotency_key),
  UNIQUE (id, kind, machine, cluster),
  UNIQUE (id, machine),
  UNIQUE (id, created_by),
  UNIQUE (id, machine, route),
  -- Each record is its own timeline entry (execution and recovery §4.1).
  UNIQUE (machine, revision),
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster),
  FOREIGN KEY (release, cluster) REFERENCES release (id, cluster),
  FOREIGN KEY (release, machine) REFERENCES release_machine (release, machine),
  FOREIGN KEY (desired_release, machine) REFERENCES release_machine (release, machine),
  FOREIGN KEY (assignment_revision, cluster, machine) REFERENCES assignment_revision (id, cluster, machine),
  FOREIGN KEY (created_by, created_by_kind) REFERENCES principal (id, kind),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('plan');

-- The self-approval reasons an approval records (§8.1, choice §17.21), each at most once.
CREATE FUNCTION self_approval_reasons(r text[]) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
  SELECT r <@ ARRAY['created-plan', 'published', 'authored-change', 'authored-reused', 'owned-automation']::text[]
    AND cardinality(r) = (SELECT count(DISTINCT x) FROM unnest(r) x)
$$;

-- An approval: one per plan and epoch, with every self-approval reason that held (§8.1). It is
-- either a person's (T5a), by a human warden under an act, or a standing rule's (T4,
-- §10.3.3), naming the rule and its author, of the rule's epoch, with no approver, role or act.
-- `authority` is the principal whose standing the approval depends on, either one. It is one
-- approval entry on the plan's machine's timeline. The act is written after the effect in the same
-- transaction, so its reference is checked at commit.
CREATE TABLE approval (
  id            text PRIMARY KEY CHECK (id ~ '^apr_[a-z2-7]{26}$'),
  plan          text NOT NULL,
  machine       text NOT NULL,
  approver      text,
  approver_kind text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role          text CHECK (role = 'warden'),
  rule          text,
  rule_author   text,
  authority     text NOT NULL GENERATED ALWAYS AS (coalesce(approver, rule_author)) STORED,
  epoch         text NOT NULL REFERENCES recovery_epoch (epoch),
  self_approval text[] NOT NULL CONSTRAINT approval_self_approval CHECK (self_approval_reasons(self_approval)),
  -- Not unique: one act approves the plans it names, one approval each (T5k).
  act           text REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  at            timestamptz NOT NULL,
  revision      bigint NOT NULL,
  entry_kind    text NOT NULL GENERATED ALWAYS AS ('approval') STORED,
  CONSTRAINT approval_by_person_or_rule CHECK (
    (approver IS NOT NULL) = (role IS NOT NULL) AND (approver IS NOT NULL) = (act IS NOT NULL)
    AND (rule IS NOT NULL) = (rule_author IS NOT NULL) AND (approver IS NULL) = (rule IS NOT NULL)),
  UNIQUE (plan, epoch),
  UNIQUE (id, plan),
  UNIQUE (id, plan, epoch),
  UNIQUE (machine, revision),
  FOREIGN KEY (plan, machine) REFERENCES plan (id, machine),
  FOREIGN KEY (approver, approver_kind) REFERENCES principal (id, kind),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('approval');

-- A plan's state (execution and recovery §2): the one mutable plan table. An approved, committed
-- or revoked plan names its current approval; a committed plan names its one operation; a revoked,
-- cancelled or expired plan names why. Its rows are never deleted.
CREATE TABLE plan_state (
  plan       text PRIMARY KEY REFERENCES plan (id),
  state      text NOT NULL CHECK (state IN ('proposed', 'approved', 'committed', 'revoked', 'cancelled', 'expired')),
  approval   text,
  operation  text UNIQUE,
  reason     text,
  revision   integer NOT NULL DEFAULT 1 CHECK (revision >= 1),
  updated_at timestamptz NOT NULL,
  FOREIGN KEY (approval, plan) REFERENCES approval (id, plan),
  FOREIGN KEY (operation, plan) REFERENCES operation (id, plan),
  CONSTRAINT plan_state_operation CHECK ((state = 'committed') = (operation IS NOT NULL)),
  CHECK ((state IN ('approved', 'committed', 'revoked')) = (approval IS NOT NULL)),
  CONSTRAINT plan_state_reason CHECK (CASE state
           WHEN 'revoked' THEN reason IS NOT NULL AND reason IN ('approval-revoked', 'identity-revoked',
             'rule-revoked', 'rule-expired', 'author-role-lost', 'author-grant-revoked')
           WHEN 'cancelled' THEN reason IS NOT NULL AND reason = 'cancelled'
           WHEN 'expired' THEN reason IS NOT NULL AND reason = 'expired'
           ELSE reason IS NULL
         END)
);

-- A plan's state is created proposed and moves only along execution and recovery §2's
-- transitions: proposed to approved, cancelled or expired; approved to a later approval,
-- committed, revoked, cancelled or expired, keeping its approval into committed and revoked.
-- Committed, revoked, cancelled and expired are final. An approval is valid only in its epoch
-- (§2): a plan becomes approved or committed only under an approval of the current epoch, so a
-- restore's new epoch voids the approvals before it and none of them returns.
CREATE FUNCTION refuse_plan_state_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.state IN ('approved', 'committed') AND EXISTS (SELECT FROM approval a, installation_state s
       WHERE a.id = NEW.approval AND a.epoch <> s.epoch) THEN
    RAISE EXCEPTION 'plan_state: an approval of an earlier epoch is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'plan_state_approval_epoch', TABLE = 'plan_state';
  END IF;
  IF TG_OP = 'INSERT' THEN
    IF NEW.state = 'proposed' THEN
      RETURN NEW;
    END IF;
  ELSIF NEW.plan = OLD.plan AND (
       (OLD.state = 'proposed' AND NEW.state IN ('approved', 'cancelled', 'expired'))
    OR (OLD.state = 'approved' AND NEW.state = 'approved' AND NEW.approval IS DISTINCT FROM OLD.approval)
    OR (OLD.state = 'approved' AND NEW.state IN ('committed', 'revoked') AND NEW.approval IS NOT DISTINCT FROM OLD.approval)
    OR (OLD.state = 'approved' AND NEW.state IN ('cancelled', 'expired'))) THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'plan_state: % to % refused', CASE WHEN TG_OP = 'INSERT' THEN 'none' ELSE OLD.state END, NEW.state
    USING ERRCODE = 'check_violation', CONSTRAINT = 'plan_state_transition', TABLE = 'plan_state';
END
$$;
CREATE TRIGGER transition BEFORE INSERT OR UPDATE ON plan_state
  FOR EACH ROW EXECUTE FUNCTION refuse_plan_state_transition();
CREATE TRIGGER no_delete BEFORE DELETE ON plan_state FOR EACH ROW EXECUTE FUNCTION refuse_mutation();
CREATE TRIGGER no_truncate BEFORE TRUNCATE ON plan_state FOR EACH STATEMENT EXECUTE FUNCTION refuse_mutation();

-- Each plan has its state, written later in the plan's transaction, so this is checked at commit.
CREATE FUNCTION require_plan_state() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT FROM plan_state WHERE plan = NEW.id) THEN
    RAISE EXCEPTION 'plan: a plan without its state is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'plan_state_required', TABLE = 'plan';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER plan_state_required AFTER INSERT ON plan DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION require_plan_state();

-- An approval's revocation (T5b), by a warden or an admin, recorded as warden, with its reason; allowed
-- after the plan was committed. It is one approval-revocation entry on the machine's timeline.
CREATE TABLE approval_revocation (
  approval        text PRIMARY KEY,
  plan            text NOT NULL,
  machine         text NOT NULL,
  revoked_by      text NOT NULL,
  revoked_by_kind text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role            text NOT NULL CHECK (role = 'warden'),
  reason          text NOT NULL CHECK (btrim(reason) <> '' AND octet_length(reason) <= 1024),
  act             text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  epoch           text NOT NULL REFERENCES recovery_epoch (epoch),
  at              timestamptz NOT NULL,
  revision        bigint NOT NULL,
  entry_kind      text NOT NULL GENERATED ALWAYS AS ('approval-revocation') STORED,
  UNIQUE (machine, revision),
  FOREIGN KEY (approval, plan) REFERENCES approval (id, plan),
  FOREIGN KEY (plan, machine) REFERENCES plan (id, machine),
  FOREIGN KEY (revoked_by, revoked_by_kind) REFERENCES principal (id, kind),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('approval_revocation');

-- The start of a person-approved plan's apply (T5j), by a warden or an admin, recorded as warden,
-- under the approval's own epoch: until it exists the plan is not committed. A rule's approval and
-- an adopt plan take none. It is one apply-start entry on the machine's timeline. A start may carry
-- a window, set once with it: the plan is committed only from window_from until window_until, both
-- or neither, the end after the start; the API keeps the end at or before the plan's expiry.
CREATE TABLE apply_start (
  approval        text PRIMARY KEY,
  plan            text NOT NULL,
  machine         text NOT NULL,
  started_by      text NOT NULL,
  started_by_kind text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role            text NOT NULL CHECK (role = 'warden'),
  act             text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  epoch           text NOT NULL REFERENCES recovery_epoch (epoch),
  at              timestamptz NOT NULL,
  window_from     timestamptz,
  window_until    timestamptz,
  revision        bigint NOT NULL,
  entry_kind      text NOT NULL GENERATED ALWAYS AS ('apply-start') STORED,
  CHECK ((window_from IS NULL) = (window_until IS NULL)),
  CHECK (window_until > window_from),
  UNIQUE (machine, revision),
  FOREIGN KEY (approval, plan, epoch) REFERENCES approval (id, plan, epoch),
  FOREIGN KEY (plan, machine) REFERENCES plan (id, machine),
  FOREIGN KEY (started_by, started_by_kind) REFERENCES principal (id, kind),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('apply_start');

-- The reason of a standing rule or of its revocation: at most 1024 octets, and holding a character
-- the API's blank test (Go's strings.TrimSpace) does not trim, which is any but the ASCII
-- whitespace (tab to carriage return, and space), U+0085, U+00A0, U+1680, U+2000 to U+200A, U+2028,
-- U+2029, U+202F, U+205F and U+3000. The class is spelled out, since [[:space:]] depends on the
-- server's locale. A NULL passes: the end table says which causes need a reason.
CREATE DOMAIN approval_rule_reason AS text
  CONSTRAINT approval_rule_reason_form CHECK (
    VALUE ~ '[^\t\n\v\f\r \u0085   -     　]'
    AND octet_length(VALUE) <= 1024);

-- The occurrence of a daily window that is open at t, else the next to open (persistence-api.md
-- §10.3.3 "A rule's window"): from and until are a time of day on the wall clock of zone, until before
-- from crossing midnight. An occurrence is judged on the day before t's own, that day and the two
-- after, which holds every one that can be open at t or next, even where one day's occurrence is
-- dropped by a clock change (below). The conversion to an instant is the database's: a
-- time the zone skips is read at the offset before the change, and one it repeats at the offset the
-- database picks (tested, and stated in the contract). An occurrence that ends before it starts
-- because of a clock change is not offered. closes is exclusive: at that instant the window is
-- closed. The function reads the time zone data of the server, so it is STABLE.
CREATE FUNCTION rule_window(t timestamptz, zone text, f time, u time)
  RETURNS TABLE (opens timestamptz, closes timestamptz) LANGUAGE sql STABLE STRICT AS $$
  SELECT o.opens, o.closes
  FROM (SELECT ((b.d + k) + f) AT TIME ZONE zone AS opens,
               ((b.d + k + CASE WHEN u < f THEN 1 ELSE 0 END) + u) AT TIME ZONE zone AS closes
        FROM (SELECT (t AT TIME ZONE zone)::date AS d) b, generate_series(-1, 2) AS k) o
  WHERE o.closes > o.opens AND o.closes > t
  ORDER BY o.opens LIMIT 1
$$;

-- A standing approval rule (persistence-api.md §10.3.3), written by a human warden.
-- Plan creation approves a plan that fits it. The API checks its content and its machines, which
-- holds for the rule's life: a revision is immutable, no machine is deleted and a machine's cluster
-- is fixed. It names every worker or its machines, never both. It expires at most 30 days after its
-- writing: 720 hours, as a token's bound is hours. The act is written after the effect in the same
-- transaction, so its reference is checked at commit. A rule that applies a configuration may carry
-- a daily window, set once with it: the plans it approves are committed only inside it. The three
-- columns are all or none, its two times differ, and the zone is one the database knows (the API
-- accepts only a name from pg_timezone_names; this check keeps a writer that bypasses it from
-- storing a zone that would make every candidate read fail).
CREATE TABLE approval_rule (
  id          text PRIMARY KEY CHECK (id ~ '^rul_[a-z2-7]{26}$'),
  cluster     text NOT NULL REFERENCES cluster (id),
  operation   text NOT NULL CHECK (operation IN ('adopt', 'apply-config')),
  content     text[] NOT NULL CHECK (cardinality(content) BETWEEN 1 AND 256 AND array_position(content, NULL) IS NULL),
  all_workers boolean NOT NULL,
  machines    text[] CHECK (cardinality(machines) BETWEEN 1 AND 256 AND array_position(machines, NULL) IS NULL),
  expires_at  timestamptz NOT NULL CHECK (expires_at > at AND expires_at <= at + interval '720 hours'),
  reason      approval_rule_reason NOT NULL,
  author      text NOT NULL,
  author_kind text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role        text NOT NULL CHECK (role = 'warden'),
  epoch       text NOT NULL REFERENCES recovery_epoch (epoch),
  act         text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  at          timestamptz NOT NULL,
  window_from  time,
  window_until time,
  window_zone  text,
  FOREIGN KEY (author, author_kind) REFERENCES principal (id, kind),
  CHECK (all_workers = (machines IS NULL)),
  CHECK ((window_from IS NULL) = (window_until IS NULL) AND (window_from IS NULL) = (window_zone IS NULL)),
  CHECK (window_from <> window_until),
  CHECK (window_from IS NULL OR operation = 'apply-config'),
  CHECK (window_zone IS NULL OR (now() AT TIME ZONE window_zone) IS NOT NULL),
  UNIQUE (id, author, epoch)
);
CREATE INDEX approval_rule_author ON approval_rule (author);
CALL make_immutable('approval_rule');
-- An approval by rule names that rule's author and epoch.
ALTER TABLE approval ADD CONSTRAINT approval_rule_binding FOREIGN KEY (rule, rule_author, epoch)
  REFERENCES approval_rule (id, author, epoch);

-- A rule's one recorded end (§10.3.3): a warden's revocation, with its reason and act; its
-- author's lost role, which names no revoking person and writes no act; or the revocation of a
-- grant of its author (§10.6), which names the grant's end and leaves the rest to it.
CREATE TABLE approval_rule_end (
  rule            text PRIMARY KEY REFERENCES approval_rule (id),
  cause           text NOT NULL CHECK (cause IN ('revocation', 'author-role-lost', 'author-grant-revoked')),
  role_grant      text REFERENCES role_grant_end (role_grant),
  revoked_by      text,
  revoked_by_kind text GENERATED ALWAYS AS (CASE WHEN revoked_by IS NOT NULL THEN 'human' END) STORED,
  role            text CHECK (role = 'warden'),
  reason          approval_rule_reason,
  act             text UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  epoch           text NOT NULL REFERENCES recovery_epoch (epoch),
  at              timestamptz NOT NULL,
  FOREIGN KEY (revoked_by, revoked_by_kind) REFERENCES principal (id, kind),
  CHECK ((cause = 'revocation') = (revoked_by IS NOT NULL) AND (cause = 'revocation') = (role IS NOT NULL)
    AND (cause = 'revocation') = (reason IS NOT NULL) AND (cause = 'revocation') = (act IS NOT NULL)),
  CHECK ((cause = 'author-grant-revoked') = (role_grant IS NOT NULL))
);
CALL make_immutable('approval_rule_end');

-- A plan's cancellation (T11): by its creator as publisher, or by a human warden or admin,
-- recorded as warden, with its reason. It is one plan-cancellation entry on the machine's timeline.
CREATE TABLE plan_cancellation (
  plan              text PRIMARY KEY,
  machine           text NOT NULL,
  cancelled_by      text NOT NULL,
  cancelled_by_kind text NOT NULL,
  role              text NOT NULL CHECK (role IN ('publisher', 'warden')),
  -- A publisher cancels only the plan it created: the key below names the creator.
  creator           text GENERATED ALWAYS AS (CASE WHEN role = 'publisher' THEN cancelled_by END) STORED,
  reason            text NOT NULL CHECK (btrim(reason) <> '' AND octet_length(reason) <= 1024),
  act               text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  epoch             text NOT NULL REFERENCES recovery_epoch (epoch),
  at                timestamptz NOT NULL,
  revision          bigint NOT NULL,
  entry_kind        text NOT NULL GENERATED ALWAYS AS ('plan-cancellation') STORED,
  CHECK (role = 'publisher' OR cancelled_by_kind = 'human'),
  UNIQUE (machine, revision),
  FOREIGN KEY (plan, creator) REFERENCES plan (id, created_by),
  FOREIGN KEY (plan, machine) REFERENCES plan (id, machine),
  FOREIGN KEY (cancelled_by, cancelled_by_kind) REFERENCES principal (id, kind),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('plan_cancellation');

-- An observation's start (execution and recovery §4.1): the entry recorded before the machine is
-- read, which its observation names as its basis, with the endpoint it dials and the controller
-- that dials it. A plan's observation dials the plan's route. Evidence is for a plan, completion
-- for an operation, drift and restoration for neither; recovery may name either.
-- Publication names its publish operation and owner generation, without a plan.
CREATE TABLE observation_start (
  machine    text NOT NULL,
  revision   bigint NOT NULL,
  entry_kind text NOT NULL GENERATED ALWAYS AS ('observation-started') STORED,
  purpose    text NOT NULL CHECK (purpose IN ('evidence', 'completion', 'recovery', 'drift', 'restoration', 'publication')),
  publication_generation bigint CHECK (publication_generation >= 1),
  publication_kind text GENERATED ALWAYS AS (CASE WHEN purpose = 'publication' THEN 'publish' END) STORED,
  plan       text,
  operation  text,
  endpoint   talos_endpoint NOT NULL,
  controller text NOT NULL CHECK (btrim(controller) <> '' AND octet_length(controller) <= 512),
  PRIMARY KEY (machine, revision),
  CHECK (operation IS NULL OR plan IS NOT NULL OR purpose = 'publication'),
  CHECK ((purpose = 'publication') = (publication_generation IS NOT NULL)),
  FOREIGN KEY (operation, publication_kind) REFERENCES operation (id, kind),
  CONSTRAINT observation_start_purpose CHECK (CASE purpose
    WHEN 'publication' THEN operation IS NOT NULL AND plan IS NULL
    WHEN 'evidence' THEN plan IS NOT NULL
    WHEN 'completion' THEN operation IS NOT NULL
    WHEN 'recovery' THEN true
    ELSE plan IS NULL AND operation IS NULL
  END),
  FOREIGN KEY (plan, machine, endpoint) REFERENCES plan (id, machine, route),
  FOREIGN KEY (operation, plan) REFERENCES operation (id, plan),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('observation_start');

-- An observation (execution and recovery §4.1): what one read of the machine returned, recorded
-- after its start. The Talos access version it read (§3.3) is its path, version and creation time;
-- a failed access read or connection reads no value, and unread names each value not read and
-- why. It is one observation entry on the machine's timeline.
CREATE TABLE observation (
  id                   text PRIMARY KEY CHECK (id ~ '^obs_[a-z2-7]{26}$'),
  machine              text NOT NULL,
  basis                bigint NOT NULL,
  revision             bigint NOT NULL,
  entry_kind           text NOT NULL GENERATED ALWAYS AS ('observation') STORED,
  access_path          text CHECK (access_path ~ '^access/talos-ca/cl_[a-z2-7]{26}$'),
  access_version       bigint CHECK (access_version >= 1),
  access_created       text CHECK (access_created ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$'),
  access_serial        text CHECK (access_serial ~ '^[0-9a-f]{1,40}$'),
  access_not_after     timestamptz,
  smbios_uuid          uuid,
  talos_node_id        text CHECK (talos_node_id ~ '^[!-~]{1,128}$'),
  talos_cluster_id     text CHECK (talos_cluster_id ~ '^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$'),
  assignment_evidence  text CHECK (btrim(assignment_evidence) <> '' AND octet_length(assignment_evidence) <= 1024),
  running_version      text CHECK (running_version ~ '^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[0-9A-Za-z.-]{1,64})?$'),
  configuration_digest bytea CHECK (length(configuration_digest) = 32),
  resource_version     text CHECK (resource_version ~ '^[!-~]{1,64}$'),
  health               jsonb CHECK (jsonb_typeof(health) = 'object'),
  unread               jsonb NOT NULL CHECK (jsonb_typeof(unread) = 'object'),
  at                   timestamptz NOT NULL,
  CHECK (basis < revision),
  -- The access is the signer's CA key version and the serial and NotAfter of the certificate signed
  -- from it for the observation's use (persistence-api.md §3.3): all recorded, or none.
  CONSTRAINT observation_access CHECK ((access_path IS NULL) = (access_version IS NULL)
    AND (access_path IS NULL) = (access_created IS NULL) AND (access_path IS NULL) = (access_serial IS NULL)
    AND (access_path IS NULL) = (access_not_after IS NULL)),
  CONSTRAINT observation_unavailable CHECK (access_version IS NOT NULL OR (smbios_uuid IS NULL
    AND talos_node_id IS NULL AND talos_cluster_id IS NULL AND assignment_evidence IS NULL AND running_version IS NULL
    AND configuration_digest IS NULL AND resource_version IS NULL AND health IS NULL)),
  UNIQUE (machine, basis),
  UNIQUE (machine, revision),
  UNIQUE (id, machine),
  FOREIGN KEY (machine, basis) REFERENCES observation_start (machine, revision),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('observation');

ALTER TABLE release_machine ADD CONSTRAINT release_machine_publication_observation
  FOREIGN KEY (publication_observation, machine) REFERENCES observation (id, machine);

-- Static linkage; T3 additionally checks ownership, endpoint and later observations.
CREATE FUNCTION check_publication_observation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT FROM observation o
    JOIN observation_start s ON s.machine = o.machine AND s.revision = o.basis
    JOIN release r ON r.id = NEW.release
    WHERE o.id = NEW.publication_observation AND o.machine = NEW.machine
      AND s.purpose = 'publication' AND s.operation = r.operation) THEN
    RAISE EXCEPTION 'release machine needs its publication observation'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_publication_evidence';
  END IF;
  RETURN NEW;
END;
$$;
CREATE CONSTRAINT TRIGGER publication_evidence AFTER INSERT ON release_machine
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_publication_observation();

-- A drift record (execution and recovery §6.1, §6.5): an observed configuration digest other than
-- Applied's while no operation held the machine scope. It names the observation that opened it,
-- Applied's digest and the observed one, and the latest differing observation recorded on it; a
-- drift whose digest is the artifact of an operation accounted by decision names that operation as
-- a possible late landing (§5.2). Its opening, each further observation and its closing, with the
-- resolution that closed it, are drift entries on the machine's timeline; the record is their
-- projection, not an entry of its own, and holds at most one open record per machine.
CREATE TABLE drift_record (
  machine          text NOT NULL REFERENCES machine (id),
  opened           bigint NOT NULL,
  drift_kind       text NOT NULL GENERATED ALWAYS AS ('drift') STORED,
  observation      text NOT NULL,
  applied_digest   bytea NOT NULL CHECK (length(applied_digest) = 32),
  observed_digest  bytea NOT NULL CHECK (length(observed_digest) = 32 AND observed_digest <> applied_digest),
  last_observation text NOT NULL,
  late_landing     text,
  closed           bigint,
  resolution       text CHECK (resolution IN ('adopted', 'reverted', 'returned')),
  CHECK ((closed IS NULL) = (resolution IS NULL) AND (closed IS NULL OR closed > opened)),
  PRIMARY KEY (machine, opened),
  FOREIGN KEY (machine, opened, drift_kind) REFERENCES machine_event (machine, revision, kind),
  FOREIGN KEY (machine, closed, drift_kind) REFERENCES machine_event (machine, revision, kind),
  FOREIGN KEY (observation, machine) REFERENCES observation (id, machine),
  FOREIGN KEY (last_observation, machine) REFERENCES observation (id, machine),
  FOREIGN KEY (late_landing, machine) REFERENCES operation (id, machine)
);
CREATE UNIQUE INDEX drift_record_open ON drift_record (machine) WHERE closed IS NULL;
ALTER TABLE plan ADD FOREIGN KEY (machine, drift_record) REFERENCES drift_record (machine, opened);

-- An adoption record (§6.3): an adopt plan's completed operation, the approval it ran under and
-- the observation it relied on. It is one adoption entry on the machine's timeline. The record,
-- the operation and the approval share one epoch; the operation is committed under its plan's
-- approval of that epoch (operation_plan_committed), and a plan has one approval per epoch, so
-- the record names the approval of the plan's commitment.
CREATE TABLE adoption_record (
  plan        text PRIMARY KEY,
  plan_kind   text NOT NULL GENERATED ALWAYS AS ('adopt') STORED,
  machine     text NOT NULL,
  cluster     text NOT NULL,
  operation   text NOT NULL UNIQUE,
  approval    text NOT NULL,
  observation text NOT NULL,
  epoch       text NOT NULL REFERENCES recovery_epoch (epoch),
  at          timestamptz NOT NULL,
  revision    bigint NOT NULL,
  -- The baseline's configuration digest the observation was compared with (persistence §3).
  baseline_digest bytea NOT NULL CHECK (octet_length(baseline_digest) = 32),
  entry_kind  text NOT NULL GENERATED ALWAYS AS ('adoption') STORED,
  FOREIGN KEY (plan, plan_kind, machine, cluster) REFERENCES plan (id, kind, machine, cluster),
  UNIQUE (machine, revision),
  FOREIGN KEY (operation, plan, epoch) REFERENCES operation (id, plan, epoch),
  FOREIGN KEY (approval, plan, epoch) REFERENCES approval (id, plan, epoch),
  FOREIGN KEY (observation, machine) REFERENCES observation (id, machine),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('adoption_record');

-- The second cycle: an apply-config or adopt operation names its plan, of its kind, on its machine
-- and cluster, and the plan's state names the operation.
ALTER TABLE operation ADD CONSTRAINT operation_plan_binding FOREIGN KEY (plan, kind, machine, cluster)
  REFERENCES plan (id, kind, machine, cluster);

-- An operation with a plan is created with its commitment (execution and recovery §3.2): its plan's
-- state names it under an approval of the operation's epoch, and an adopt operation has its
-- adoption record. Both are written later in the operation's transaction, so this is checked at
-- commit.
CREATE FUNCTION require_plan_commitment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.plan IS NOT NULL AND (NOT EXISTS (SELECT FROM plan_state s JOIN approval a ON a.id = s.approval
       WHERE s.plan = NEW.plan AND s.operation = NEW.id AND a.epoch = NEW.epoch)
     OR (NEW.kind = 'adopt' AND NOT EXISTS (SELECT FROM adoption_record WHERE operation = NEW.id))) THEN
    RAISE EXCEPTION 'operation: an operation its plan is not committed to is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'operation_plan_committed', TABLE = 'operation';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER plan_committed AFTER INSERT ON operation DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION require_plan_commitment();

-- What an operation is and was created for is fixed once written: its kind, creation epoch, plan,
-- scopes, draft revision, staging claim and creator. Only its state, owner, lease, events and
-- outcome change, so the commitment checked at creation holds for its lifetime.
CREATE TRIGGER binding BEFORE UPDATE ON operation FOR EACH ROW
  WHEN ((NEW.id, NEW.kind, NEW.epoch, NEW.plan, NEW.machine, NEW.cluster, NEW.draft, NEW.draft_revision, NEW.ingestion,
         NEW.created_by, NEW.created_by_kind, NEW.created_role, NEW.created_at)
    IS DISTINCT FROM (OLD.id, OLD.kind, OLD.epoch, OLD.plan, OLD.machine, OLD.cluster, OLD.draft, OLD.draft_revision,
         OLD.ingestion, OLD.created_by, OLD.created_by_kind, OLD.created_role, OLD.created_at))
  EXECUTE FUNCTION refuse_identity_change();

-- An apply-config operation's classification (execution and recovery §4.1, §5): the outcome the
-- controller decided from the entries and the completion or recovery observation it relied on, by
-- revision, under the owner token that decided it. A retry binds to the revision of the
-- safe-to-retry classification it was admitted under (§3.3 comparison 8). The controller records
-- the outcomes that end an operation (completed, rejected, failed) and the one that admits a retry;
-- a rejection rests on responses and names no observation. Cancelled is not recorded here, and an
-- unresolved operation is the state itself: its operation-state entry names its cause. It is one
-- classification entry on the machine's timeline.
CREATE TABLE operation_classification (
  operation   text NOT NULL,
  operation_kind text NOT NULL GENERATED ALWAYS AS ('apply-config') STORED,
  machine     text NOT NULL,
  revision    bigint NOT NULL,
  entry_kind  text NOT NULL GENERATED ALWAYS AS ('classification') STORED,
  outcome     text NOT NULL CONSTRAINT operation_classification_outcome
                CHECK (outcome IN ('completed', 'safe-to-retry', 'rejected', 'failed')),
  observation text,
  owner       text NOT NULL CHECK (btrim(owner) <> '' AND octet_length(owner) <= 512),
  owner_gen   bigint NOT NULL CHECK (owner_gen >= 1),
  owner_epoch text NOT NULL REFERENCES recovery_epoch (epoch),
  relied      jsonb NOT NULL CHECK (jsonb_typeof(relied) = 'array'),
  at          timestamptz NOT NULL,
  PRIMARY KEY (machine, revision),
  -- The key an attempt's retry binds to: the classification, its outcome and the observation it
  -- rests on.
  UNIQUE (operation, revision, outcome, observation),
  -- Completed, failed and safe to retry rest on an observation of the machine (§5.1); a rejection
  -- rests on the responses alone.
  CONSTRAINT operation_classification_observed CHECK ((outcome = 'rejected') = (observation IS NULL)),
  FOREIGN KEY (operation, machine) REFERENCES operation (id, machine),
  FOREIGN KEY (operation, operation_kind) REFERENCES operation (id, kind),
  FOREIGN KEY (observation, machine) REFERENCES observation (id, machine),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('operation_classification');

-- An apply-config operation's attempt (execution and recovery §3.3, §4.1): recorded by its owner's
-- attempt transaction before any request is sent, numbered from 1 within the operation, with the
-- owner token it was recorded under, its plan's route, the evidence observation it relied on and
-- its absolute transport and verification deadlines. A retry, any attempt after the first, names
-- the safe-to-retry classification, earlier on the timeline, that admitted it, and the observation
-- it relied on is that classification's. It is one attempt entry on the machine's timeline.
CREATE TABLE attempt (
  id                    text PRIMARY KEY CHECK (id ~ '^att_[a-z2-7]{26}$'),
  operation             text NOT NULL,
  operation_kind        text NOT NULL GENERATED ALWAYS AS ('apply-config') STORED,
  plan                  text NOT NULL,
  machine               text NOT NULL,
  number                integer NOT NULL CHECK (number >= 1),
  owner                 text NOT NULL,
  owner_gen             bigint NOT NULL CHECK (owner_gen >= 1),
  owner_epoch           text NOT NULL REFERENCES recovery_epoch (epoch),
  route                 talos_endpoint NOT NULL,
  observation           text NOT NULL,
  transport_deadline    timestamptz NOT NULL,
  verification_deadline timestamptz NOT NULL,
  at                    timestamptz NOT NULL,
  revision              bigint NOT NULL,
  entry_kind            text NOT NULL GENERATED ALWAYS AS ('attempt') STORED,
  classification        bigint,
  classification_outcome text GENERATED ALWAYS AS (CASE WHEN classification IS NOT NULL THEN 'safe-to-retry' END) STORED,
  CONSTRAINT attempt_deadlines CHECK (at < transport_deadline AND transport_deadline <= verification_deadline),
  CONSTRAINT attempt_retry_classified CHECK (number = 1 OR classification IS NOT NULL),
  CONSTRAINT attempt_classified_before CHECK (classification IS NULL OR classification < revision),
  UNIQUE (operation, number),
  -- One classification admits one attempt.
  UNIQUE (operation, classification),
  UNIQUE (machine, revision),
  UNIQUE (id, machine),
  -- A retry rests on the observation of the classification that admitted it.
  FOREIGN KEY (operation, classification, classification_outcome, observation)
    REFERENCES operation_classification (operation, revision, outcome, observation),
  FOREIGN KEY (operation, operation_kind) REFERENCES operation (id, kind),
  FOREIGN KEY (operation, plan) REFERENCES operation (id, plan),
  -- The plan's machine and its route: the attempt dials what the plan bound (persistence §3.3).
  FOREIGN KEY (plan, machine, route) REFERENCES plan (id, machine, route),
  FOREIGN KEY (observation, machine) REFERENCES observation (id, machine),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('attempt');

-- An apply-config operation is created `committed` (§3.2) and its state moves only along execution
-- and recovery §4's transitions; a terminal state is final. An operation that has recorded an
-- attempt never becomes cancelled: cancelled is never proof that nothing was sent, but it may be
-- recorded only when no attempt is. The transition reads the attempts holding the operation's row
-- lock, and an attempt reads the operation's state under a share lock (below), so neither commits
-- past the other. A takeover keeps an unresolved operation's state and is not a transition.
CREATE FUNCTION refuse_operation_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    RAISE EXCEPTION 'operation: apply-config created % refused', NEW.state
      USING ERRCODE = 'check_violation', CONSTRAINT = 'operation_apply_config_transition', TABLE = 'operation';
  END IF;
  IF (OLD.state = 'committed' AND NEW.state IN ('sending', 'unresolved'))
    OR (OLD.state = 'sending' AND NEW.state IN ('verifying', 'rejected', 'unresolved'))
    OR (OLD.state = 'verifying' AND NEW.state IN ('completed', 'failed', 'unresolved'))
    OR (OLD.state = 'unresolved' AND NEW.state IN ('completed', 'failed', 'rejected', 'sending'))
    OR (OLD.state = 'unresolved' AND NEW.state = 'cancelled' AND NOT EXISTS (SELECT FROM attempt WHERE operation = NEW.id)) THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'operation: apply-config % to % refused', OLD.state, NEW.state
    USING ERRCODE = 'check_violation', CONSTRAINT = 'operation_apply_config_transition', TABLE = 'operation';
END
$$;
CREATE TRIGGER created BEFORE INSERT ON operation FOR EACH ROW
  WHEN (NEW.kind = 'apply-config' AND NEW.state <> 'committed')
  EXECUTE FUNCTION refuse_operation_transition();
CREATE TRIGGER transition BEFORE UPDATE OF state ON operation FOR EACH ROW
  WHEN (NEW.kind = 'apply-config' AND NEW.state IS DISTINCT FROM OLD.state)
  EXECUTE FUNCTION refuse_operation_transition();
CREATE FUNCTION refuse_cancelled_attempt() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  current text;
BEGIN
  SELECT state INTO current FROM operation WHERE id = NEW.operation FOR SHARE;
  IF current = 'cancelled' THEN
    RAISE EXCEPTION 'attempt: operation % is cancelled', NEW.operation
      USING ERRCODE = 'check_violation', CONSTRAINT = 'attempt_operation_cancelled', TABLE = 'attempt';
  ELSIF current IN ('completed', 'failed', 'rejected') THEN
    -- An attempt recorded after the end would be one nothing accounts for (§8 invariant 5).
    RAISE EXCEPTION 'attempt: operation % is %', NEW.operation, current
      USING ERRCODE = 'check_violation', CONSTRAINT = 'attempt_operation_terminal', TABLE = 'attempt';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER cancelled BEFORE INSERT ON attempt FOR EACH ROW EXECUTE FUNCTION refuse_cancelled_attempt();

-- A state that follows a sent request is reached only by an operation with a recorded attempt
-- (§4): sending is entered by the attempt transaction, which records the attempt after the
-- operation's conditional write (§3.3 comparison 7), so this is checked at commit.
CREATE FUNCTION require_attempt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT FROM attempt WHERE operation = NEW.id) THEN
    RAISE EXCEPTION 'operation: apply-config % without an attempt refused', NEW.state
      USING ERRCODE = 'check_violation', CONSTRAINT = 'operation_apply_config_attempt', TABLE = 'operation';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER attempted AFTER UPDATE OF state ON operation DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW WHEN (NEW.kind = 'apply-config' AND NEW.state IN ('sending', 'verifying', 'rejected', 'completed', 'failed'))
  EXECUTE FUNCTION require_attempt();

-- A response one attempt's request was answered with (execution and recovery §3.5, §4.1, §5.1),
-- recorded once by the controller that sent it, under its owner token: its class, the gRPC code the
-- client saw and a fixed notice, never a word the node said. Only a response from the target
-- accounts for its attempt; a transport outcome or an unrecognised answer does not. It is one
-- response entry on the machine's timeline.
CREATE TABLE attempt_response (
  attempt     text PRIMARY KEY,
  machine     text NOT NULL,
  class       text NOT NULL CHECK (class IN ('accepted', 'rejected', 'invalid-argument', 'grpc-code', 'transport',
                'unrecognised')),
  code        integer NOT NULL CHECK (code BETWEEN 0 AND 16),
  text        text NOT NULL CHECK (btrim(text) <> '' AND octet_length(text) <= 512),
  from_target boolean NOT NULL GENERATED ALWAYS AS (class IN ('accepted', 'rejected', 'invalid-argument', 'grpc-code')) STORED,
  owner       text NOT NULL CHECK (btrim(owner) <> '' AND octet_length(owner) <= 512),
  owner_gen   bigint NOT NULL CHECK (owner_gen >= 1),
  owner_epoch text NOT NULL REFERENCES recovery_epoch (epoch),
  at          timestamptz NOT NULL,
  revision    bigint NOT NULL,
  entry_kind  text NOT NULL GENERATED ALWAYS AS ('response') STORED,
  UNIQUE (machine, revision),
  UNIQUE (attempt, from_target),
  FOREIGN KEY (attempt, machine) REFERENCES attempt (id, machine),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('attempt_response');

-- What accounts for an attempt (execution and recovery §4, §5.1, §5.2), once: a response from the
-- target, or an admin's decision with the facts it holds (§5.2): the observation read at
-- the start and at the end of the settle, and the settle floor, its instants and how a change of
-- the machine-configuration resource version is explained. The act is written after the effect in
-- the same transaction, so its reference is checked at commit. It is one accounting entry on the
-- machine's timeline. One post-restore accounting decision accounts every restored attempt of its
-- scopes under its one act (execution and recovery §7.3 step 1).
CREATE TABLE attempt_accounting (
  attempt              text PRIMARY KEY,
  machine              text NOT NULL,
  basis                text NOT NULL CHECK (basis IN ('response', 'decision')),
  response_from_target boolean CHECK (response_from_target),
  decided_by           text,
  decided_by_kind      text GENERATED ALWAYS AS (CASE WHEN decided_by IS NOT NULL THEN 'human' END) STORED,
  role                 text CHECK (role = 'admin'),
  act                  text REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  start_observation    text,
  end_observation      text,
  facts                jsonb CHECK (jsonb_typeof(facts) = 'object'),
  epoch                text NOT NULL REFERENCES recovery_epoch (epoch),
  at                   timestamptz NOT NULL,
  revision             bigint NOT NULL,
  entry_kind           text NOT NULL GENERATED ALWAYS AS ('accounting') STORED,
  CONSTRAINT attempt_accounting_basis CHECK (CASE basis
    WHEN 'response' THEN response_from_target IS NOT NULL AND decided_by IS NULL AND role IS NULL AND act IS NULL
      AND start_observation IS NULL AND end_observation IS NULL AND facts IS NULL
    ELSE response_from_target IS NULL AND decided_by IS NOT NULL AND role IS NOT NULL AND act IS NOT NULL
      AND start_observation IS NOT NULL AND end_observation IS NOT NULL AND facts IS NOT NULL END),
  UNIQUE (machine, revision),
  FOREIGN KEY (attempt, machine) REFERENCES attempt (id, machine),
  FOREIGN KEY (attempt, response_from_target) REFERENCES attempt_response (attempt, from_target),
  FOREIGN KEY (decided_by, decided_by_kind) REFERENCES principal (id, kind),
  FOREIGN KEY (start_observation, machine) REFERENCES observation (id, machine),
  FOREIGN KEY (end_observation, machine) REFERENCES observation (id, machine),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('attempt_accounting');

-- The post-restore accounting decision for one scope (execution and recovery §7.3 step 1, §5.2), once
-- per epoch: the admin who decided it under its act, the observations read at the start and
-- at the end of the settle, and its facts. It is the scope state entry that moves the scope out of
-- pre-restore unaccounted.
CREATE TABLE scope_accounting (
  machine           text NOT NULL REFERENCES machine (id),
  epoch             text NOT NULL REFERENCES recovery_epoch (epoch),
  decided_by        text NOT NULL,
  decided_by_kind   text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role              text NOT NULL CHECK (role = 'admin'),
  act               text NOT NULL REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  start_observation text NOT NULL,
  end_observation   text NOT NULL,
  facts             jsonb NOT NULL CHECK (jsonb_typeof(facts) = 'object'),
  at                timestamptz NOT NULL,
  revision          bigint NOT NULL,
  entry_kind        text NOT NULL GENERATED ALWAYS AS ('scope-state') STORED,
  PRIMARY KEY (machine, epoch),
  UNIQUE (machine, revision),
  FOREIGN KEY (decided_by, decided_by_kind) REFERENCES principal (id, kind),
  FOREIGN KEY (start_observation, machine) REFERENCES observation (id, machine),
  FOREIGN KEY (end_observation, machine) REFERENCES observation (id, machine),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('scope_accounting');

-- A scope's release in one epoch (execution and recovery §7.3 step 7, §7.4): the admin who
-- released it under its act, the restoration mark it rests on, and its facts. It is the scope state
-- entry that opens comparison 6 for that scope in the epoch; an earlier epoch's authorizes nothing.
CREATE TABLE scope_release (
  machine          text NOT NULL REFERENCES machine (id),
  epoch            text NOT NULL REFERENCES recovery_epoch (epoch),
  released_by      text NOT NULL,
  released_by_kind text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role             text NOT NULL CHECK (role = 'admin'),
  act              text NOT NULL REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  mark_revision    bigint NOT NULL,
  facts            jsonb NOT NULL CHECK (jsonb_typeof(facts) = 'object'),
  at               timestamptz NOT NULL,
  revision         bigint NOT NULL,
  entry_kind       text NOT NULL GENERATED ALWAYS AS ('scope-state') STORED,
  PRIMARY KEY (machine, epoch),
  UNIQUE (machine, revision),
  CHECK (mark_revision < revision),
  FOREIGN KEY (released_by, released_by_kind) REFERENCES principal (id, kind),
  FOREIGN KEY (machine, mark_revision, entry_kind) REFERENCES machine_event (machine, revision, kind),
  FOREIGN KEY (machine, revision, entry_kind) REFERENCES machine_event (machine, revision, kind)
);
CALL make_immutable('scope_release');

-- The exit from recovery mode (execution and recovery §7.6): at most one per epoch, by the
-- admin who left it under its act, with its facts. Leaving ends the recovery timeline; the
-- epoch stays current until the next entry.
CREATE TABLE recovery_exit (
  epoch          text PRIMARY KEY REFERENCES recovery_epoch (epoch),
  exited_by      text NOT NULL,
  exited_by_kind text NOT NULL GENERATED ALWAYS AS ('human') STORED,
  role           text NOT NULL CHECK (role = 'admin'),
  act            text NOT NULL UNIQUE REFERENCES act (id) DEFERRABLE INITIALLY DEFERRED,
  facts          jsonb NOT NULL CHECK (jsonb_typeof(facts) = 'object'),
  at             timestamptz NOT NULL,
  FOREIGN KEY (exited_by, exited_by_kind) REFERENCES principal (id, kind)
);
CALL make_immutable('recovery_exit');

-- The scope and rollout slot are released only on a terminal state, and never while a recorded
-- attempt is unaccounted for (execution and recovery §8 invariant 5): an operation reaches
-- completed, failed or rejected only with every attempt accounted. The accounting is written in
-- the same transaction as the state, so this is checked at commit.
CREATE FUNCTION require_accounted() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT FROM attempt a WHERE a.operation = NEW.id
             AND NOT EXISTS (SELECT FROM attempt_accounting c WHERE c.attempt = a.id)) THEN
    RAISE EXCEPTION 'operation: apply-config % with an unaccounted attempt refused', NEW.state
      USING ERRCODE = 'check_violation', CONSTRAINT = 'operation_apply_config_accounted', TABLE = 'operation';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER accounted AFTER UPDATE OF state ON operation DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW WHEN (NEW.kind = 'apply-config' AND NEW.state IN ('completed', 'failed', 'rejected'))
  EXECUTE FUNCTION require_accounted();

-- The last classification of each provider object version a release depends on (dependency
-- monitor §5.1): the only mutable dependency table, updated under its row lock. Its object is a
-- KV generation path (the reference rows' form) or a Transit key name (as configuration accepts
-- one: one URL path segment of at most 227 bytes). A version is identified with the creation time
-- the provider gave it (dependency monitor §3), as the dependency records name it: an object
-- deleted and recreated reissues its version numbers, and the replacement is another dependency
-- with its own status. Its class and reason are a row of the monitor's §3 table for its provider;
-- only an unknown one has the time it became unknown.
CREATE FUNCTION dependency_reason(provider text, class text, reason text) RETURNS boolean
  LANGUAGE sql IMMUTABLE AS $$
  -- Dependency monitor §3's table: each provider's classes and reasons.
  SELECT (class = 'retained' AND (reason IS NULL OR (provider = 'kv' AND reason = 'deletion-scheduled'))) OR
    (class = 'unknown' AND reason IN ('malformed', 'denied', 'absent', 'unavailable', 'unreachable', 'unreadable',
      'insufficient-evidence', 'identity-mismatch')) OR
    (class = 'unknown' AND provider = 'kv' AND reason = 'deletion-time-undecidable') OR
    (class = 'unknown' AND provider = 'transit' AND reason IN ('soft-delete-unobserved', 'trimmed-unverified',
      'below-decryption-floor-unverified')) OR
    (class = 'lost' AND provider = 'kv' AND reason IN ('destroyed', 'pruned')) OR
    (class = 'lost' AND provider = 'transit' AND reason = 'trimmed') OR
    (class = 'blocked' AND provider = 'kv' AND reason = 'soft-deleted') OR
    (class = 'blocked' AND provider = 'transit' AND reason = 'below-decryption-floor')
$$;
CREATE TABLE dependency_status (
  id                    text PRIMARY KEY CHECK (id ~ '^dep_[a-z2-7]{26}$'),
  provider              text NOT NULL CHECK (provider IN ('kv', 'transit')),
  object                text NOT NULL,
  version               bigint NOT NULL CHECK (version >= 1),
  created               text NOT NULL CHECK (created ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$'),
  class                 text NOT NULL,
  reason                text,
  first_retained_at     timestamptz,
  unknown_since         timestamptz,
  persistent_alerted_at timestamptz,
  deletion_observed     timestamptz,
  deletion_warned       timestamptz,
  observed_from         timestamptz NOT NULL,
  recorded_at           timestamptz NOT NULL,
  answer_date           timestamptz,
  UNIQUE (provider, object, version, created),
  -- The key an alert names its dependency's identity by (dependency monitor §5.1).
  UNIQUE (id, provider, object, version, created),
  -- Implications per provider, so a row of an unknown provider is refused by the provider check
  -- alone.
  CONSTRAINT dependency_status_object CHECK (
    (provider <> 'kv' OR object ~ '^(gen/cl_[a-z2-7]{26}/ing_[a-z2-7]{26}/[A-Za-z0-9_-]{1,128}|access/talos-ca/cl_[a-z2-7]{26})$') AND
    (provider <> 'transit' OR (object NOT IN ('.', '..') AND octet_length(object) BETWEEN 1 AND 227
      AND object !~ '[/#?%\\[:space:][:cntrl:]]'))),
  -- A retained version's only reason is a KV version's deletion-scheduled, with the scheduled time
  -- it observed. A NULL comparison is no match, never a pass.
  CONSTRAINT dependency_status_reason CHECK (COALESCE(dependency_reason(provider, class, reason), false)),
  CONSTRAINT dependency_status_schedule CHECK (reason <> 'deletion-scheduled' OR deletion_observed IS NOT NULL),
  CONSTRAINT dependency_status_unknown_since CHECK ((class = 'unknown') = (unknown_since IS NOT NULL)),
  -- A class is recorded after the request that observed it began (dependency monitor §5.2, §6.1):
  -- publication's re-check compares recorded_at with the time it began classifying, so a row
  -- recorded before it was observed could date a transition before a publication it raced.
  CONSTRAINT dependency_status_times CHECK (recorded_at >= observed_from)
);

-- A KV version holds one identity (dependency monitor §5.1): a second creation time for one
-- version means its path was deleted and recreated, a changed identity that publication refuses,
-- never another status. Two publications seeding one version concurrently meet here, and the
-- second reads the first's row.
CREATE UNIQUE INDEX dependency_status_kv_version ON dependency_status (object, version) WHERE provider = 'kv';

-- A release machine's dependency records (compilation §9): each effective dependency, each
-- reproduction dependency and the artifact's encryption dependency. A reproduction dependency is
-- one reference occurrence in its source revision: its path is shown redacted, so two occurrences
-- can share one (a mapping key holding a value reads <redacted>), and each is named by its
-- ordinal among its source revision's occurrences instead. Each record names a provider object
-- version by the creation time the provider gave it, kept as RFC 3339 text: a KV created_time
-- has nanoseconds, which a timestamp would round. An encryption dependency names its machine's
-- Transit key at the ciphertext's key version; a reproduction dependency's source revision is its
-- machine's import base or a fragment revision among the release's sources.
CREATE TABLE dependency (
  release         text NOT NULL,
  machine         text NOT NULL,
  kind            text NOT NULL CHECK (kind IN ('effective', 'reproduction', 'encryption')),
  provider        text NOT NULL,
  object          text NOT NULL,
  version         bigint NOT NULL,
  created         text NOT NULL CHECK (created ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$'),
  reference       text CHECK (reference ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?(/[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$'
                    AND octet_length(reference) <= 256),
  source_revision text CHECK (source_revision ~ '^(ibr|frv)_[a-z2-7]{26}$'),
  source_digest   bytea CHECK (length(source_digest) = 32),
  path            text CHECK (path <> ''),
  occurrence      integer CHECK (occurrence >= 0),
  key_version     bigint GENERATED ALWAYS AS (CASE WHEN kind = 'encryption' THEN version END) STORED,
  source_import_base text GENERATED ALWAYS AS (
                    CASE WHEN left(source_revision, 4) = 'ibr_' THEN source_revision END) STORED,
  source_fragment_revision text GENERATED ALWAYS AS (
                    CASE WHEN left(source_revision, 4) = 'frv_' THEN source_revision END) STORED,
  key_name        text GENERATED ALWAYS AS (CASE WHEN kind = 'encryption' THEN object END) STORED,
  -- Implications per kind, so a row of an unknown kind is refused by the kind check alone.
  CONSTRAINT dependency_shape CHECK (
    (kind <> 'encryption' OR (provider = 'transit' AND reference IS NULL AND source_revision IS NULL
      AND source_digest IS NULL AND path IS NULL AND occurrence IS NULL)) AND
    (kind <> 'effective' OR (provider = 'kv' AND reference IS NOT NULL AND source_revision IS NULL
      AND source_digest IS NULL AND path IS NULL AND occurrence IS NULL)) AND
    (kind <> 'reproduction' OR (provider = 'kv' AND reference IS NOT NULL AND source_revision IS NOT NULL
      AND source_digest IS NOT NULL AND path IS NOT NULL AND occurrence IS NOT NULL))),
  FOREIGN KEY (release, machine) REFERENCES release_machine (release, machine),
  FOREIGN KEY (provider, object, version, created) REFERENCES dependency_status (provider, object, version, created),
  FOREIGN KEY (release, machine, source_import_base) REFERENCES release_machine (release, machine, import_base_revision),
  FOREIGN KEY (release, source_fragment_revision) REFERENCES release_source (release, fragment_revision),
  CONSTRAINT dependency_encryption_key FOREIGN KEY (release, machine, key_name, key_version)
    REFERENCES release_machine (release, machine, key_name, key_version)
);
CREATE UNIQUE INDEX dependency_effective ON dependency (release, machine, reference, object, version)
  WHERE kind = 'effective';
CREATE UNIQUE INDEX dependency_reproduction ON dependency (release, machine, source_revision, occurrence)
  WHERE kind = 'reproduction';
CREATE UNIQUE INDEX dependency_encryption ON dependency (release, machine) WHERE kind = 'encryption';
-- The monitor reads the releases that reference a dependency by its status (dependency monitor
-- §6.1 step 5), and every other index on dependency leads with the release.
CREATE INDEX dependency_status_identity ON dependency (provider, object, version, created);
CALL make_immutable('dependency');
CREATE TRIGGER with_release BEFORE INSERT ON dependency
  FOR EACH ROW EXECUTE FUNCTION refuse_late_release_row();

-- An effective dependency is a reference occurrence that reached the artifact (compilation §9), so
-- the machine has a reproduction dependency at the same version and creation time, whose source
-- revision is in the machine's composition and declares that reference at that version and
-- generation (compilation §5.1): one the artifact does not hold cannot stand in for the generation
-- it does. The import base is the machine's own by the reproduction row's key; a fragment revision
-- is one a profile its assignment selects pins, or one the release names under a fragment name the
-- assignment selects (compilation §6), as T3's own check composes it. A declaration has no
-- creation time; the occurrence's row names it. Its reproduction rows and the release's sources are
-- written in the same transaction, so this is checked at commit.
CREATE FUNCTION require_effective_occurrence() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (
      SELECT FROM dependency o
       WHERE o.release = NEW.release AND o.machine = NEW.machine AND o.kind = 'reproduction'
         AND o.reference = NEW.reference AND o.object = NEW.object AND o.version = NEW.version
         AND o.created = NEW.created
         AND (EXISTS (SELECT FROM import_base_reference d WHERE d.revision = o.source_import_base
                        AND d.name = o.reference AND (d.version = o.version AND d.generation = o.object
                          -- The typed CA-key reference declares neither: its object is the signer's
                          -- path of the machine's cluster, and no other (compilation §5.1, §9).
                          OR d.kind = 'talos-ca-key' AND o.object =
                            'access/talos-ca/' || (SELECT c.cluster FROM machine c WHERE c.id = o.machine)))
           OR EXISTS (SELECT FROM fragment_reference d WHERE d.revision = o.source_fragment_revision
                        AND d.name = o.reference AND d.version = o.version AND d.generation = o.object)
              AND EXISTS (SELECT FROM release_machine m WHERE m.release = o.release AND m.machine = o.machine
                            AND (EXISTS (SELECT FROM assignment_revision_profile a
                                           JOIN release_source s ON s.release = m.release AND s.kind = 'profile'
                                             AND s.name = a.profile
                                           JOIN profile_revision_fragment p ON p.revision = s.profile_revision
                                          WHERE a.revision = m.assignment_revision
                                            AND p.fragment_revision = o.source_fragment_revision)
                              OR EXISTS (SELECT FROM assignment_revision_fragment a
                                           JOIN release_source s ON s.release = m.release AND s.kind = 'fragment'
                                             AND s.name = a.fragment
                                             AND (s.scope = 'cluster' OR s.adoption_revision IS NOT NULL)
                                          WHERE a.revision = m.assignment_revision
                                            AND s.fragment_revision = o.source_fragment_revision))))) THEN
    RAISE EXCEPTION 'dependency: an effective dependency without a declared occurrence is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dependency_effective', TABLE = 'dependency';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER effective AFTER INSERT ON dependency DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW WHEN (NEW.kind = 'effective') EXECUTE FUNCTION require_effective_occurrence();

-- The dependency monitor's single row (dependency monitor §5.1): its last progress (§6.3), last
-- completed pass, last monitor-stalled alert and the recording sequence of the last alert logged
-- (§7.1). It is created with the installation, its progress the installation time, so a monitor
-- that never runs is stalled after three intervals. Progress and the last logged sequence never
-- move back: a writer keeps the later value, and one that would not is refused.
CREATE TABLE dependency_monitor (
  singleton    boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  progress     timestamptz NOT NULL,
  last_pass    timestamptz,
  last_stalled timestamptz,
  last_logged  bigint NOT NULL DEFAULT 0 CHECK (last_logged >= 0)
);
CREATE FUNCTION refuse_monitor_regression() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.progress < OLD.progress OR NEW.last_logged < OLD.last_logged THEN
    RAISE EXCEPTION 'dependency_monitor: progress or the last logged sequence moving back is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dependency_monitor_forward', TABLE = 'dependency_monitor';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER forward BEFORE UPDATE ON dependency_monitor
  FOR EACH ROW EXECUTE FUNCTION refuse_monitor_regression();

-- Every alert the dependency monitor raises (dependency monitor §5.1, §6.2), with the class and
-- reason it recorded, the identity of its dependency, the releases it names, the scheduled
-- deletion time a deletion-scheduled alert warns of, and the observation it came from. A
-- monitor-stalled alert concerns no dependency, so all of those are empty. seq is the recording
-- sequence the logger reads by (§7.1): the insert allocates it only after locking the
-- DependencyMonitor row, held to commit, so sequences commit in order and a sequence the writer
-- supplies is replaced.
CREATE TABLE dependency_alert (
  id            text PRIMARY KEY CHECK (id ~ '^dal_[a-z2-7]{26}$'),
  seq           bigint NOT NULL UNIQUE,
  kind          text NOT NULL,
  dependency    text,
  provider      text,
  object        text,
  version       bigint,
  created       text,
  class         text,
  reason        text,
  releases      text[],
  deletion      timestamptz,
  observed_from timestamptz,
  answer_date   timestamptz,
  epoch         text NOT NULL REFERENCES recovery_epoch (epoch),
  recorded_at   timestamptz NOT NULL,
  FOREIGN KEY (dependency, provider, object, version, created)
    REFERENCES dependency_status (id, provider, object, version, created),
  -- Each kind's class (§6.2): lost and blocked on entry to that class, regression and persistent
  -- of an unknown version, deletion-scheduled of a retained version with a scheduled deletion; a
  -- monitor-stalled alert has none.
  CONSTRAINT dependency_alert_kind CHECK (COALESCE(
    (kind = 'monitor-stalled' AND dependency IS NULL AND class IS NULL) OR
    (kind = 'lost' AND class = 'lost') OR
    (kind = 'blocked' AND class = 'blocked') OR
    (kind IN ('regression', 'persistent') AND class = 'unknown') OR
    (kind = 'deletion-scheduled' AND class = 'retained' AND reason = 'deletion-scheduled'), false)),
  CONSTRAINT dependency_alert_reason CHECK (
    kind = 'monitor-stalled' OR COALESCE(dependency_reason(provider, class, reason), false)),
  CONSTRAINT dependency_alert_shape CHECK (
    (kind = 'monitor-stalled' OR (dependency IS NOT NULL AND provider IS NOT NULL AND object IS NOT NULL
      AND version IS NOT NULL AND created IS NOT NULL AND releases IS NOT NULL AND cardinality(releases) > 0
      AND observed_from IS NOT NULL)) AND
    (kind <> 'monitor-stalled' OR (dependency IS NULL AND provider IS NULL AND object IS NULL AND version IS NULL
      AND created IS NULL AND class IS NULL AND reason IS NULL AND releases IS NULL AND observed_from IS NULL
      AND answer_date IS NULL)) AND
    (kind = 'deletion-scheduled') = (deletion IS NOT NULL))
);
CREATE SEQUENCE dependency_alert_seq AS bigint OWNED BY dependency_alert.seq;
-- An alert's dependency alerts are served in recording order (dependency monitor §7.2), and §6.2
-- reads a version's earlier deletion-scheduled alerts.
CREATE INDEX dependency_alert_dependency ON dependency_alert (dependency, seq);
CALL make_immutable('dependency_alert');

-- Allocates the recording sequence under the DependencyMonitor row lock (dependency monitor §6.1
-- step 5, §7.1): a sequence taken before the lock could commit after a higher one, which the logger
-- would already have passed. The releases an alert names each reference its version, once.
CREATE FUNCTION record_dependency_alert() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM 1 FROM dependency_monitor FOR UPDATE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'dependency_alert: no DependencyMonitor row' USING ERRCODE = 'foreign_key_violation';
  END IF;
  NEW.seq := nextval('dependency_alert_seq');
  IF NEW.releases IS NOT NULL AND NEW.dependency IS NOT NULL AND (
       (SELECT count(DISTINCT r) FROM unnest(NEW.releases) r) <> cardinality(NEW.releases)
       OR EXISTS (SELECT FROM unnest(NEW.releases) r WHERE NOT EXISTS (
         SELECT FROM dependency d WHERE d.release = r AND d.provider = NEW.provider AND d.object = NEW.object
           AND d.version = NEW.version AND d.created = NEW.created))) THEN
    RAISE EXCEPTION 'dependency_alert: a release named twice or not referencing the version is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dependency_alert_releases', TABLE = 'dependency_alert';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER record BEFORE INSERT ON dependency_alert
  FOR EACH ROW EXECUTE FUNCTION record_dependency_alert();

-- Cluster deletion (§3.6) ---------------------------------------------------------------------

-- How each immutable table's row names the cluster it belongs to, for refuse_mutation. A table
-- with no call here is one a deletion never removes from. Each expression may read the row's
-- parents, so a deletion removes a row before the rows it names.
CREATE PROCEDURE admit_deletion(cluster text, VARIADIC tables text[]) LANGUAGE plpgsql AS $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY tables LOOP
    EXECUTE format('CREATE OR REPLACE TRIGGER immutable_rows BEFORE UPDATE OR DELETE ON %I
      FOR EACH ROW EXECUTE FUNCTION refuse_mutation(%L)', t, cluster);
  END LOOP;
END
$$;

CALL admit_deletion('($1).cluster',
  'first_key_act', 'talosconfig_handout', 'kubeconfig_handout', 'fragment_revision', 'profile_revision', 'assignment_revision', 'release',
  'release_source', 'release_machine', 'plan', 'approval_rule', 'adoption_record');
CALL admit_deletion('(SELECT cluster FROM machine WHERE id = ($1).machine)',
  'import_base_revision', 'machine_event', 'machine_endpoint_change', 'machine_freeze', 'approval',
  'approval_revocation', 'apply_start', 'plan_cancellation', 'observation_start', 'observation',
  'operation_classification', 'attempt', 'attempt_response', 'attempt_accounting',
  'scope_accounting', 'scope_release', 'dependency');
CALL admit_deletion('(SELECT m.cluster FROM import_base_revision r JOIN machine m ON m.id = r.machine
    WHERE r.id = ($1).revision)', 'import_base_reference', 'import_copy_hide');
CALL admit_deletion('(SELECT cluster FROM fragment_revision WHERE id = ($1).revision)', 'fragment_reference');
CALL admit_deletion('(SELECT cluster FROM profile_revision WHERE id = ($1).revision)', 'profile_revision_fragment');
CALL admit_deletion('(SELECT cluster FROM assignment_revision WHERE id = ($1).revision)',
  'assignment_revision_profile', 'assignment_revision_fragment');
CALL admit_deletion('(SELECT cluster FROM approval_rule WHERE id = ($1).rule)', 'approval_rule_end');
-- An apply-config or adopt operation names its cluster; a publish or ingest one, through its draft.
CALL admit_deletion('(SELECT coalesce(o.cluster, d.cluster) FROM operation o LEFT JOIN draft d ON d.id = o.draft
    WHERE o.id = ($1).operation)', 'operation_event');
CALL admit_deletion('(SELECT coalesce(o.cluster, d.cluster) FROM operation o LEFT JOIN draft d ON d.id = o.draft
    WHERE o.id = ($1).operation_id)', 'idempotency_record');
-- An alert of a status shared by several clusters goes only with the last of them: while a
-- dependency record of the deleting cluster names the alert's version and no other cluster's does.
-- An alert no dependency record names belongs to no cluster and is never admitted.
CALL admit_deletion('CASE WHEN EXISTS (SELECT FROM dependency d JOIN release r ON r.id = d.release
      WHERE d.provider = ($1).provider AND d.object = ($1).object AND d.version = ($1).version
        AND d.created = ($1).created AND r.cluster = current_setting(''bronzeward.deleting_cluster''))
    AND NOT EXISTS (SELECT FROM dependency d JOIN release r ON r.id = d.release
      WHERE d.provider = ($1).provider AND d.object = ($1).object AND d.version = ($1).version
        AND d.created = ($1).created AND r.cluster <> current_setting(''bronzeward.deleting_cluster''))
  THEN current_setting(''bronzeward.deleting_cluster'') END', 'dependency_alert');
CREATE OR REPLACE TRIGGER no_delete BEFORE DELETE ON plan_state
  FOR EACH ROW EXECUTE FUNCTION refuse_mutation('(SELECT cluster FROM plan WHERE id = ($1).plan)');

-- A cluster's records refer to each other in cycles (a draft and its release, a plan and its
-- operation), so the deletion alone defers the foreign keys to its commit (SET CONSTRAINTS ALL
-- DEFERRED). Every other transaction checks them at once, as before.
DO $$
DECLARE
  c record;
BEGIN
  FOR c IN SELECT conrelid::regclass AS t, conname FROM pg_constraint
    WHERE contype = 'f' AND NOT condeferrable AND connamespace = current_schema()::regnamespace
  LOOP
    EXECUTE format('ALTER TABLE %s ALTER CONSTRAINT %I DEFERRABLE INITIALLY IMMEDIATE', c.t, c.conname);
  END LOOP;
END
$$;
