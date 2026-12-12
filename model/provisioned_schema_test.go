package model

import (
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProvisionedSchema(t *testing.T) {
	originalDB, originalLog, master, path := DB, LOG_DB, common.IsMasterNode, common.SQLitePath
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldDeadline := LegacyAccessTokenRetireAt()
	t.Cleanup(func() {
		DB, LOG_DB, common.IsMasterNode, common.SQLitePath = originalDB, originalLog, master, path
		common.SetDatabaseTypes(oldMain, oldLog)
		legacyAccessTokenRetireAt.Store(oldDeadline)
		initCol()
	})
	common.IsMasterNode = true
	common.SQLitePath = filepath.Join(t.TempDir(), "precreated.db")
	t.Setenv("LOG_SQL_DSN", "")
	t.Setenv("SQL_DSN", "")
	t.Setenv("SQL_AUTO_MIGRATE", "false")
	require.ErrorContains(t, InitDB(), "SQL_DSN")
	t.Setenv("SQL_DSN", "local")
	t.Setenv("SQL_AUTO_MIGRATE", "invalid")
	require.ErrorContains(t, InitDB(), "SQL_AUTO_MIGRATE")
	t.Setenv("SQL_AUTO_MIGRATE", "false")
	require.ErrorContains(t, InitDB(), "channels")
	assert.False(t, DB.Migrator().HasTable(&Channel{}))
	sqlDB, err := DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	t.Setenv("SQL_AUTO_MIGRATE", "true")
	require.NoError(t, InitDB())
	require.NoError(t, InitLogDB())
	require.ErrorContains(t, checkProvisionedMain(DB), "initialized")
	require.NoError(t, DB.Create(&Setup{Version: "test", InitializedAt: 1}).Error)
	want := LegacyAccessTokenRetireAt()
	require.NoError(t, CloseDB())

	t.Setenv("SQL_AUTO_MIGRATE", "false")
	legacyAccessTokenRetireAt.Store(0)
	require.NoError(t, InitDB())
	require.NoError(t, InitLogDB())
	t.Cleanup(func() { require.NoError(t, CloseDB()) })
	assert.Equal(t, want, LegacyAccessTokenRetireAt())
	assert.True(t, common.IsMasterNode)
	require.NoError(t, DB.Migrator().DropTable(&AuditLog{}))
	require.ErrorContains(t, InitLogDB(), "audit_logs")
	assert.False(t, DB.Migrator().HasTable(&AuditLog{}))
	require.NoError(t, DB.Exec("ALTER TABLE tokens DROP COLUMN model_limits").Error)
	require.Error(t, checkProvisionedMain(DB))
}
