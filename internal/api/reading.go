package api

// How a plan reads (persistence-api.md §8.1; §10.3.3 "Ending a rule, and what the end reaches"):
// the one place it is derived. Every read of a plan's state, and every transaction that judges one,
// takes it from here. In each term, t is the SQL term of the time it is judged at, and denied the
// SQL term of deniedSubjects' humans as a JSON array (deniedHumans).

// planFrom defines the aliases the reading uses (p, s, a, st, ap, r, ru, re): the plan, its state,
// its approval, the start of its apply under that approval, the principal the approval depends on
// and that principal's revocation, and for an approval by rule the rule and its recorded end.
const planFrom = `FROM plan p JOIN plan_state s ON s.plan = p.id LEFT JOIN approval a ON a.id = s.approval
		LEFT JOIN apply_start st ON st.approval = a.id
		LEFT JOIN principal ap ON ap.id = a.authority LEFT JOIN identity_revocation r ON r.identity = ap.id
		LEFT JOIN approval_rule ru ON ru.id = a.rule LEFT JOIN approval_rule_end re ON re.rule = ru.id`

// awaitsStartSQL is whether an apply-config plan waits for a warden to start its apply: it reads
// approved by a person's approval of the current epoch, and no start names that approval.
func awaitsStartSQL(t, denied string) string {
	return `(p.kind = 'apply-config' AND a.approver IS NOT NULL AND st.approval IS NULL
		AND a.epoch = (SELECT epoch FROM installation_state) AND (` + planStateAt(t, denied) + `) = 'approved')`
}

// applyWindowSQL is where a started apply stands against its window at the term t, with the alias st the
// start: none (no window, so now), before (not yet open), open, or closed. It is the one place the
// window is judged: the candidate read, the commitment and every plan read take it from here, so a
// plan is sent exactly where it reads open or none.
func applyWindowSQL(t string) string {
	return `(CASE WHEN st.window_until IS NULL THEN 'none' WHEN ` + t + ` < st.window_from THEN 'before'
		WHEN ` + t + ` < st.window_until THEN 'open' ELSE 'closed' END)`
}

// ruleOpensSQL and ruleClosesSQL are the occurrence of a rule's daily window (persistence-api.md
// §10.3.3 "A rule's window") that is open at the term t, else the next to open, with the alias ru the
// rule: NULL for a rule with no window. rule_window is the one place the wall clock is judged.
func ruleOpensSQL(t string) string {
	return `(SELECT w.opens FROM rule_window(` + t + `, ru.window_zone, ru.window_from, ru.window_until) w)`
}

func ruleClosesSQL(t string) string {
	return `(SELECT w.closes FROM rule_window(` + t + `, ru.window_zone, ru.window_from, ru.window_until) w)`
}

// applyWindowStateSQL is where an approved plan stands against the window its approval gives it at the
// term t: none (no window, so now), before (not yet open), open, or closed. A rule's window is closed for
// a plan when its next opening is no earlier than the plan's expiry or the rule's own, because the plan
// is then never sent. Otherwise it is a started apply's window (applyWindowSQL), the alias st. It is the
// one place either is judged: the candidate read, the commitment and every plan read take it from here.
func applyWindowStateSQL(t string) string {
	return `(CASE WHEN ru.window_zone IS NULL THEN ` + applyWindowSQL(t) + `
		WHEN ` + ruleOpensSQL(t) + ` <= ` + t + ` THEN CASE WHEN ` + t + ` < least(p.expires_at, ru.expires_at) THEN 'open' ELSE 'closed' END
		WHEN ` + ruleOpensSQL(t) + ` < least(p.expires_at, ru.expires_at) THEN 'before' ELSE 'closed' END)`
}

// applyWindowFromSQL and applyWindowUntilSQL are the ends of the window applyWindowStateSQL judges: a
// start's, or the occurrence of a rule's that is open or next; NULL for none.
func applyWindowFromSQL(t string) string { return `coalesce(st.window_from, ` + ruleOpensSQL(t) + `)` }
func applyWindowUntilSQL(t string) string {
	return `coalesce(st.window_until, ` + ruleClosesSQL(t) + `)`
}

// listedSQL is whether deniedSubjects lists the human whose principal row has the alias p.
func listedSQL(p, denied string) string {
	return `EXISTS (SELECT FROM jsonb_to_recordset(` + denied + `::jsonb) AS d(iss text, sub text)
		WHERE d.iss = ` + p + `.iss AND d.sub = ` + p + `.sub)`
}

// revokedSQL is the reason an approved plan reads revoked, NULL where it does not. A person's
// approval ends only by its approver's identity revocation, recorded before the plan's expiry, a
// missing time counting as before. A rule's approval of the current epoch ends by its author's
// identity, revoked so or listed with no revocation recorded, and else by the earlier of the rule's
// recorded end and its expiry, once reached and before the plan's expiry.
func revokedSQL(t, denied string) string {
	const current = `(a.rule IS NOT NULL AND a.epoch = (SELECT epoch FROM installation_state))`
	ended := `least(CASE WHEN re.at <= ` + t + ` THEN re.at END, CASE WHEN ru.expires_at <= ` + t + ` THEN ru.expires_at END)`
	return `CASE WHEN s.state <> 'approved' THEN NULL
		WHEN (a.rule IS NULL OR ` + current + `) AND ap.revoked AND (r.at IS NULL OR r.at < p.expires_at) THEN 'identity-revoked'
		WHEN ` + current + ` AND NOT ap.revoked AND ` + listedSQL("ap", denied) + ` THEN 'identity-revoked'
		WHEN ` + current + ` AND ` + ended + ` < p.expires_at THEN
			CASE WHEN re.at <= ` + t + ` AND re.at <= ru.expires_at THEN
				CASE re.cause WHEN 'revocation' THEN 'rule-revoked' ELSE re.cause END
			ELSE 'rule-expired' END END`
}

// planStateAt is the state a plan reads as: revoked where revokedSQL names a reason, then expired
// for a proposed or approved plan past its expiry, else the stored state.
func planStateAt(t, denied string) string {
	return `CASE WHEN (` + revokedSQL(t, denied) + `) IS NOT NULL THEN 'revoked'
		WHEN s.state IN ('proposed', 'approved') AND p.expires_at <= ` + t + ` THEN 'expired' ELSE s.state END`
}

// projectedState is a clock reading, the state plan $1 reads at it and the reason where that is a
// revocation no transaction has written yet ("" otherwise); $2 is deniedSubjects' humans.
var projectedState = `SELECT c.t, ` + planStateAt("c.t", "$2") + `, coalesce(` + revokedSQL("c.t", "$2") + `, '')
	` + planFrom + ` CROSS JOIN (SELECT clock_timestamp() AS t) c WHERE p.id = $1`

// revokedCause says, in a refusal, why a plan's approval no longer authorizes it.
func revokedCause(reason string) string {
	switch reason {
	case "rule-revoked":
		return "the approval rule is revoked"
	case "rule-expired":
		return "the approval rule has expired"
	case "author-role-lost":
		return "the approval rule's author no longer holds warden"
	case "author-grant-revoked":
		return "a grant of the approval rule's author was revoked"
	}
	return "the approver's identity is revoked"
}
