-- What this release knows of a cluster that a later release saved (persistence-api.md §11.1).
-- Nothing in this release writes the mark or a row of the two text tables.

ALTER TABLE cluster ADD COLUMN saved boolean NOT NULL DEFAULT false;

-- The secret references of a waiting change's text, as fragment_reference holds a revision's. They
-- go with the change, and a write over the change takes them away.
CREATE TABLE waiting_change_reference (
  change     text NOT NULL REFERENCES waiting_change (id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  name       text NOT NULL CHECK (name ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?(/[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$'
               AND octet_length(name) <= 256),
  kind       text NOT NULL CHECK (kind IN ('string', 'integer', 'boolean', 'mapping')),
  version    integer NOT NULL CHECK (version >= 1),
  encoding   text CHECK (encoding = 'base64'),
  generation text NOT NULL CHECK (generation ~ '^gen/cl_[a-z2-7]{26}/ing_[a-z2-7]{26}/[A-Za-z0-9_-]{1,128}$'),
  PRIMARY KEY (change, name),
  CHECK (encoding IS NULL OR kind = 'string')
);

-- The secret references of a version's own text. The release that adds the text adds its table and
-- the foreign key from own_text to it.
CREATE TABLE own_text_reference (
  own_text   text NOT NULL CHECK (own_text ~ '^own_[a-z2-7]{26}$'),
  cluster    text NOT NULL REFERENCES cluster (id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  name       text NOT NULL CHECK (name ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?(/[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$'
               AND octet_length(name) <= 256),
  kind       text NOT NULL CHECK (kind IN ('string', 'integer', 'boolean', 'mapping')),
  version    integer NOT NULL CHECK (version >= 1),
  encoding   text CHECK (encoding = 'base64'),
  generation text NOT NULL CHECK (generation ~ '^gen/cl_[a-z2-7]{26}/ing_[a-z2-7]{26}/[A-Za-z0-9_-]{1,128}$'),
  PRIMARY KEY (own_text, name),
  CHECK (encoding IS NULL OR kind = 'string')
);
CALL make_immutable('own_text_reference');

-- The own texts a release was compiled from, written with the release.
CREATE TABLE release_own_text (
  release  text NOT NULL,
  cluster  text NOT NULL REFERENCES cluster (id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  own_text text NOT NULL CHECK (own_text ~ '^own_[a-z2-7]{26}$'),
  PRIMARY KEY (release, own_text),
  FOREIGN KEY (release, cluster) REFERENCES release (id, cluster) DEFERRABLE INITIALLY IMMEDIATE
);
CALL make_immutable('release_own_text');
CREATE TRIGGER with_release BEFORE INSERT ON release_own_text
  FOR EACH ROW EXECUTE FUNCTION refuse_late_release_row();

CALL admit_deletion('($1).cluster', 'own_text_reference', 'release_own_text');
