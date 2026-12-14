package model

import (
	"fmt"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestParseQuotaOptionValueSupportsDecimalDisplayAmounts(t *testing.T) {
	originalQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = originalQuotaPerUnit
	})

	tests := []struct {
		name  string
		value string
		want  int
	}{
		{name: "decimal half unit", value: "0.5", want: 250000},
		{name: "decimal tenth unit", value: "0.1", want: 50000},
		{name: "integer remains raw quota", value: "500000", want: 500000},
		{name: "empty value", value: "", want: 0},
		{name: "invalid decimal", value: "0.5x", want: 0},
		{name: "negative integer", value: "-1", want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, parseQuotaOptionValue(tt.value))
		})
	}
}

func TestSetQuotaOptionValueNormalizesOptionMap(t *testing.T) {
	originalQuotaPerUnit := common.QuotaPerUnit
	originalOptionMap := common.OptionMap
	common.QuotaPerUnit = 500000
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		common.QuotaPerUnit = originalQuotaPerUnit
		common.OptionMap = originalOptionMap
	})

	var quota int
	setQuotaOptionValue("QuotaForNewUser", "0.5", &quota)

	require.Equal(t, 250000, quota)
	require.Equal(t, "250000", common.OptionMap["QuotaForNewUser"])
}

func TestLoginIPPolicyHistoricalCountsAndConcurrentAdmissions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB, previousLog, options := DB, LOG_DB, common.OptionMap
	DB, LOG_DB, common.OptionMap = db, db, map[string]string{}
	t.Cleanup(func() {
		StopLoginIPGuard()
		DB, LOG_DB, common.OptionMap = previousDB, previousLog, options
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&LoginIPBlock{}, &AuditLog{}, &SystemTask{}, &Option{}))
	const ip = "192.0.2.64"
	now := common.GetTimestamp()
	for i := range 7 {
		entry := AuditLog{Ip: ip, Action: "login", Success: i != 6, UserId: i + 1, EventId: fmt.Sprint(i), CreatedAt: now - 7200}
		if i == 5 {
			entry.Ip = "::ffff:" + ip
		}
		require.NoError(t, db.Create(&entry).Error)
	}
	require.NoError(t, UpdateOption(LoginIPWindowHoursKey, "1"))
	require.NoError(t, InitLoginIPGuard())
	require.False(t, IPBlocked(ip))
	require.Error(t, UpdateOption(LoginIPWindowHoursKey, "721"))
	require.Error(t, UpdateOption(LoginIPUserLimitKey, "-1"))
	require.Error(t, UpdateOption(LoginIPAutoBlocksKey, "[]"))
	require.NoError(t, UpdateOption(LoginIPWindowHoursKey, "720"))
	require.True(t, IPBlocked(ip))
	require.Len(t, AutomaticIPBlocks(), 1)
	require.Equal(t, 6, AutomaticIPBlocks()[0].Users)
	require.NoError(t, UpdateOption(LoginIPUserLimitKey, "0"))
	require.True(t, IPBlocked(ip))
	require.NoError(t, UnblockLoginIP(ip))
	require.NoError(t, UpdateOption(LoginIPUserLimitKey, "2"))
	require.False(t, IPBlocked(ip))
	require.NotNil(t, AutomaticIPBlocks())
	require.Empty(t, AutomaticIPBlocks())

	// Concurrent successful authentications must not let more than two
	// distinct accounts receive access before the block takes effect.
	var wg sync.WaitGroup
	admitted := make(chan int, 12)
	errs := make(chan error, 12)
	for i := range 12 {
		wg.Go(func() {
			denied, err := AdmitLoginIP(ip, i+1)
			if err != nil {
				errs <- err
			} else if !denied {
				admitted <- i + 1
			}
		})
	}
	wg.Wait()
	require.Empty(t, errs)
	require.Len(t, admitted, 2)
	require.True(t, IPBlocked("::ffff:"+ip))
	require.Len(t, AutomaticIPBlocks(), 1)
	require.Equal(t, 3, AutomaticIPBlocks()[0].Users)
	require.NoError(t, InitLoginIPGuard())
	require.True(t, IPBlocked(ip))
}
