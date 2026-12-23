-- A stand-in for the next release's migration (persistence-api.md §11): previous-release.sh puts it
-- on top of the current schema while the tree has no migration of its own since the previous release.
-- It makes the changes a release may make beside running servers: a new table, a nullable column and
-- a column with a default.
CREATE TABLE next_release_only (id bigint PRIMARY KEY);
ALTER TABLE cluster ADD COLUMN next_release_note text;
ALTER TABLE machine ADD COLUMN next_release_note text;
ALTER TABLE draft ADD COLUMN next_release_flag boolean NOT NULL DEFAULT false;
ALTER TABLE operation ADD COLUMN next_release_flag boolean NOT NULL DEFAULT false;
