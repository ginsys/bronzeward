-- A backup restores as it was (persistence-api.md §10.6 "Recovery mode and restore"): a grant, an
-- automation token and a standing approval rule no longer end at a recovery entry. Those that an
-- entry of an earlier version ended stay ended: their epochs are recorded here, once.
CREATE TABLE lapsed_epoch (
  epoch text PRIMARY KEY REFERENCES recovery_epoch (epoch)
);
INSERT INTO lapsed_epoch (epoch)
  SELECT e.epoch FROM recovery_epoch e, installation_state i WHERE e.epoch <> i.epoch;
CALL make_immutable('lapsed_epoch');

-- A restored rule approves plans of a later epoch than its own, so an approval names its rule by
-- the rule and its author alone. NOT VALID: every existing row met the stricter key this replaces.
ALTER TABLE approval_rule ADD CONSTRAINT approval_rule_of_author UNIQUE (id, author);
ALTER TABLE approval ADD CONSTRAINT approval_of_rule FOREIGN KEY (rule, rule_author)
  REFERENCES approval_rule (id, author) NOT VALID;
ALTER TABLE approval DROP CONSTRAINT approval_rule_binding;
