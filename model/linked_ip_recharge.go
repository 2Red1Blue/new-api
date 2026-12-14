package model

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

// RechargedLinkedUserIDs finds candidates whose payment or recharge history
// protects them from automatic disabling. Read failures leave the decision to
// the caller, which must abort rather than assume these users have never paid.
func RechargedLinkedUserIDs(tx *gorm.DB, users []User) (map[int]bool, error) {
	protected := make(map[int]bool)
	if len(users) == 0 {
		return protected, nil
	}
	if tx == nil || LOG_DB == nil {
		return nil, errors.New("recharge history databases unavailable")
	}
	logDB := LOG_DB
	if LOG_DB == DB {
		logDB = tx
	} else {
		logDB = logDB.WithContext(tx.Statement.Context)
	}
	ids := make([]int, 0, len(users))
	createdAt := make(map[int]int64, len(users))
	for _, user := range users {
		if user.ManualCreditReceived {
			protected[user.Id] = true
			continue
		}
		ids = append(ids, user.Id)
		createdAt[user.Id] = user.CreatedAt
	}

	if len(ids) == 0 {
		return protected, nil
	}
	const paymentTime = "COALESCE(NULLIF(complete_time, 0), create_time, 0)"
	const externalPayment = "COALESCE(payment_method, '') <> ? AND COALESCE(payment_provider, '') <> ?"
	for _, source := range []struct {
		query *gorm.DB
		owner string
		time  string
	}{
		{tx.Model(&TopUp{}).Where("status = ? AND (amount > 0 OR money > 0)", common.TopUpStatusSuccess).
			Where(externalPayment, PaymentMethodBalance, PaymentProviderBalance), "user_id", paymentTime},
		{tx.Model(&Redemption{}).Unscoped().Where("(status = ? OR redeemed_time > 0) AND quota > 0", common.RedemptionCodeStatusUsed), "used_user_id", "COALESCE(redeemed_time, 0)"},
		{tx.Model(&SubscriptionOrder{}).Where("status = ? AND money > 0", common.TopUpStatusSuccess).
			Where(externalPayment, PaymentMethodBalance, PaymentProviderBalance), "user_id", paymentTime},
	} {
		var rows []struct {
			UserID int
			Latest int64
			Oldest int64
		}
		// Aggregate in the database. A legacy success without a timestamp
		// still protects the user because its date cannot be established.
		if err := source.query.Where(source.owner+" IN ?", ids).
			Select(source.owner + " AS user_id, MAX(" + source.time + ") AS latest, MIN(" + source.time + ") AS oldest").
			Group(source.owner).Scan(&rows).Error; err != nil {
			return nil, fmt.Errorf("read payment or redemption history: %w", err)
		}
		for _, row := range rows {
			if row.Latest >= createdAt[row.UserID] || row.Oldest <= 0 {
				protected[row.UserID] = true
			}
		}
	}

	ids = slices.DeleteFunc(ids, func(id int) bool { return protected[id] })
	if len(ids) == 0 {
		return protected, nil
	}
	var logs []Log
	if err := logDB.Model(&Log{}).Select("user_id", "created_at", "type", "content", "other").
		Where("user_id IN ? AND type IN ?", ids, []int{LogTypeTopup, LogTypeManage}).Find(&logs).Error; err != nil {
		return nil, fmt.Errorf("read recharge logs: %w", err)
	}
	for _, log := range logs {
		if !protected[log.UserId] && (log.CreatedAt <= 0 || log.CreatedAt >= createdAt[log.UserId]) && linkedRechargeLog(log) {
			protected[log.UserId] = true
		}
	}

	// The audit owner is the operator. The candidate user is in structured
	// parameters, so match the target across all operators on the log store.
	idStrings := make([]string, 0, len(ids))
	for _, id := range ids {
		if !protected[id] {
			idStrings = append(idStrings, strconv.Itoa(id))
		}
	}
	if len(idStrings) == 0 {
		return protected, nil
	}
	dialect := logDB.Dialector.Name()
	auditOther, targetSQL := "other AS audit_other", ""
	switch dialect {
	case "sqlite":
		targetSQL = "CASE WHEN json_valid(other) THEN CAST(json_extract(other, '$.op.params.target_user_id') AS TEXT) END"
	case "mysql":
		targetSQL = "JSON_UNQUOTE(JSON_EXTRACT(other, '$.op.params.target_user_id'))"
	case "postgres":
		targetSQL = "(other -> 'op' -> 'params' ->> 'target_user_id')"
	case "clickhouse":
		auditOther = "toJSONString(other) AS audit_other"
		targetSQL = `replaceAll(JSONExtractRaw(toJSONString(other), 'op', 'params', 'target_user_id'), '"', '')`
	default:
		return nil, fmt.Errorf("unsupported recharge audit database %q", dialect)
	}
	var audits []struct {
		CreatedAt  int64
		Action     string
		AuditOther string
	}
	if err := logDB.Model(&AuditLog{}).Select("created_at", "action", auditOther).
		Where("success = ? AND action IN ?", true, []string{"user.quota_add", "user.quota_override"}).
		Where(targetSQL+" IN ?", idStrings).Scan(&audits).Error; err != nil {
		return nil, fmt.Errorf("read administrator recharge audits: %w", err)
	}
	for _, audit := range audits {
		params := gjson.Get(audit.AuditOther, "op.params")
		id, err := strconv.Atoi(params.Get("target_user_id").String())
		if err != nil {
			continue
		}
		if start, ok := createdAt[id]; ok && (audit.CreatedAt <= 0 || audit.CreatedAt >= start) && linkedQuotaIncrease(audit.Action, params) {
			protected[id] = true
		}
	}
	return protected, nil
}

