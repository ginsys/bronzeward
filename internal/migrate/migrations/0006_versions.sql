-- What a saved version stores (persistence-api.md §3.8). Nothing writes these tables yet. The
-- release before this one writes none of them, and what it writes meets every constraint here (§11
-- rule 8). It deletes a cluster without naming them, so their rows go, by cascade, with the
-- operation, the release or the cluster that they hang on.

-- The save draft of a cluster: the release of a saved version belongs to it, and an import that
-- waits stands in it. The release before this one can discard it; a new one is then set.
ALTER TABLE cluster ADD COLUMN save_draft text;
ALTER TABLE cluster ADD CONSTRAINT cluster_save_draft FOREIGN KEY (save_draft, id)
  REFERENCES draft (id, cluster) DEFERRABLE INITIALLY IMMEDIATE;

-- The name a renamed library item is shown under.
ALTER TABLE fragment ADD COLUMN shown_name text
  CHECK (shown_name ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?$' AND octet_length(shown_name) <= 63);
ALTER TABLE profile ADD COLUMN shown_name text
  CHECK (shown_name ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?$' AND octet_length(shown_name) <= 63);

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

-- A text's references are written in the transaction that writes the text.
CREATE FUNCTION refuse_late_own_text_row() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  w xid8;
BEGIN
  SELECT writer INTO w FROM own_text WHERE id = NEW.own_text;
  IF w IS NULL THEN
    RAISE EXCEPTION 'table %: no such text', TG_TABLE_NAME USING ERRCODE = 'foreign_key_violation';
  ELSIF w <> pg_current_xact_id() THEN
    RAISE EXCEPTION 'table %: a row of a committed text is refused', TG_TABLE_NAME USING ERRCODE = 'BW001';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER with_own_text BEFORE INSERT ON own_text_reference
  FOR EACH ROW EXECUTE FUNCTION refuse_late_own_text_row();
ALTER TABLE own_text_reference ADD CONSTRAINT own_text_reference_text FOREIGN KEY (own_text, cluster)
  REFERENCES own_text (id, cluster) DEFERRABLE INITIALLY IMMEDIATE;
ALTER TABLE release_own_text ADD CONSTRAINT release_own_text_text FOREIGN KEY (own_text, cluster)
  REFERENCES own_text (id, cluster) DEFERRABLE INITIALLY IMMEDIATE;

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
  CHECK ((place = 'machine') = (machine IS NOT NULL)),
  UNIQUE NULLS NOT DISTINCT (release, place, machine),
  FOREIGN KEY (release, cluster) REFERENCES version (release, cluster) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster) DEFERRABLE INITIALLY IMMEDIATE,
  FOREIGN KEY (own_text, cluster) REFERENCES own_text (id, cluster) DEFERRABLE INITIALLY IMMEDIATE
);

-- The fragment revisions attached at a place, in order, each under the name shown at the save. A
-- row that a profile brought names the profile revision.
CREATE TABLE version_item (
  release            text NOT NULL,
  cluster            text NOT NULL,
  place              text NOT NULL CHECK (place IN ('all', 'controlplane', 'worker', 'machine')),
  machine            text,
  position           integer NOT NULL CHECK (position >= 0),
  fragment_revision  text NOT NULL REFERENCES fragment_revision (id) DEFERRABLE INITIALLY IMMEDIATE,
  profile_revision   text REFERENCES profile_revision (id) DEFERRABLE INITIALLY IMMEDIATE,
  shown_name         source_name NOT NULL,
  profile_shown_name source_name,
  CHECK ((place = 'machine') = (machine IS NOT NULL)),
  CHECK ((profile_revision IS NULL) = (profile_shown_name IS NULL)),
  UNIQUE NULLS NOT DISTINCT (release, place, machine, position),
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
  FOREIGN KEY (result_text, cluster) REFERENCES own_text (id, cluster) DEFERRABLE INITIALLY IMMEDIATE
);

-- A result names the release that holds the texts, never one that names another in turn.
CREATE FUNCTION refuse_chained_result() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT FROM version_machine WHERE release = NEW.result_release AND machine = NEW.machine
      AND result_release IS NOT NULL) THEN
    RAISE EXCEPTION 'table %: the named release holds no texts of its own for the machine', TG_TABLE_NAME
      USING ERRCODE = 'check_violation', CONSTRAINT = 'version_machine_chained', TABLE = 'version_machine';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER chained BEFORE INSERT ON version_machine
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

CALL admit_deletion('($1).cluster', 'own_text', 'save_request', 'save_request_change', 'save_request_import',
  'save_request_machine', 'version', 'version_text', 'version_item', 'version_author', 'version_machine');

-- Going back can give one release two revisions of one fragment name: a machine imported since the
-- chosen version keeps the newest version's texts, and the others return to that version's. A row
-- that a version copies from another release so that a machine compiles it is from_version, and the
-- one-revision-per-name rule does not count it. Fragment rows only: a saved release writes no
-- profile rows, where UNIQUE (release, profile) would refuse the same case. Building the index scans
-- release_source.
ALTER TABLE release_source ADD COLUMN from_version boolean NOT NULL DEFAULT false;
DROP INDEX release_source_fragment;
CREATE UNIQUE INDEX release_source_fragment ON release_source (release, fragment)
  WHERE (scope = 'cluster' OR adoption_revision IS NOT NULL) AND NOT from_version;

-- A release compiled from a version's result text names that text as a reproduction source. NOT
-- VALID, and left so: every existing row met the stricter check this replaces, and validating would
-- scan the table.
ALTER TABLE dependency DROP CONSTRAINT dependency_source_revision_check;
ALTER TABLE dependency ADD CONSTRAINT dependency_source_revision_check
  CHECK (source_revision ~ '^(ibr|frv|own)_[a-z2-7]{26}$') NOT VALID;
