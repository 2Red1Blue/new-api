package model

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

func TestUserRegistrationActivityDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			versionQuery := "SELECT version()"
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
				versionQuery = "SELECT sqlite_version()"
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			name := fmt.Sprintf("registration_activity_%d", time.Now().UnixNano())
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: name + "_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)
			if dialect == "postgres" {
				db = db.Begin()
				require.NoError(t, db.Error)
				t.Cleanup(func() { assert.NoError(t, db.Rollback().Error) })
				require.NoError(t, db.Exec("CREATE SCHEMA ?", clause.Table{Name: name}).Error)
				require.NoError(t, db.Exec("SET LOCAL search_path TO ?", clause.Table{Name: name}).Error)
			} else {
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(&AuditLog{})) })
			}
			previousLogDB, previousType := LOG_DB, common.LogDatabaseType()
			LOG_DB = db
			common.SetLogDatabaseType(common.DatabaseType(dialect))
			t.Cleanup(func() {
				LOG_DB = previousLogDB
				common.SetLogDatabaseType(previousType)
			})
			require.NoError(t, db.AutoMigrate(&AuditLog{}))

			entries := []AuditLog{
				{EventId: "first-registration", UserId: 101, CreatedAt: 100, Action: "register", Success: true, Ip: "192.0.2.1"},
				{EventId: "same-second-registration", UserId: 101, CreatedAt: 100, Action: "register", Success: true, Ip: "192.0.2.2"},
				{EventId: "failed-registration", UserId: 101, CreatedAt: 99, Action: "register", Ip: "192.0.2.3"},
				{EventId: "login-at-start", UserId: 101, CreatedAt: 100, Action: "login", Success: true},
				{EventId: "create-after-registration", UserId: 101, CreatedAt: 105, Action: "token.create", Success: true},
				{EventId: "view-at-end", UserId: 101, CreatedAt: 110, Action: "token.key_view_batch", Success: true},
				{EventId: "z-login-first-id", UserId: 101, CreatedAt: 160, Action: "login", Success: true, Ip: "192.0.2.4"},
				{EventId: "a-login-last-id", UserId: 101, CreatedAt: 160, Action: "login", Success: true, Ip: "2001:db8::1"},
				{EventId: "failed-last-login", UserId: 101, CreatedAt: 170, Action: "login", Ip: "192.0.2.5"},
				{EventId: "mapped-login", UserId: 101, CreatedAt: 140, Action: "login", Success: true, Ip: "::ffff:192.0.2.6"},
				{EventId: "older-login-higher-id", UserId: 101, CreatedAt: 130, Action: "login", Success: true, Ip: "192.0.2.6"},
				{EventId: "historical-login", UserId: 102, CreatedAt: 200, Action: "login", Success: true, Ip: "192.0.2.10"},
				{EventId: "historical-create", UserId: 102, CreatedAt: 201, Action: "token.create", Success: true},
				{EventId: "historical-view", UserId: 102, CreatedAt: 202, Action: "token.key_view_batch", Success: true},
				{EventId: "window-registration", UserId: 103, CreatedAt: 300, Action: "register", Success: true, Ip: "192.0.2.20"},
				{EventId: "window-login", UserId: 103, CreatedAt: 301, Action: "login", Success: true, Ip: "192.0.2.21"},
				{EventId: "window-create", UserId: 103, CreatedAt: 302, Action: "token.create", Success: true},
				{EventId: "duplicate-create", UserId: 103, CreatedAt: 303, Action: "token.create", Success: true},
				{EventId: "early-view", UserId: 103, CreatedAt: 299, Action: "token.key_view_batch", Success: true},
				{EventId: "late-view", UserId: 103, CreatedAt: 311, Action: "token.key_view_batch", Success: true},
				{EventId: "failed-view", UserId: 103, CreatedAt: 309, Action: "token.key_view_batch"},
				{EventId: "visible-registration", UserId: 104, CreatedAt: 420, Action: "register", Success: true, Ip: "192.0.2.30"},
				{EventId: "visible-login", UserId: 104, CreatedAt: 421, Action: "login", Success: true, Ip: "192.0.2.31"},
				{EventId: "visible-create", UserId: 104, CreatedAt: 422, Action: "token.create", Success: true},
				{EventId: "private-first-registration", UserId: 104, CreatedAt: 419, Action: "register", Success: true, Ip: "192.0.2.32", ActorRole: common.RoleRootUser},
				{EventId: "private-last-login", UserId: 104, CreatedAt: 425, Action: "login", Success: true, Ip: "192.0.2.33", ActorRole: common.RoleRootUser},
				{EventId: "private-view", UserId: 104, CreatedAt: 426, Action: "token.key_view_batch", Success: true, ActorRole: common.RoleRootUser},
				{EventId: "other-user", UserId: 106, CreatedAt: 100, Action: "register", Success: true, Ip: "192.0.2.50"},
			}
			for i := range entries {
				if entries[i].ActorRole == 0 {
					entries[i].ActorRole = common.RoleCommonUser
				}
			}
			require.NoError(t, db.Create(&entries).Error)

			users := []*User{
				{Id: 104, CreatedAt: 420},
				{Id: 103, CreatedAt: 300},
				{Id: 101, CreatedAt: 100},
				{Id: 102, CreatedAt: 200},
				{Id: 105, CreatedAt: 210},
				{Id: 101, CreatedAt: 100},
				nil,
			}
			admin, err := GetUserRegistrationActivity(users, common.RoleAdminUser)
			require.NoError(t, err)
			assert.Equal(t, map[int]UserRegistrationActivity{
				101: {RegistrationIP: "192.0.2.1", LastLoginIP: "2001:db8::1", RapidTokenSetup: true},
				102: {LastLoginIP: "192.0.2.10", RapidTokenSetup: true},
				103: {RegistrationIP: "192.0.2.20", LastLoginIP: "192.0.2.21"},
				104: {RegistrationIP: "192.0.2.30", LastLoginIP: "192.0.2.31"},
			}, admin)

			root, err := GetUserRegistrationActivity(users[:1], common.RoleRootUser)
			require.NoError(t, err)
			assert.Equal(t, map[int]UserRegistrationActivity{
				104: {RegistrationIP: "192.0.2.32", LastLoginIP: "192.0.2.33", RapidTokenSetup: true},
			}, root)

			// Match successful history, including addresses that are no longer
			// the latest, without revealing denied attempts or root-only events.
			manual, err := parseIPBlacklist("192.0.2.1,192.0.2.5,192.0.2.6,192.0.2.33")
			require.NoError(t, err)
			previousManual := manualIPBlacklist
			manualIPBlacklist = manual
			previousAuto := loginIPs.blocked.Swap(&map[string]LoginIPBlock{"2001:db8::1": {IP: "2001:db8::1"}})
			t.Cleanup(func() {
				manualIPBlacklist = previousManual
				loginIPs.blocked.Store(previousAuto)
			})
			linked, err := GetUserRegistrationActivity(users, common.RoleAdminUser)
			require.NoError(t, err)
			assert.True(t, linked[101].RegistrationIPBlocked)
			assert.True(t, linked[101].LastLoginIPBlocked)
			assert.Equal(t, []BlockedLoginIP{
				{IP: "2001:db8::1", LastLoginAt: 160},
				{IP: "192.0.2.6", LastLoginAt: 140},
			}, linked[101].BlockedLoginIPs)
			assert.Equal(t, admin[104], linked[104])
			assert.Equal(t, admin[102], linked[102])
			loginIPs.blocked.Store(nil)
			afterRelease, err := GetUserRegistrationActivity(users, common.RoleAdminUser)
			require.NoError(t, err)
			assert.False(t, afterRelease[101].LastLoginIPBlocked)
			assert.Equal(t, []BlockedLoginIP{{IP: "192.0.2.6", LastLoginAt: 140}}, afterRelease[101].BlockedLoginIPs)
			assert.True(t, afterRelease[101].RegistrationIPBlocked)
		})
	}
}

func TestUserRegistrationActivityUnavailableLogDatabase(t *testing.T) {
	previousLogDB := LOG_DB
	LOG_DB = nil
	t.Cleanup(func() { LOG_DB = previousLogDB })
	activity, err := GetUserRegistrationActivity([]*User{{Id: 101}}, common.RoleRootUser)
	require.NoError(t, err)
	assert.Empty(t, activity)
}