func linkedQuotaIncrease(action string, params gjson.Result) bool {
	if action == "user.quota_subtract" {
		return false
	}
	before, beforeErr := strconv.ParseInt(params.Get("from").String(), 10, 64)
	after, afterErr := strconv.ParseInt(params.Get("to").String(), 10, 64)
	if beforeErr == nil && afterErr == nil {
		return after > before
	}
	if action == "user.quota_add" {
		if requested, err := strconv.ParseInt(params.Get("requested_quota").String(), 10, 64); err == nil {
			return requested > 0
		}
	}
	return true
}

var linkedHistoricQuotaNumber = regexp.MustCompile(`[-+]?[0-9]+(?:\.[0-9]+)?`)

func linkedRechargeLog(log Log) bool {
	operation := gjson.Get(log.Other, "op")
	switch operation.Get("action").String() {
	case "user.quota_add", "user.quota_subtract", "user.quota_override":
		return linkedQuotaIncrease(operation.Get("action").String(), operation.Get("params"))
	}
	content := strings.TrimSpace(log.Content)
	if strings.HasPrefix(content, "管理员增加用户额度 ") || strings.HasPrefix(content, "Increased user quota by ") {
		return true
	}
	for _, legacy := range []struct{ start, separator string }{
		{"Overrode user quota from ", " to "},
		{"管理员覆盖用户额度从 ", " 为 "},
		{"管理员将用户额度从 ", "修改为 "},
	} {
		if amounts, ok := strings.CutPrefix(content, legacy.start); ok {
			before, after, ok := strings.Cut(amounts, legacy.separator)
			if ok {
				from, fromErr := decimal.NewFromString(linkedHistoricQuotaNumber.FindString(before))
				to, toErr := decimal.NewFromString(linkedHistoricQuotaNumber.FindString(after))
				if fromErr == nil && toErr == nil {
					return to.GreaterThan(from)
				}
			}
			return true
		}
	}
	if log.Type != LogTypeTopup {
		return false
	}
	const subscriptionPaidLog = "Subscription purchased, plan: {{plan}}, payment amount: {{amount}}, payment method: {{method}}"
	part := gjson.Get(log.Other, "content_parts.0")
	if part.Get("key").String() == subscriptionPaidLog {
		if part.Get("params.method").String() == PaymentMethodBalance {
			return false
		}
		if amount, err := decimal.NewFromString(part.Get("params.amount").String()); err == nil {
			return amount.IsPositive()
		}
	}
	for _, excluded := range []string{
		"Decreased user quota by ", "管理员减少用户额度 ",
		"Subscription purchased with balance,", "使用余额购买订阅成功，",
		"New user sign-up bonus ", "Invitation code bonus ", "Bonus for inviting a user ",
		"新用户注册赠送 ", "使用邀请码赠送 ", "邀请用户赠送 ",
		"Online top-up failed", "Top-up failed", "充值失败", "在线充值失败",
	} {
		if strings.HasPrefix(content, excluded) {
			return false
		}
	}
	// An unrecognized legacy top-up record is ambiguous evidence. Protect
	// its owner rather than disabling an account that may have paid.
	return true
}
