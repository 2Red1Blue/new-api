package model

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UserIPFilter struct {
	RegistrationIP netip.Addr
	LoginIP        netip.Addr
	LastLoginIP    netip.Addr
	ViewerRole     int
}

// IP conditions must narrow the user query before both Count and pagination.
// Keep the audit store separate when logs are in a different database.
func (filter UserIPFilter) apply(tx, users *gorm.DB) (*gorm.DB, error) {
	if !filter.RegistrationIP.IsValid() && !filter.LoginIP.IsValid() && !filter.LastLoginIP.IsValid() {
		return users, nil
	}
	if LOG_DB == nil {
		return nil, errors.New("audit database unavailable")
	}
	if filter.ViewerRole < common.RoleRootUser {
		users = users.Where("role < ?", common.RoleRootUser)
	}
	store := LOG_DB
	if LOG_DB == DB {
		store = tx
	}
	for _, condition := range []struct {
		address       netip.Addr
		action, order string
	}{
		{filter.RegistrationIP, registrationAction, "ASC"},
		{filter.LoginIP, loginAction, ""},
		{filter.LastLoginIP, loginAction, "DESC"},
	} {
		if !condition.address.IsValid() {
			continue
		}
		matches, err := filter.matchingUsers(store, condition.address.Unmap(), condition.action, condition.order)
		if err != nil {
			return nil, err
		}
		if LOG_DB == DB {
			users = users.Where("id IN (?)", matches)
			continue
		}
		var ids []int
		if err := matches.Scan(&ids).Error; err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return users.Where("1 = 0"), nil
		}
		// Only typed integer IDs cross the database boundary. Avoid exceeding
		// bind limits on shared NAT addresses with many accounts.
		var list strings.Builder
		for i, id := range ids {
			if i > 0 {
				list.WriteByte(',')
			}
			list.WriteString(strconv.Itoa(id))
		}
		users = users.Where("id IN (" + list.String() + ")")
	}
	return users, nil
}

func (filter UserIPFilter) matchingUsers(db *gorm.DB, ip netip.Addr, action, order string) (*gorm.DB, error) {
	addresses := []string{ip.String()}
	if ip.Is4() {
		addresses = append(addresses, "::ffff:"+ip.String())
	} else {
		// Addresses retained from forwarded headers can use non-canonical
		// IPv6 spelling. Compare actual addresses, never partial strings.
		var variants []string
		if err := userRegistrationAudit(db, filter.ViewerRole).Where("action = ? AND ip LIKE ?", action, "%:%").
			Distinct("ip").Pluck("ip", &variants).Error; err != nil {
			return nil, err
		}
		for _, raw := range variants {
			if addr, err := netip.ParseAddr(raw); err == nil && addr == ip && raw != ip.String() {
				addresses = append(addresses, raw)
			}
		}
	}
	events := userRegistrationAudit(db, filter.ViewerRole).Where("action = ?", action)
	if order == "" {
		return events.Where("ip IN ?", addresses).Distinct("user_id"), nil
	}
	// Select the first registration or the latest login across all visible
	// events before matching the address, with the same ties as the IP cells.
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		fn := "argMin"
		if order == "DESC" {
			fn = "argMax"
		}
		return events.Select("user_id").Group("user_id").
			Having(fn+"(ip, tuple(created_at, id, event_id)) IN ?", addresses), nil
	}
	first := userRegistrationAudit(db, filter.ViewerRole).Select("id").
		Where("user_id = ip_event.user_id AND action = ?", action).
		Order("created_at " + order + ", id " + order).Limit(1)
	table := clause.Table{Name: db.NamingStrategy.TableName("AuditLog")}
	return events.Table("? AS ip_event", table).Select("user_id").
		Where("ip IN ? AND id = (?)", addresses, first), nil
}
