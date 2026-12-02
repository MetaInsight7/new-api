package model

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const legacyAccessTokenRetireAtOptionKey = "LegacyAccessTokenRetireAt"

var legacyUserAccessTokenColumns = []string{"access_token", "access_token_created_at"}

// migrateLegacyUserAccessTokenStorage removes the retired plaintext dashboard
// credential after scoped access tokens have replaced it.
func migrateLegacyUserAccessTokenStorage(db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("migrate legacy user access token storage: database is nil")
	}
	tableName := ""
	if db.Statement != nil {
		tableName = db.Statement.Table
	}
	if tableName == "" {
		statement := &gorm.Statement{DB: db}
		if err := statement.Parse(&User{}); err != nil {
			return fmt.Errorf("parse users schema: %w", err)
		}
		tableName = statement.Schema.Table
	}
	migrator := db.Migrator()
	if migrator.HasTable(tableName) {
		if migrator.HasColumn(tableName, "access_token") {
			if err := dropLegacyUserAccessTokenIndexes(db, tableName); err != nil {
				return err
			}
		}
		for _, columnName := range legacyUserAccessTokenColumns {
			if !migrator.HasColumn(tableName, columnName) {
				continue
			}
			if err := db.Exec(
				"ALTER TABLE ? DROP COLUMN ?",
				clause.Table{Name: tableName},
				clause.Column{Name: columnName},
			).Error; err != nil {
				return fmt.Errorf("drop retired %s.%s column: %w", tableName, columnName, err)
			}
		}
	}

	optionDB := db.Session(&gorm.Session{NewDB: true})
	if optionDB.Migrator().HasTable(&Option{}) {
		if err := optionDB.Where(map[string]any{"key": legacyAccessTokenRetireAtOptionKey}).Delete(&Option{}).Error; err != nil {
			return fmt.Errorf("delete retired %s option: %w", legacyAccessTokenRetireAtOptionKey, err)
		}
	}
	return nil
}

func dropLegacyUserAccessTokenIndexes(db *gorm.DB, tableName string) error {
	if db.Dialector.Name() == "postgres" {
		var constraints []string
		if err := db.Raw(`
SELECT DISTINCT constraint_meta.conname
FROM pg_catalog.pg_constraint AS constraint_meta
JOIN LATERAL unnest(constraint_meta.conkey) AS constraint_column(attnum) ON true
JOIN pg_catalog.pg_attribute AS attribute_meta
  ON attribute_meta.attrelid = constraint_meta.conrelid
 AND attribute_meta.attnum = constraint_column.attnum
WHERE constraint_meta.conrelid = to_regclass(?)
  AND constraint_meta.contype = 'u'
  AND attribute_meta.attname = ?
ORDER BY constraint_meta.conname`, tableName, "access_token").Scan(&constraints).Error; err != nil {
			return fmt.Errorf("inspect retired %s.access_token constraints: %w", tableName, err)
		}
		for _, constraintName := range constraints {
			if err := db.Exec(
				"ALTER TABLE ? DROP CONSTRAINT ?",
				clause.Table{Name: tableName},
				clause.Column{Name: constraintName},
			).Error; err != nil {
				return fmt.Errorf("drop retired %s access-token constraint %q: %w", tableName, constraintName, err)
			}
		}
	}

	indexes, err := db.Migrator().GetIndexes(tableName)
	if err != nil {
		return fmt.Errorf("inspect retired %s.access_token indexes: %w", tableName, err)
	}
	for _, index := range indexes {
		containsAccessToken := false
		for _, columnName := range index.Columns() {
			if strings.EqualFold(columnName, "access_token") {
				containsAccessToken = true
				break
			}
		}
		if !containsAccessToken {
			continue
		}
		if primary, ok := index.PrimaryKey(); ok && primary {
			return fmt.Errorf("refusing to drop primary index %q containing retired %s.access_token", index.Name(), tableName)
		}
		if err := db.Migrator().DropIndex(tableName, index.Name()); err != nil {
			return fmt.Errorf("drop retired %s access-token index %q: %w", tableName, index.Name(), err)
		}
	}
	return nil
}
