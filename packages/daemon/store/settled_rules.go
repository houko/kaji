//go:build !js

package store

import "time"

// A settled rule is one that a session proposed and the user decided about, kept with its project so that no session offers it again. scope_id is the project, or the workspace or session of work without one.
const settledRulesSchema = `
CREATE TABLE IF NOT EXISTS settled_rules (
	scope_id TEXT NOT NULL,
	rule TEXT NOT NULL,
	settled_at INTEGER NOT NULL,
	PRIMARY KEY(scope_id, rule)
);
`

func (s *Store) migrateSettledRules() error {
	_, err := s.db.Exec(settledRulesSchema)
	return err
}

// SettleRule remembers that the user decided about rule.
func (s *Store) SettleRule(scopeID, rule string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.stmts != nil && s.stmts.insertSettledRule != nil {
		_, err = s.stmts.insertSettledRule.Exec(scopeID, rule, time.Now().UnixNano())
	} else {
		_, err = s.db.Exec(`INSERT INTO settled_rules(scope_id, rule, settled_at) VALUES (?, ?, ?) ON CONFLICT(scope_id, rule) DO NOTHING`, scopeID, rule, time.Now().UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.putSettledRule(scopeID, rule)
	}
	return err
}

// RuleSettled reports whether the user decided about rule before.
func (s *Store) RuleSettled(scopeID, rule string) (bool, error) {
	var cacheGen uint64
	if s.cache != nil {
		if settled, hit, gen := s.cache.getSettledRule(scopeID, rule); hit {
			return settled, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		settled bool
		err     error
	)
	if s.stmts != nil && s.stmts.isRuleSettled != nil {
		err = s.stmts.isRuleSettled.QueryRow(scopeID, rule).Scan(&settled)
	} else {
		err = s.roDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM settled_rules WHERE scope_id = ? AND rule = ?)`, scopeID, rule).Scan(&settled)
	}
	if err == nil && s.cache != nil {
		s.cache.setSettledRule(scopeID, rule, cacheGen, settled)
	}
	return settled, err
}
