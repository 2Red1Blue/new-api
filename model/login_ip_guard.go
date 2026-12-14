package model

import (
	"cmp"
	"context"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/clause"
)

const (
	LoginIPUserLimitKey   = "LoginIPUserLimit"
	LoginIPWindowHoursKey = "LoginIPWindowHours"
	LoginIPAutoBlocksKey  = "LoginIPAutoBlocks"
	LoginIPUnblockKey     = "LoginIPUnblock"
	defaultLoginIPLimit   = 5
	defaultLoginIPHours   = 720
)

// A released row keeps a cutoff so restarting or widening the window cannot
// immediately resurrect a block from the same historical logins.
type LoginIPBlock struct {
	IP           string `json:"ip" gorm:"column:ip;type:varchar(45);primaryKey"`
	Users        int    `json:"users"`
	BlockedAt    int64  `json:"blocked_at" gorm:"type:bigint"`
	ResetAt      int64  `json:"-" gorm:"type:bigint"`
	ResetAuditID int64  `json:"-" gorm:"type:bigint"`
}

type loginIPPolicy struct {
	limit  int
	window int64
}

func validateLoginIPSetting(key, raw string) error {
	n, err := strconv.Atoi(raw)
	if key == LoginIPUserLimitKey && (err != nil || n < 0 || n > 1000000) {
		return common.NewMessage("The login IP user limit must be an integer from 0 to 1000000.")
	}
	if key == LoginIPWindowHoursKey && (err != nil || n < 1 || n > 720) {
		return common.NewMessage("The login IP window must be an integer from 1 to 720 hours.")
	}
	return nil
}

func currentLoginIPPolicy() loginIPPolicy {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	limit, hours := defaultLoginIPLimit, defaultLoginIPHours
	if raw, ok := common.OptionMap[LoginIPUserLimitKey]; ok && validateLoginIPSetting(LoginIPUserLimitKey, raw) == nil {
		limit, _ = strconv.Atoi(raw)
	}
	if raw, ok := common.OptionMap[LoginIPWindowHoursKey]; ok && validateLoginIPSetting(LoginIPWindowHoursKey, raw) == nil {
		hours, _ = strconv.Atoi(raw)
	}
	return loginIPPolicy{limit: limit, window: int64(hours) * 3600}
}

// Only authenticated logins enter the counter. Ordinary requests read an
// immutable block snapshot without waiting for database or audit queries.
var loginIPs struct {
	sync.Mutex
	policy    loginIPPolicy
	recent    map[string]map[int]int64
	lastSweep int64
	blocked   atomic.Pointer[map[string]LoginIPBlock]
}

func autoIPBlocked(ip string) bool {
	blocks := loginIPs.blocked.Load()
	if blocks == nil {
		return false
	}
	_, blocked := (*blocks)[ip]
	return blocked
}

func AutomaticIPBlocks() []LoginIPBlock {
	blocks := loginIPs.blocked.Load()
	if blocks == nil || len(*blocks) == 0 {
		return []LoginIPBlock{}
	}
	return slices.SortedFunc(maps.Values(*blocks), func(a, b LoginIPBlock) int {
		return cmp.Or(cmp.Compare(b.BlockedAt, a.BlockedAt), cmp.Compare(a.IP, b.IP))
	})
}

func InitLoginIPGuard() error {
	loginIPs.Lock()
	defer loginIPs.Unlock()
	return loadLoginIPs(currentLoginIPPolicy(), common.GetTimestamp())
}

func StopLoginIPGuard() {
	loginIPs.Lock()
	defer loginIPs.Unlock()
	loginIPs.recent = nil
	loginIPs.blocked.Store(nil)
}

func reloadLoginIPPolicy() error {
	loginIPs.Lock()
	defer loginIPs.Unlock()
	policy := currentLoginIPPolicy()
	if loginIPs.recent == nil || loginIPs.policy == policy {
		return nil
	}
	return loadLoginIPs(policy, common.GetTimestamp())
}

type loginIPScan struct {
	blocks map[string]LoginIPBlock
	recent map[string]map[int]int64
	added  []LoginIPBlock
}

// Scan without writing so the interactive preview observes the same time
// window, reset cutoffs and distinct-user rules as the live guard.
func scanLoginIPs(ctx context.Context, policy loginIPPolicy, now int64) (*loginIPScan, error) {
	var saved []LoginIPBlock
	if err := DB.WithContext(ctx).Find(&saved).Error; err != nil {
		return nil, err
	}
	blocks := make(map[string]LoginIPBlock)
	reset := make(map[string]LoginIPBlock)
	for _, b := range saved {
		if b.BlockedAt > 0 {
			blocks[b.IP] = b
		} else {
			reset[b.IP] = b
		}
	}
	recent := make(map[string]map[int]int64)
	if policy.limit > 0 {
		var rows []struct {
			IP        string
			UserID    int
			LastLogin int64
			LastID    int64
		}
		err := LOG_DB.WithContext(ctx).Model(&AuditLog{}).
			Select("ip, user_id, MAX(created_at) AS last_login, MAX(id) AS last_id").
			Where("action = ? AND success = ? AND user_id > 0 AND created_at > ? AND created_at <= ?", "login", true, now-policy.window, now).
			Group("ip, user_id").Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			addr, err := netip.ParseAddr(row.IP)
			if err != nil {
				continue
			}
			ip := addr.WithZone("").Unmap().String()
			cutoff := reset[ip]
			if _, denied := blocks[ip]; denied || row.LastLogin < cutoff.ResetAt ||
				(row.LastLogin == cutoff.ResetAt && row.LastID <= cutoff.ResetAuditID) {
				continue
			}
			if recent[ip] == nil {
				recent[ip] = make(map[int]int64)
			}
			recent[ip][row.UserID] = max(recent[ip][row.UserID], row.LastLogin)
		}
	}
	var added []LoginIPBlock
	for ip, users := range recent {
		if len(users) > policy.limit {
			b := LoginIPBlock{IP: ip, Users: len(users), BlockedAt: now}
			added = append(added, b)
			blocks[ip] = b
			delete(recent, ip)
		}
	}
	return &loginIPScan{blocks: blocks, recent: recent, added: added}, nil
}

