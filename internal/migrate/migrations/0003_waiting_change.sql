-- The changes that wait (persistence-api.md §3.7): one list for each cluster, which no publication,
-- plan or release reads. The rows carry the columns of every act, so that a release can list the
-- acts that only the next one writes (§11 rule 8).
CREATE TABLE waiting_change (
  id            text PRIMARY KEY CHECK (id ~ '^chg_[a-z2-7]{26}$'),
  cluster       text NOT NULL REFERENCES cluster (id) ON DELETE CASCADE,
  act           text NOT NULL CHECK (act IN ('set', 'unset', 'leave-out', 'attach', 'detach')),
  place         text NOT NULL CHECK (place IN ('all', 'controlplane', 'worker', 'machine')),
  machine       text,
  document      text,
  pointer       text,
  card          text,
  fragment      text,
  profile       text,
  item_revision text,
  text          text NOT NULL,
  author        text NOT NULL REFERENCES principal (id),
  at            timestamptz NOT NULL,
  -- A number of cluster.change_counter.
  revision      bigint NOT NULL CHECK (revision >= 1),
  CHECK ((place = 'machine') = (machine IS NOT NULL)),
  -- One target: an item of the library for attach and detach, else a setting or a card.
  CHECK (CASE WHEN act IN ('attach', 'detach')
    THEN num_nonnulls(fragment, profile) = 1 AND num_nonnulls(document, pointer, card) = 0
    ELSE num_nonnulls(fragment, profile) = 0 AND (document IS NULL) = (pointer IS NULL) AND (pointer IS NULL) <> (card IS NULL)
    END),
  CHECK ((item_revision IS NOT NULL) = (act = 'attach')),
  CHECK (act = 'set' OR text = ''),
  FOREIGN KEY (machine, cluster) REFERENCES machine (id, cluster) ON DELETE CASCADE,
  UNIQUE (cluster, revision)
);
-- One row for a place and a target.
CREATE UNIQUE INDEX waiting_change_target ON waiting_change
  (cluster, place, machine, document, pointer, card, fragment, profile) NULLS NOT DISTINCT;

-- The last revision a change of the cluster took: it only rises, so no number is used twice. Its
-- update is also the lock that orders the writes of one list (§5 rule 5).
ALTER TABLE cluster ADD COLUMN change_counter bigint NOT NULL DEFAULT 0;

-- The place, act and target of the change that an act records (§10.5), never its value.
ALTER TABLE act ADD COLUMN change jsonb CHECK (jsonb_typeof(change) = 'object');
