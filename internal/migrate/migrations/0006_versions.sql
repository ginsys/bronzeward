-- What a saved version stores (persistence-api.md §3.8). Nothing writes these tables yet. The
-- release before this one writes none of them, and what it writes meets every constraint here (§11
-- rule 8). It deletes a cluster without naming them, so their rows go, by cascade, with the
-- operation, the release or the cluster that they hang on.

-- The save draft of a cluster: the release of a saved version belongs to it, and an import that
-- waits stands in it. The release before this one can discard it; a new one is then set.
--
-- The constraints on the tables of earlier migrations are NOT VALID, and left so: every existing row
-- has the new column empty, and validating would scan the table under the migration's lock (§11
-- rule 4).
ALTER TABLE cluster ADD COLUMN save_draft text;
ALTER TABLE cluster ADD CONSTRAINT cluster_save_draft FOREIGN KEY (save_draft, id)
  REFERENCES draft (id, cluster) DEFERRABLE INITIALLY IMMEDIATE NOT VALID;

-- The name a renamed library item is shown under.
ALTER TABLE fragment ADD COLUMN shown_name text;
ALTER TABLE fragment ADD CONSTRAINT fragment_shown_name_check
  CHECK (shown_name ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?$' AND octet_length(shown_name) <= 63) NOT VALID;
ALTER TABLE profile ADD COLUMN shown_name text;
ALTER TABLE profile ADD CONSTRAINT profile_shown_name_check
  CHECK (shown_name ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?$' AND octet_length(shown_name) <= 63) NOT VALID;

-- A sanitized text of a version: an own text of a place, or the result of a machine. Its references
-- are own_text_reference's rows and its embedded ones.
CREATE TABLE own_text (
  id       text PRIMARY KEY CHECK (id ~ '^own_[a-z2-7]{26}$'),
  cluster  text NOT NULL REFERENCES cluster (id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  document text NOT NULL,
  embedded jsonb NOT NULL CHECK (jsonb_typeof(embedded) = 'array'),
  writer   xid8 NOT NULL,
  UNIQUE (id, cluster)
);
CALL make_immutable('own_text');
CREATE TRIGGER writer BEFORE INSERT ON own_text FOR EACH ROW EXECUTE FUNCTION stamp_revision_writer();

-- 0004 announces a key from own_text_reference and release_own_text to own_text. Neither is here:
-- tests of the release before this one write those rows with no text, and they run on this schema.
-- A text is immutable and goes only with its cluster, and a release's rows have one writer, so the
-- two checks below hold what the keys would, for a writer that writes a text before its references.

-- A text's references are written in the transaction that writes the text, for its cluster.
CREATE FUNCTION refuse_late_own_text_row() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  w xid8;
  c text;
BEGIN
  SELECT writer, cluster INTO w, c FROM own_text WHERE id = NEW.own_text;
  IF w <> pg_current_xact_id() THEN
    RAISE EXCEPTION 'table %: a row of a committed text is refused', TG_TABLE_NAME USING ERRCODE = 'BW001';
  ELSIF c <> NEW.cluster THEN
    RAISE EXCEPTION 'table %: a text of another cluster', TG_TABLE_NAME
      USING ERRCODE = 'foreign_key_violation', CONSTRAINT = 'own_text_reference_text', TABLE = 'own_text_reference';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER with_own_text BEFORE INSERT ON own_text_reference
  FOR EACH ROW EXECUTE FUNCTION refuse_late_own_text_row();

-- A text's reference may be the typed one to the Talos CA key, as an import base's may.
ALTER TABLE own_text_reference
  ALTER COLUMN version DROP NOT NULL,
  ALTER COLUMN generation DROP NOT NULL,
  DROP CONSTRAINT own_text_reference_kind_check,
  ADD CONSTRAINT own_text_reference_kind_check
    CHECK (kind IN ('string', 'integer', 'boolean', 'mapping', 'talos-ca-key')),
  ADD CONSTRAINT own_text_reference_ca_key CHECK (CASE WHEN kind = 'talos-ca-key'
    THEN name = 'talos/ca-key' AND version IS NULL AND generation IS NULL
    ELSE version IS NOT NULL AND generation IS NOT NULL END);

-- What a save was asked to take. The commit removes the waiting rows it names, so the rows here
-- keep who wrote each change (§10.5); an import's author is its revision's.
CREATE TABLE save_request (
  operation text PRIMARY KEY REFERENCES operation (id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  cluster   text NOT NULL REFERENCES cluster (id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  base      text,
  back      text,
  writer    xid8 NOT NULL,
  UNIQUE (operation, cluster),
  FOREIGN KEY (base, cluster) REFERENCES release (id, cluster) DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (back, cluster) REFERENCES release (id, cluster) DEFERRABLE INITIALLY IMMEDIATE
);
CALL make_immutable('save_request');
CREATE TRIGGER writer BEFORE INSERT ON save_request FOR EACH ROW EXECUTE FUNCTION stamp_revision_writer();

CREATE FUNCTION require_save_operation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT FROM operation o JOIN draft d ON d.id = o.draft
      WHERE o.id = NEW.operation AND o.kind = 'publish' AND d.cluster = NEW.cluster) THEN
    RAISE EXCEPTION 'table %: not a publication job of the cluster', TG_TABLE_NAME
      USING ERRCODE = 'check_violation', CONSTRAINT = 'save_request_operation', TABLE = 'save_request';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER operation BEFORE INSERT ON save_request FOR EACH ROW EXECUTE FUNCTION require_save_operation();

CREATE FUNCTION refuse_late_save_row() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  w xid8;
BEGIN
  SELECT writer INTO w FROM save_request WHERE operation = NEW.operation;
  IF w IS NULL THEN
    RAISE EXCEPTION 'table %: no such request', TG_TABLE_NAME USING ERRCODE = 'foreign_key_violation';
  ELSIF w <> pg_current_xact_id() THEN
    RAISE EXCEPTION 'table %: a row of a committed request is refused', TG_TABLE_NAME USING ERRCODE = 'BW001';
  END IF;
  RETURN NEW;
END
$$;

CREATE TABLE save_request_change (
  operation text NOT NULL,
  cluster   text NOT NULL,
  change    text NOT NULL CHECK (change ~ '^chg_[a-z2-7]{26}$'),
  revision  bigint NOT NULL CHECK (revision >= 1),
  author    text NOT NULL REFERENCES principal (id) DEFERRABLE INITIALLY IMMEDIATE,
  PRIMARY KEY (operation, change),
  FOREIGN KEY (operation, cluster) REFERENCES save_request (operation, cluster) ON DELETE CASCADE
    DEFERRABLE INITIALLY IMMEDIATE
);

CREATE TABLE save_request_import (
  operation            text NOT NULL,
  cluster              text NOT NULL,
  machine              text NOT NULL,
  import_base_revision text NOT NULL,
  PRIMARY KEY (operation, machine),
  FOREIGN KEY (operation, cluster) REFERENCES save_request (operation, cluster) ON DELETE CASCADE
    DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster) DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (import_base_revision, machine) REFERENCES import_base_revision (id, machine)
    DEFERRABLE INITIALLY IMMEDIATE
);

-- The machines the version is to cover, and those accepted without a comparison.
CREATE TABLE save_request_machine (
  operation    text NOT NULL,
  cluster      text NOT NULL,
  machine      text NOT NULL,
  not_compared boolean NOT NULL,
  PRIMARY KEY (operation, machine),
  FOREIGN KEY (operation, cluster) REFERENCES save_request (operation, cluster) ON DELETE CASCADE
    DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster) DEFERRABLE INITIALLY IMMEDIATE
);

CALL make_immutable('save_request_change');
CALL make_immutable('save_request_import');
CALL make_immutable('save_request_machine');
CREATE TRIGGER with_request BEFORE INSERT ON save_request_change
  FOR EACH ROW EXECUTE FUNCTION refuse_late_save_row();
CREATE TRIGGER with_request BEFORE INSERT ON save_request_import
  FOR EACH ROW EXECUTE FUNCTION refuse_late_save_row();
CREATE TRIGGER with_request BEFORE INSERT ON save_request_machine
  FOR EACH ROW EXECUTE FUNCTION refuse_late_save_row();

-- A release that a save or going back made. A release with no row here is a publication's.
CREATE TABLE version (
  release      text PRIMARY KEY,
  cluster      text NOT NULL REFERENCES cluster (id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  made_by      text NOT NULL CHECK (made_by IN ('save', 'back')),
  from_release text,
  CHECK ((made_by = 'back') = (from_release IS NOT NULL)),
  CHECK (from_release <> release),
  UNIQUE (release, cluster),
  FOREIGN KEY (release, cluster) REFERENCES release (id, cluster) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (from_release, cluster) REFERENCES release (id, cluster) DEFERRABLE INITIALLY IMMEDIATE
);

-- The own text of a place. No row for a machine: its own text is its import base. No row for
-- another place: it has none. A text that did not change is the same own_text in the next version.
CREATE TABLE version_text (
  release  text NOT NULL,
  cluster  text NOT NULL,
  place    text NOT NULL CHECK (place IN ('all', 'controlplane', 'worker', 'machine')),
  machine  text,
  own_text text NOT NULL,
  -- The settings that a change wrote in the text and that still stand there, each as
  -- {"document": ..., "pointer": ...}: places only, never a value.
  typed    jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(typed) = 'array' AND NOT jsonb_path_exists(typed,
    'strict $[*] ? (@.type() != "object" || exists(@.keyvalue() ? (@.key != "document" && @.key != "pointer" || @.value.type() != "string")))',
    '{}', true) AND NOT jsonb_path_exists(typed, '$[*] ? (!exists(@.document) || !exists(@.pointer))', '{}', true)),
  CHECK ((place = 'machine') = (machine IS NOT NULL)),
  UNIQUE NULLS NOT DISTINCT (release, place, machine),
  FOREIGN KEY (release, cluster) REFERENCES version (release, cluster) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster) DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (own_text, cluster) REFERENCES own_text (id, cluster) DEFERRABLE INITIALLY IMMEDIATE
);

-- The fragment revisions attached at a place, in order, each under the name shown at the save. A
-- row that a profile brought names the profile revision, and each row the machines that have it so:
-- at a place that several machines reach, not all of them need to.
CREATE TABLE version_item (
  release            text NOT NULL,
  cluster            text NOT NULL,
  place              text NOT NULL CHECK (place IN ('all', 'controlplane', 'worker', 'machine')),
  machine            text,
  position           integer NOT NULL CHECK (position >= 0),
  fragment_revision  text NOT NULL,
  fragment_owner     text NOT NULL,
  profile_revision   text,
  profile_owner      text,
  shown_name         source_name NOT NULL,
  profile_shown_name source_name,
  machines           text[] NOT NULL CHECK (cardinality(machines) >= 1 AND array_position(machines, NULL) IS NULL),
  CHECK ((place = 'machine') = (machine IS NOT NULL)),
  CHECK (machine IS NULL OR machines = ARRAY[machine]),
  CHECK (fragment_owner IN (cluster, 'library')),
  CHECK (profile_owner IN (cluster, 'library')),
  CHECK ((profile_revision IS NULL) = (profile_shown_name IS NULL)),
  CHECK ((profile_revision IS NULL) = (profile_owner IS NULL)),
  UNIQUE NULLS NOT DISTINCT (release, place, machine, position),
  FOREIGN KEY (fragment_revision, fragment_owner) REFERENCES fragment_revision (id, owner)
    DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (profile_revision, profile_owner) REFERENCES profile_revision (id, owner)
    DEFERRABLE INITIALLY IMMEDIATE,
  CONSTRAINT version_item_brought FOREIGN KEY (profile_revision, fragment_revision)
    REFERENCES profile_revision_fragment (revision, fragment_revision) DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (release, cluster) REFERENCES version (release, cluster) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster) DEFERRABLE INITIALLY IMMEDIATE
);

