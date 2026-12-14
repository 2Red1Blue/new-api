package model

import (
	"context"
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

func TestRechargedLinkedUserIDs(t *testing.T) {
	for _, mode := range []string{"sqlite", "sqlite_separate_log", "mysql", "postgres"} {
		t.Run(mode, func(t *testing.T) {
			var driver gorm.Dialector
			versionQuery := "SELECT version()"
			switch mode {
			case "sqlite", "sqlite_separate_log":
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
			prefix := fmt.Sprintf("linkpay_%d", time.Now().UnixNano())
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: prefix + "_"}})
			require.NoError(t, err)
			conn, err := db.DB()
			require.NoError(t, err)
			conn.SetMaxOpenConns(1)
			t.Cleanup(func() { assert.NoError(t, conn.Close()) })
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)
			if mode == "postgres" {
				db = db.Begin()
				require.NoError(t, db.Error)
				t.Cleanup(func() { assert.NoError(t, db.Rollback().Error) })
				require.NoError(t, db.Exec("CREATE SCHEMA ?", clause.Table{Name: prefix}).Error)
				require.NoError(t, db.Exec("SET LOCAL search_path TO ?", clause.Table{Name: prefix}).Error)
			} else if mode == "mysql" {
				t.Cleanup(func() {
					assert.NoError(t, db.Migrator().DropTable(&TopUp{}, &Redemption{}, &SubscriptionOrder{}, &Log{}, &AuditLog{}))
				})
			}
			logDB := db
			if mode == "sqlite_separate_log" {
				logDB, err = gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
				require.NoError(t, err)
				logConn, err := logDB.DB()
				require.NoError(t, err)
				logConn.SetMaxOpenConns(1)
				t.Cleanup(func() { assert.NoError(t, logConn.Close()) })
			}
			previousDB, previousLogDB := DB, LOG_DB
			DB, LOG_DB = db, logDB
			t.Cleanup(func() { DB, LOG_DB = previousDB, previousLogDB })
			require.NoError(t, db.AutoMigrate(&TopUp{}, &Redemption{}, &SubscriptionOrder{}))
			require.NoError(t, logDB.AutoMigrate(&Log{}, &AuditLog{}))

			require.NoError(t, db.Create(&[]TopUp{
				{UserId: 1, TradeNo: "settled", Status: common.TopUpStatusSuccess, Amount: 1, CompleteTime: 100},
				{UserId: 2, TradeNo: "pending", Status: common.TopUpStatusPending, Amount: 1, CreateTime: 101},
				{UserId: 3, TradeNo: "before-registration", Status: common.TopUpStatusSuccess, Amount: 1, CompleteTime: 99},
				{UserId: 16, TradeNo: "legacy-time-unknown", Status: common.TopUpStatusSuccess, Amount: 1},
				{UserId: 99, TradeNo: "not-a-candidate", Status: common.TopUpStatusSuccess, Amount: 1, CompleteTime: 100},
			}).Error)
			redemptions := []Redemption{
				{Key: "used-code", UsedUserId: 4, Quota: 1, RedeemedTime: 101, Status: common.RedemptionCodeStatusUsed},
				{Key: "unused-code", UsedUserId: 5, Quota: 1, Status: common.RedemptionCodeStatusEnabled},
				{Key: "used-then-disabled", UsedUserId: 17, Quota: 1, RedeemedTime: 101, Status: common.RedemptionCodeStatusDisabled},
			}
			require.NoError(t, db.Create(&redemptions).Error)
			require.NoError(t, db.Delete(&redemptions[0]).Error)
			require.NoError(t, db.Create(&[]SubscriptionOrder{
				{UserId: 6, TradeNo: "paid-subscription", Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderStripe, Money: 1, CompleteTime: 101},
				{UserId: 7, TradeNo: "balance-subscription", Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderBalance, Money: 1, CompleteTime: 101},
				{UserId: 15, TradeNo: "free-subscription", Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderStripe, CompleteTime: 101},
			}).Error)
			require.NoError(t, logDB.Create(&[]Log{
				{UserId: 7, Type: LogTypeTopup, CreatedAt: 101, Content: "使用余额购买订阅成功，套餐: monthly，支付金额: 1.00，扣除额度: 50"},
				{UserId: 7, Type: LogTypeTopup, CreatedAt: 101, Content: "Subscription purchased with balance, plan: monthly, payment amount: 1.00, quota deducted: 50"},
				{UserId: 8, Type: LogTypeTopup, CreatedAt: 101, Other: `{"op":{"action":"user.quota_add","params":{"from":1,"to":2}}}`},
				{UserId: 9, Type: LogTypeTopup, CreatedAt: 101, Other: `{"op":{"action":"user.quota_override","params":{"from":2,"to":1}}}`},
				{UserId: 9, Type: LogTypeTopup, CreatedAt: 101, Other: `{"op":{"action":"user.quota_subtract","params":{"requested_quota":1}}}`},
				{UserId: 9, Type: LogTypeManage, CreatedAt: 101, Content: "管理员覆盖用户额度从 ¥2.000000 quota 为 ¥1.000000 quota"},
				{UserId: 10, Type: LogTypeTopup, CreatedAt: 101, Content: "unrecognized legacy payment evidence"},
				{UserId: 11, Type: LogTypeSystem, CreatedAt: 101, Content: "New user sign-up bonus 100"},
				{UserId: 11, Type: LogTypeConsume, CreatedAt: 101, Content: "usage"},
				{UserId: 12, Type: LogTypeManage, CreatedAt: 101, Content: "管理员增加用户额度 100 额度"},
				{UserId: 15, Type: LogTypeTopup, CreatedAt: 101, Other: `{"content_parts":[{"key":"Subscription purchased, plan: {{plan}}, payment amount: {{amount}}, payment method: {{method}}","params":{"amount":"0.00","method":"stripe"}}]}`},
			}).Error)
			require.NoError(t, logDB.Create(&[]AuditLog{
				{EventId: "quota-up", UserId: 14, Action: "user.quota_override", Success: true, CreatedAt: 101,
					Other: AuditOther{Op: &AuditOperation{Params: AuditFields{"target_user_id": "13", "from": 2, "to": 3}}}},
				{EventId: "quota-failure", UserId: 90, Action: "user.quota_add", Success: false, CreatedAt: 101,
					Other: AuditOther{Op: &AuditOperation{Params: AuditFields{"target_user_id": 14, "from": 1, "to": 2}}}},
			}).Error)
			candidates := make([]User, 17)
			for i := range candidates {
				candidates[i] = User{Id: i + 1, CreatedAt: 100}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			require.NoError(t, db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				paid, err := RechargedLinkedUserIDs(tx, candidates)
				require.NoError(t, err)
				assert.Equal(t, map[int]bool{1: true, 4: true, 6: true, 8: true, 10: true, 12: true, 13: true, 16: true, 17: true}, paid)
				return nil
			}))
			if mode == "sqlite_separate_log" {
				require.NoError(t, logDB.Migrator().DropTable(&AuditLog{}))
				paid, err := RechargedLinkedUserIDs(db, candidates)
				require.Error(t, err)
				assert.Nil(t, paid)
			}
		})
	}
}