func loadLoginIPs(policy loginIPPolicy, now int64) error {
	scan, err := scanLoginIPs(context.Background(), policy, now)
	if err != nil {
		return err
	}
	if len(scan.added) > 0 {
		if err := saveIPBlocks(scan.added); err != nil {
			return err
		}
	}
	previous := loginIPs.blocked.Load()
	loginIPs.recent, loginIPs.policy, loginIPs.lastSweep = scan.recent, policy, now
	loginIPs.blocked.Store(&scan.blocks)
	// A sync echo of our own write must not interrupt the linked account task.
	if previous == nil || !maps.Equal(*previous, scan.blocks) {
		linkedIPRevision.Add(1)
	}
	return nil
}

func saveIPBlocks(rows []LoginIPBlock) error {
	err := DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "ip"}},
		DoUpdates: clause.AssignmentColumns([]string{"users", "blocked_at"}),
	}).CreateInBatches(&rows, 100).Error
	if err == nil {
		BumpSyncTopic(SyncTopicLoginIPBlocks)
	}
	return err
}

func pruneLoginUsers(users map[int]int64, cutoff int64) {
	for id, last := range users {
		if last <= cutoff {
			delete(users, id)
		}
	}
}

// AdmitLoginIP runs after the last factor and before any credential reaches
// the client. Its result is true when the login must be denied.
func AdmitLoginIP(clientIP string, userID int) (bool, error) {
	addr, err := netip.ParseAddr(clientIP)
	if err != nil || userID <= 0 {
		return false, nil
	}
	ip := addr.WithZone("").Unmap().String()
	loginIPs.Lock()
	defer loginIPs.Unlock()
	if IPBlocked(ip) {
		return true, nil
	}
	if loginIPs.recent == nil || loginIPs.policy.limit == 0 {
		return false, nil
	}
	now := common.GetTimestamp()
	cutoff := now - loginIPs.policy.window
	if now-loginIPs.lastSweep >= 3600 {
		for key, users := range loginIPs.recent {
			pruneLoginUsers(users, cutoff)
			if len(users) == 0 {
				delete(loginIPs.recent, key)
			}
		}
		loginIPs.lastSweep = now
	}
	users := loginIPs.recent[ip]
	if users == nil {
		users = make(map[int]int64)
		loginIPs.recent[ip] = users
	}
	pruneLoginUsers(users, cutoff)
	if _, known := users[userID]; known || len(users) < loginIPs.policy.limit {
		users[userID] = now
		return false, nil
	}
	block := LoginIPBlock{IP: ip, Users: len(users) + 1, BlockedAt: now}
	if err := saveIPBlocks([]LoginIPBlock{block}); err != nil {
		return false, err
	}
	blocks := maps.Clone(*loginIPs.blocked.Load())
	blocks[ip] = block
	loginIPs.blocked.Store(&blocks)
	linkedIPRevision.Add(1)
	delete(loginIPs.recent, ip)
	return true, nil
}

func UnblockLoginIP(raw string) error {
	addr, err := netip.ParseAddr(raw)
	if err != nil || addr.Zone() != "" {
		return common.NewMessage("Invalid IP address.")
	}
	ip := addr.Unmap().String()
	loginIPs.Lock()
	defer loginIPs.Unlock()
	if !autoIPBlocked(ip) {
		return nil
	}
	// Audit timestamps have second precision. Preserve logins immediately
	// following release even if the node reloads in the same second.
	now := common.GetTimestamp()
	var lastID int64
	if err := LOG_DB.Model(&AuditLog{}).Select("COALESCE(MAX(id), 0)").Where("created_at = ?", now).Scan(&lastID).Error; err != nil {
		return err
	}
	err = DB.Model(&LoginIPBlock{}).Where("ip = ? AND blocked_at > 0", ip).
		Updates(map[string]any{"blocked_at": 0, "users": 0, "reset_at": now, "reset_audit_id": lastID}).Error
	if err != nil {
		return err
	}
	blocks := maps.Clone(*loginIPs.blocked.Load())
	delete(blocks, ip)
	delete(loginIPs.recent, ip)
	loginIPs.blocked.Store(&blocks)
	linkedIPRevision.Add(1)
	BumpSyncTopic(SyncTopicLoginIPBlocks)
	return nil
}