-- Who wrote what stands at a place: the authors of the changes that made its texts and its list of
-- items, in this version and those before it. It outlives the waiting rows, and it is what marks a
-- person who approves their own work (§10.5).
CREATE TABLE version_author (
  release   text NOT NULL,
  cluster   text NOT NULL,
  place     text NOT NULL CHECK (place IN ('all', 'controlplane', 'worker', 'machine')),
  machine   text,
  principal text NOT NULL REFERENCES principal (id) DEFERRABLE INITIALLY IMMEDIATE,
  CHECK ((place = 'machine') = (machine IS NOT NULL)),
  UNIQUE NULLS NOT DISTINCT (release, place, machine, principal),
  FOREIGN KEY (release, cluster) REFERENCES version (release, cluster) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster) DEFERRABLE INITIALLY IMMEDIATE
);

-- A machine of a version. Its result is the texts of another release, or one text of its own. Its
-- role and the import base revision that its own text comes from are its release_machine row's.
CREATE TABLE version_machine (
  release        text NOT NULL,
  cluster        text NOT NULL,
  machine        text NOT NULL,
  text_order     text[] NOT NULL CHECK (cardinality(text_order) >= 1),
  result_release text,
  result_text    text,
  not_compared   boolean NOT NULL,
  PRIMARY KEY (release, machine),
  CHECK (num_nonnulls(result_release, result_text) = 1),
  CHECK (result_release <> release),
  FOREIGN KEY (release, cluster) REFERENCES version (release, cluster) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (release, machine) REFERENCES release_machine (release, machine) DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (result_release, cluster) REFERENCES release (id, cluster) DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (result_release, machine) REFERENCES release_machine (release, machine)
    DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (result_text, cluster) REFERENCES own_text (id, cluster) DEFERRABLE INITIALLY IMMEDIATE,
  -- A result text is one that the release was compiled from, in whichever order the two are written.
  CONSTRAINT version_machine_held FOREIGN KEY (release, result_text) REFERENCES release_own_text (release, own_text)
    DEFERRABLE INITIALLY DEFERRED
);

