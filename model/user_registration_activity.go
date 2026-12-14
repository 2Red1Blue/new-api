package model

import (
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UserRegistrationActivity struct {
	RegistrationIP  string `json:"registration_ip,omitempty"`
	LastLoginIP     string `json:"last_login_ip,omitempty"`
	RapidTokenSetup bool   `json:"rapid_token_setup,omitempty"`
}

const (
	registrationAction             = "register"
	loginAction                    = "login"
	rapidTokenSetupWindowInSeconds = 10
)

// GetUserRegistrationActivity reads successful audit events for the supplied
// users. An account without a registration event has no known registration IP.
func GetUserRegistrationActivity(users []*User, viewerRole int) (map[int]UserRegistrationActivity, error) {
	activity := make(map[int]UserRegistrationActivity)
	if LOG_DB == nil {
		return activity, nil
	}
	userIDs := make([]int, 0, len(users))
	createdAt := make(map[int]int64, len(users))
	for _, user := range users {
		if user == nil || user.Id <= 0 {
			continue
		}
		if _, ok := createdAt[user.Id]; !ok {
			createdAt[user.Id] = user.CreatedAt
			userIDs = append(userIDs, user.Id)
		}
	}
	for page := range slices.Chunk(userIDs, 100) {
		if err := loadUserRegistrationActivity(LOG_DB, page, createdAt, viewerRole, activity); err != nil {
			return nil, err
		}
	}
	return activity, nil
}

func userRegistrationAudit(db *gorm.DB, viewerRole int) *gorm.DB {
	query := db.Model(&AuditLog{}).Where("success = ?", true)
	if viewerRole < common.RoleRootUser {
		query = query.Where("actor_role IN ?", []int{common.RoleCommonUser, common.RoleAdminUser})
	}
	return query
}

func loadUserRegistrationActivity(db *gorm.DB, userIDs []int, createdAt map[int]int64, viewerRole int, activity map[int]UserRegistrationActivity) error {
	var rows []struct {
		UserID         int
		RegistrationIP string
		LastLoginIP    string
	}

	var query *gorm.DB
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse audit rows default to id 0, so event_id breaks any
		// remaining ties when both the timestamp and numeric ID are equal.
		query = userRegistrationAudit(db, viewerRole).
			Where("user_id IN ? AND action IN ?", userIDs, []string{registrationAction, loginAction}).
			Select(`user_id,
				argMinIf(ip, tuple(created_at, id, event_id), action = ?) AS registration_ip,
				argMaxIf(ip, tuple(created_at, id, event_id), action = ?) AS last_login_ip`,
				registrationAction, loginAction).
			Group("user_id")
	} else {
		// Use the page as the outer table so the subqueries can seek each
		// user's first registration and last login by (user_id, created_at).
		// These SELECTs contain only validated integer IDs from the user rows.
		page := make([]string, 0, len(userIDs))
		for _, id := range userIDs {
			page = append(page, "SELECT "+strconv.Itoa(id)+" AS user_id")
		}
		registrations := userRegistrationAudit(db, viewerRole).Select("id").
			Where("user_id = page.user_id AND action = ?", registrationAction).
			Order("created_at ASC, id ASC").Limit(1)
		logins := userRegistrationAudit(db, viewerRole).Select("id").
			Where("user_id = page.user_id AND action = ?", loginAction).
			Order("created_at DESC, id DESC").Limit(1)
		auditTable := clause.Table{Name: db.NamingStrategy.TableName("AuditLog")}
		query = db.Table("("+strings.Join(page, " UNION ALL ")+") AS page").
			Select("page.user_id, registration.ip AS registration_ip, login.ip AS last_login_ip").
			Joins("LEFT JOIN ? AS registration ON registration.id = (?)", auditTable, registrations).
			Joins("LEFT JOIN ? AS login ON login.id = (?)", auditTable, logins)
	}
	if err := query.Scan(&rows).Error; err != nil {
		return err
	}

	for _, row := range rows {
		if row.RegistrationIP != "" || row.LastLoginIP != "" {
			activity[row.UserID] = UserRegistrationActivity{
				RegistrationIP: row.RegistrationIP,
				LastLoginIP:    row.LastLoginIP,
			}
		}
	}

	// Account creation time also covers accounts created before registration
	// audit events were emitted. It provides timing evidence only.
	windows := make([]clause.Expression, 0, len(userIDs))
	for _, id := range userIDs {
		if start := createdAt[id]; start > 0 {
			windows = append(windows, clause.Expr{
				SQL:  "(user_id = ? AND created_at BETWEEN ? AND ?)",
				Vars: []any{id, start, start + rapidTokenSetupWindowInSeconds},
			})
		}
	}
	if len(windows) == 0 {
		return nil
	}

	actions := []string{loginAction, "token.create", "token.key_view_batch"}
	var rapidUserIDs []int
	if err := userRegistrationAudit(db, viewerRole).
		Where("action IN ?", actions).Where(clause.Or(windows...)).
		Group("user_id").Having("COUNT(DISTINCT action) = ?", len(actions)).
		Pluck("user_id", &rapidUserIDs).Error; err != nil {
		return err
	}
	for _, userID := range rapidUserIDs {
		summary := activity[userID]
		summary.RapidTokenSetup = true
		activity[userID] = summary
	}
	return nil
}
