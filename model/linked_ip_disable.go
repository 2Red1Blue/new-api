package model

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const DisableUsersOnIPBlockKey = "DisableUsersOnIPBlockEnabled"

// LinkedIPDisable records the reason and the auth version in the same
// transaction as the status change. Cleanup can resume after a crash.
type LinkedIPDisable struct {
	UserID      int    `gorm:"primaryKey;autoIncrement:false"`
	AuthVersion int64  `gorm:"primaryKey;autoIncrement:false"`
	TaskID      string `gorm:"type:varchar(64);index"`
	IP          string `gorm:"type:varchar(45)"`
	LastLoginAt int64
	DisabledAt  int64
	Finalized   bool `gorm:"not null;default:false;index"`
}

type LinkedDisableResult struct {
	Matched         int   `json:"matched"`
	Recharged       int   `json:"recharged"`
	Disabled        int   `json:"disabled"`
	RevokedSessions int64 `json:"revoked_sessions"`
}

// The task runner owns the cross-node lease. A change during a run leaves
// another pass due, and startup reconciles any interrupted pass.
var linkedIPRevision, linkedIPApplied atomic.Uint64

func linkedDisableEnabled() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[DisableUsersOnIPBlockKey] == "true"
}

func LinkedIPDisableDue() bool {
	return linkedDisableEnabled() && linkedIPRevision.Load() != linkedIPApplied.Load()
}

func RunLinkedIPDisable(ctx context.Context, taskID string) (LinkedDisableResult, error) {
	return runLinkedIPPass(ctx, taskID, currentIPBlocks(), linkedIPRevision.Load(), nil)
}

// A preview collects eligible IDs without taking write locks. A confirmed
// manual run is restricted to the previewed IDs and checks payment again.
func runLinkedIPPass(ctx context.Context, taskID string, blocks ipBlockSnapshot, revision uint64, plan *linkedIPPlan) (LinkedDisableResult, error) {
	var result LinkedDisableResult
	preview := plan != nil && !plan.apply
	if !linkedDisableEnabled() {
		return result, nil
	}
	if !preview {
		if err := finishLinkedDisables(ctx, &result); err != nil {
			return result, err
		}
	}
	if len(blocks.manual) == 0 && len(blocks.automatic) == 0 {
		if !preview {
			linkedIPApplied.Store(revision)
		}
		return result, nil
	}
	const size = 100
	lastID := 0
	for linkedDisableEnabled() && linkedIPRevision.Load() == revision {
		var page []int
		if err := DB.WithContext(ctx).Model(&User{}).
			Where("id > ? AND role = ? AND status = ?", lastID, common.RoleCommonUser, common.UserStatusEnabled).
			Order("id").Limit(size).Pluck("id", &page).Error; err != nil {
			return result, err
		}
		if len(page) == 0 {
			if !preview {
				linkedIPApplied.Store(revision)
			}
			break
		}
		lastID = page[len(page)-1]
		links := make(map[int]UserRegistrationActivity)
		if err := appendBlockedLoginIPs(LOG_DB.WithContext(ctx), page, common.RoleRootUser, blocks, links); err != nil {
			return result, err
		}
		if len(links) == 0 {
			continue
		}
		var batch LinkedDisableResult
		err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var users []User
			query := tx
			if !preview {
				query = lockForUpdate(tx)
			}
			if err := query.Select("id", "created_at", "manual_credit_received").
				Where("id IN ? AND role = ? AND status = ?", page, common.RoleCommonUser, common.UserStatusEnabled).
				Order("id").Find(&users).Error; err != nil {
				return err
			}
			var prior []struct {
				UserID      int
				LastDisable int64
			}
			if err := tx.Model(&LinkedIPDisable{}).Select("user_id, MAX(disabled_at) AS last_disable").
				Where("user_id IN ?", page).Group("user_id").Scan(&prior).Error; err != nil {
				return err
			}
			previous := make(map[int]int64, len(prior))
			for _, row := range prior {
				previous[row.UserID] = row.LastDisable
			}
			eligible := users[:0]
			for _, u := range users {
				history := links[u.Id].BlockedLoginIPs
				// Respect an administrator who restored the account unless a
				// more recent successful login establishes a new association.
				if len(history) > 0 && history[0].LastLoginAt > previous[u.Id] && history[0].LastLoginAt >= u.CreatedAt {
					eligible = append(eligible, u)
				}
			}
			if len(eligible) == 0 {
				return nil
			}
			paid, err := RechargedLinkedUserIDs(tx, eligible)
			if err != nil {
				return err
			}
			batch.Matched = len(eligible)
			for _, user := range eligible {
				if paid[user.Id] {
					batch.Recharged++
					continue
				}
				match := links[user.Id].BlockedLoginIPs[0]
				if preview {
					plan.targets[user.Id] = match.IP
					batch.Disabled++
					continue
				}
				if plan != nil && plan.targets[user.Id] != match.IP {
					continue
				}
				if !linkedDisableEnabled() || !IPBlocked(match.IP) {
					continue
				}
				version, err := IncrementUserAuthVersionWithTx(tx, user.Id)
				if err != nil {
					return err
				}
				changed := tx.Model(&User{}).Where("id = ? AND role = ? AND status = ? AND auth_version = ?", user.Id, common.RoleCommonUser, common.UserStatusEnabled, version).
					Update("status", common.UserStatusDisabled)
				if changed.Error != nil {
					return changed.Error
				}
				if changed.RowsAffected != 1 {
					return ErrUserAuthVersionConflict
				}
				entry := LinkedIPDisable{UserID: user.Id, AuthVersion: version, TaskID: taskID, IP: match.IP, LastLoginAt: match.LastLoginAt, DisabledAt: common.GetTimestamp()}
				if err := tx.Create(&entry).Error; err != nil {
					return err
				}
				batch.Disabled++
			}
			return nil
		})
		if err != nil {
			return result, err
		}
		result.Matched += batch.Matched
		result.Recharged += batch.Recharged
		result.Disabled += batch.Disabled
		if preview {
			continue
		}
		if err := finishLinkedDisables(ctx, &result); err != nil {
			return result, err
		}
	}
	if plan != nil && (revision != linkedIPRevision.Load() || !linkedDisableEnabled()) {
		return result, ErrIPScanChanged
	}
	return result, nil
}

func finishLinkedDisables(ctx context.Context, result *LinkedDisableResult) error {
	for {
		var pending []LinkedIPDisable
		if err := DB.WithContext(ctx).Where("finalized = ?", false).Order("user_id").Limit(100).Find(&pending).Error; err != nil {
			return err
		}
		if len(pending) == 0 {
			return nil
		}
		for _, entry := range pending {
			if err := ctx.Err(); err != nil {
				return err
			}
			var user User
			if err := DB.WithContext(ctx).Unscoped().Select("id", "status", "auth_version", "deleted_at").First(&user, entry.UserID).Error; err != nil {
				return err
			}
			if !user.DeletedAt.Valid && user.Status == common.UserStatusDisabled && user.AuthVersion == entry.AuthVersion {
				if err := PublishUserAuthCache(user.Id); err != nil {
					return fmt.Errorf("publish disabled user %d: %w", user.Id, err)
				}
				revoked, err := RevokeAllUserSessions(user.Id, "blocked_ip_no_recharge")
				if err != nil {
					return err
				}
				result.RevokedSessions += revoked
				if err := InvalidateUserTokensCache(user.Id); err != nil {
					return err
				}
			}
			if err := DB.WithContext(ctx).Model(&entry).Update("finalized", true).Error; err != nil {
				return err
			}
		}
	}
}