-- A result names the release that holds the texts, never one that names another in turn, nor a
-- version without a row for the machine, nor one that composes the machine from another import base:
-- hiding a base hides what came from it (§3.8). Checked at commit, whatever the order of the rows.
CREATE FUNCTION refuse_chained_result() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT FROM version_machine WHERE release = NEW.result_release AND machine = NEW.machine
      AND result_release IS NOT NULL)
    OR EXISTS (SELECT FROM version v WHERE v.release = NEW.result_release AND NOT EXISTS (SELECT
      FROM version_machine m WHERE m.release = v.release AND m.machine = NEW.machine)) THEN
    RAISE EXCEPTION 'table %: the named release holds no texts of its own for the machine', TG_TABLE_NAME
      USING ERRCODE = 'check_violation', CONSTRAINT = 'version_machine_chained', TABLE = 'version_machine';
  END IF;
  IF EXISTS (SELECT FROM release_machine a, release_machine b
      WHERE a.release = NEW.release AND b.release = NEW.result_release AND a.machine = NEW.machine
        AND b.machine = NEW.machine AND a.import_base_revision <> b.import_base_revision) THEN
    RAISE EXCEPTION 'table %: the named release composes the machine from another import base', TG_TABLE_NAME
      USING ERRCODE = 'check_violation', CONSTRAINT = 'version_machine_base', TABLE = 'version_machine';
  END IF;
  RETURN NEW;
