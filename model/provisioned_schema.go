package model

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"gorm.io/gorm"
)

// AutoMigrateEnabled controls schema ownership independently of the master node's jobs.
func AutoMigrateEnabled() bool {
	value, present := os.LookupEnv("SQL_AUTO_MIGRATE")
	if !present {
		return true
	}
	enabled, _ := strconv.ParseBool(value)
	return enabled
}

func checkMigrationConfig() error {
	if value, present := os.LookupEnv("SQL_AUTO_MIGRATE"); present {
		if _, err := strconv.ParseBool(value); err != nil {
			return errors.New("SQL_AUTO_MIGRATE must be a boolean")
		}
	}
	if !AutoMigrateEnabled() && os.Getenv("SQL_DSN") == "" {
		return errors.New("SQL_DSN is required when automatic migrations are disabled")
	}
	return nil
}

func checkProvisionedMain(db *gorm.DB) error {
	if err := checkProvisionedTables(db, append(mainSchemaModels(), &SubscriptionPlan{})...); err != nil {
		return err
	}
	// A precreated but empty target must never expose the public installer.
	var ready int
	if err := db.Model(&Setup{}).Select("1").Limit(1).Row().Scan(&ready); err != nil {
		return fmt.Errorf("expected an initialized database with SQL_AUTO_MIGRATE=false: %w", err)
	}
	return nil
}

// Let each dialect quote identifiers and resolve the model's actual columns.
// One empty projection per table also checks read access without loading ledger data.
func checkProvisionedTables(db *gorm.DB, models ...any) error {
	for _, m := range models {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil {
			return err
		}
		rows, err := db.Model(m).Select(stmt.Schema.DBNames).Where("1 = 0").Rows()
		if err != nil {
			return fmt.Errorf("check provisioned table %s: %w", stmt.Schema.Table, err)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}
