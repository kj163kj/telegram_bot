package api

import (
	"os"
	"strings"
	"testing"
)

// New groups and migrated groups must get the same default rule definitions.
func TestDefaultSpamDefinitionsMatchMigration(t *testing.T) {
	raw, err := os.ReadFile("../migrate/migrations/043_ai_rule_definitions.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(raw)
	for _, item := range defaultSpamTypes {
		if !strings.Contains(sql, "SET prompt='"+item.Prompt+"', version=version+1\nWHERE type_key='"+item.Key+"'") {
			t.Errorf("%s default definition differs from migration 043", item.Key)
		}
	}
}
