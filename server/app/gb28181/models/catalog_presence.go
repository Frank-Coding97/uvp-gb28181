package models

import (
	"database/sql/driver"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// CatalogPresence keeps withdrawn channels available for historical attribution
// while hiding them from current resource queries. Unscoped reads include them.
type CatalogPresence bool

func (p *CatalogPresence) Scan(value any) error {
	if value == nil {
		*p = false
		return nil
	}
	converted, err := driver.Bool.ConvertValue(value)
	if err != nil {
		return err
	}
	*p = CatalogPresence(converted.(bool))
	return nil
}

func (p CatalogPresence) Value() (driver.Value, error) { return bool(p), nil }

func (CatalogPresence) QueryClauses(field *schema.Field) []clause.Interface {
	return []clause.Interface{catalogPresenceQueryClause{field: field}}
}

type catalogPresenceQueryClause struct{ field *schema.Field }

func (catalogPresenceQueryClause) Name() string               { return "" }
func (catalogPresenceQueryClause) Build(clause.Builder)       {}
func (catalogPresenceQueryClause) MergeClause(*clause.Clause) {}

func (q catalogPresenceQueryClause) ModifyStatement(stmt *gorm.Statement) {
	if stmt.Unscoped {
		return
	}
	if _, exists := stmt.Clauses["catalog_presence_enabled"]; exists {
		return
	}
	// Keep caller OR branches inside one group, as GORM's soft-delete filter does.
	if current, ok := stmt.Clauses["WHERE"]; ok {
		if where, ok := current.Expression.(clause.Where); ok {
			for _, expr := range where.Exprs {
				if branch, ok := expr.(clause.OrConditions); ok && len(branch.Exprs) == 1 {
					where.Exprs = []clause.Expression{clause.And(where.Exprs...)}
					current.Expression = where
					stmt.Clauses["WHERE"] = current
					break
				}
			}
		}
	}
	stmt.AddClause(clause.Where{Exprs: []clause.Expression{
		clause.Eq{Column: clause.Column{Table: clause.CurrentTable, Name: q.field.DBName}, Value: true},
	}})
	stmt.Clauses["catalog_presence_enabled"] = clause.Clause{}
}