END
$$;
CREATE CONSTRAINT TRIGGER chained AFTER INSERT ON version_machine DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW WHEN (NEW.result_release IS NOT NULL) EXECUTE FUNCTION refuse_chained_result();

-- A version's rows are written in the transaction that writes its release.
CALL make_immutable('version');
CALL make_immutable('version_text');
CALL make_immutable('version_item');
CALL make_immutable('version_author');
CALL make_immutable('version_machine');
CREATE TRIGGER with_release BEFORE INSERT ON version FOR EACH ROW EXECUTE FUNCTION refuse_late_release_row();
CREATE TRIGGER with_release BEFORE INSERT ON version_text FOR EACH ROW EXECUTE FUNCTION refuse_late_release_row();
CREATE TRIGGER with_release BEFORE INSERT ON version_item FOR EACH ROW EXECUTE FUNCTION refuse_late_release_row();
CREATE TRIGGER with_release BEFORE INSERT ON version_author FOR EACH ROW EXECUTE FUNCTION refuse_late_release_row();
CREATE TRIGGER with_release BEFORE INSERT ON version_machine FOR EACH ROW EXECUTE FUNCTION refuse_late_release_row();

-- The texts of a version's release are stored ones of its cluster.
CREATE FUNCTION require_release_own_text() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT FROM version WHERE release = NEW.release)
    AND NOT EXISTS (SELECT FROM own_text WHERE id = NEW.own_text AND cluster = NEW.cluster) THEN
    RAISE EXCEPTION 'release_own_text: no such text of the cluster'
      USING ERRCODE = 'foreign_key_violation', CONSTRAINT = 'release_own_text_text', TABLE = 'release_own_text';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER own_text_written AFTER INSERT ON release_own_text DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION require_release_own_text();

CALL admit_deletion('($1).cluster', 'own_text', 'save_request','save_request_change', 'save_request_import',
  'save_request_machine', 'version', 'version_text', 'version_item', 'version_author', 'version_machine');

-- Going back can give one release two revisions of one fragment name: a machine imported since the
-- chosen version keeps the newest version's texts, and the others return to that version's. A row
-- that a version copies from another release so that a machine compiles it is from_version, and the
-- one-revision-per-name rule does not count it. Fragment rows only: a saved release writes no
-- profile rows, where UNIQUE (release, profile) would refuse the same case.
--
-- A trigger keeps the rule in place of the unique index, because building an index scans the table
-- and blocks the previous release's inserts (§11 rule 4). Only the release's own transaction writes
-- its rows, so no two writers race. The trigger answers as the index did, and its name sorts after
-- with_release, which refuses a late row first.
ALTER TABLE release_source ADD COLUMN from_version boolean NOT NULL DEFAULT false;
DROP INDEX release_source_fragment;
CREATE FUNCTION refuse_second_fragment_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT FROM release_source WHERE release = NEW.release AND fragment = NEW.fragment
      AND (scope = 'cluster' OR adoption_revision IS NOT NULL) AND NOT from_version) THEN
    RAISE EXCEPTION 'release_source: a second revision of a fragment name is refused'
      USING ERRCODE = 'unique_violation', CONSTRAINT = 'release_source_fragment', TABLE = 'release_source';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER without_second_revision BEFORE INSERT ON release_source FOR EACH ROW
  WHEN (NEW.fragment IS NOT NULL AND (NEW.scope = 'cluster' OR NEW.adoption_revision IS NOT NULL)
    AND NOT NEW.from_version)
  EXECUTE FUNCTION refuse_second_fragment_revision();

-- A version's release may also declare an effective dependency by one of its own texts, or by a
-- fragment revision that a place of it or the release that holds the machine's result has: its
-- assignment selects nothing. A publication is judged as before.
CREATE OR REPLACE FUNCTION require_effective_occurrence() RETURNS trigger LANGUAGE plpgsql AS $$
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
                                            AND s.fragment_revision = o.source_fragment_revision)))
           OR EXISTS (SELECT FROM version v
                        JOIN release_own_text t ON t.release = v.release AND t.own_text = o.source_revision
                        JOIN own_text_reference d ON d.own_text = t.own_text
                       WHERE v.release = o.release AND d.name = o.reference
                         AND (d.version = o.version AND d.generation = o.object
                           OR d.kind = 'talos-ca-key' AND o.object =
                             'access/talos-ca/' || (SELECT c.cluster FROM machine c WHERE c.id = o.machine)))
           OR EXISTS (SELECT FROM fragment_reference d WHERE d.revision = o.source_fragment_revision
                        AND d.name = o.reference AND d.version = o.version AND d.generation = o.object)
              AND (EXISTS (SELECT FROM version_item i WHERE i.release = o.release
                             AND i.fragment_revision = o.source_fragment_revision)
                OR EXISTS (SELECT FROM version_machine m JOIN release_source s ON s.release = m.result_release
                            WHERE m.release = o.release AND m.machine = o.machine
                              AND s.fragment_revision = o.source_fragment_revision)))) THEN
    RAISE EXCEPTION 'dependency: an effective dependency without a declared occurrence is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'dependency_effective', TABLE = 'dependency';
  END IF;
  RETURN NULL;
END
$$;

-- A release compiled from a version's result text names that text as a reproduction source. NOT
-- VALID, and left so: every existing row met the stricter check this replaces, and validating would
-- scan the table.
ALTER TABLE dependency DROP CONSTRAINT dependency_source_revision_check;
ALTER TABLE dependency ADD CONSTRAINT dependency_source_revision_check
  CHECK (source_revision ~ '^(ibr|frv|own)_[a-z2-7]{26}$') NOT VALID;

-- An own_ source is a text that the release was compiled from. No column holds it, so no key does.
CREATE FUNCTION require_own_text_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT FROM release_own_text WHERE release = NEW.release AND own_text = NEW.source_revision) THEN
    RAISE EXCEPTION 'dependency: a source text that the release was not compiled from is refused'
      USING ERRCODE = 'foreign_key_violation', CONSTRAINT = 'dependency_own_text', TABLE = 'dependency';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER own_source AFTER INSERT ON dependency DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW WHEN (left(NEW.source_revision, 4) = 'own_') EXECUTE FUNCTION require_own_text_source();

-- Only a version's release holds a copied row.
CREATE FUNCTION require_copying_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT FROM version WHERE release = NEW.release) THEN
    RAISE EXCEPTION 'release_source: a copied row of a release that is no version is refused'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'release_source_from_version', TABLE = 'release_source';
  END IF;
  RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER copied AFTER INSERT ON release_source DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW WHEN (NEW.from_version) EXECUTE FUNCTION require_copying_version();
