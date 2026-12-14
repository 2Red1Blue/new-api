package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSystemTaskListFiltersAndPaginationResponse(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	require.NoError(t, db.Create(&[]model.SystemTask{
		{TaskID: "older", Type: model.SystemTaskTypeModelUpdate, Status: model.SystemTaskStatusFailed},
		{TaskID: "newer", Type: model.SystemTaskTypeModelUpdate, Status: model.SystemTaskStatusFailed},
		{TaskID: "other-status", Type: model.SystemTaskTypeModelUpdate, Status: model.SystemTaskStatusSucceeded},
		{TaskID: "other-type", Type: model.SystemTaskTypeChannelTest, Status: model.SystemTaskStatusFailed},
	}).Error)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/system-task/list?scope=history&type=model_update&status=failed&offset=1&limit=1", nil)
	ListSystemTasks(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool                       `json:"success"`
		Total   int64                      `json:"total"`
		Data    []model.SystemTaskResponse `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.EqualValues(t, 2, response.Total)
	require.Len(t, response.Data, 1)
	assert.Equal(t, "older", response.Data[0].TaskID)
}

func TestSystemTaskInvalidFiltersAreRejected(t *testing.T) {
	for _, tc := range []struct {
		query   string
		handler gin.HandlerFunc
	}{
		{"?scope=invalid", ListSystemTasks},
		{"?status=unknown", ListSystemTasks},
		{"?offset=-1", ListSystemTasks},
		{"?limit=invalid", ListSystemTasks},
		{"?status=unknown", DeleteSystemTaskHistory},
		{"?scope=invalid", DeleteSystemTaskHistory},
	} {
		t.Run(tc.query, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/"+tc.query, nil)
			tc.handler(c)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.JSONEq(t, `{"success":false,"message":"invalid system task filters"}`, recorder.Body.String())
		})
	}
}

func TestManualIPScanPreviewAndEnforcement(t *testing.T) {
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}, &model.Option{}, &model.LoginIPBlock{}, &model.LinkedIPDisable{}, &model.TopUp{}, &model.SubscriptionOrder{}, &model.Redemption{}, &model.Token{}))
	configureEmailDelivery(t, map[string]string{})
	t.Cleanup(model.StopLoginIPGuard)
	require.NoError(t, model.UpdateOption(model.DisableUsersOnIPBlockKey, "true"))
	require.NoError(t, model.InitLoginIPGuard())
	const ip = "192.0.2.26"
	const other = "198.51.100.72"
	now := time.Now().Unix()
	// These successful audit events arrived after the node loaded its counters.
	for id := 1; id <= 7; id++ {
		role := common.RoleCommonUser
		if id == 6 {
			role = common.RoleAdminUser
		}
		name := fmt.Sprintf("scan%d", id)
		require.NoError(t, db.Create(&model.User{Id: id, Username: name, AffCode: name, Role: role, Status: common.UserStatusEnabled, CreatedAt: now - 120}).Error)
		if id <= 6 {
			model.RecordLoginLog(id, role, name, "Login", ip, "login", nil, model.AuditOther{})
		}
		if id == 1 || id == 7 {
			model.RecordLoginLog(id, role, name, "Login", other, "login", nil, model.AuditOther{})
		}
	}
	require.NoError(t, db.Create(&model.TopUp{UserId: 5, TradeNo: "paid", Status: common.TopUpStatusSuccess, Amount: 1, CompleteTime: now}).Error)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("id", 999)
		c.Set("role", common.RoleRootUser)
		c.Set("username", "test-operator")
		c.Next()
	})
	engine.GET("/preview", PreviewLinkedIPScan)
	engine.POST("/run", CreateLinkedIPScan)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}
	rec := request("GET", "/preview", "")
	var preview struct{ Data model.LinkedIPScanResult }
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &preview))
	want := preview.Data
	require.NotEmpty(t, want.PreviewID)
	require.Equal(t, 1, want.NewIPCount)
	require.Equal(t, 1, want.BlockedIPCount)
	require.Equal(t, 4, want.Disabled)
	require.Equal(t, 1, want.Recharged)
	require.False(t, model.IPBlocked(ip))
	var count int64
	require.NoError(t, db.Model(&model.LoginIPBlock{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, db.Model(&model.LinkedIPDisable{}).Count(&count).Error)
	require.Zero(t, count)
	stale := want
	stale.PreviewID = "stale"
	invalid, err := common.Marshal(stale)
	require.NoError(t, err)
	require.Equal(t, http.StatusConflict, request("POST", "/run", string(invalid)).Code)
	body, err := common.Marshal(want)
	require.NoError(t, err)
	// The totals stay the same, but the protected account changes.
	require.NoError(t, db.Model(&model.TopUp{}).Where("trade_no = ?", "paid").Update("user_id", 4).Error)
	require.Equal(t, http.StatusConflict, request("POST", "/run", string(body)).Code)
	_, err = model.ExecuteLinkedIPScan(t.Context(), "stale-worker", want)
	require.ErrorIs(t, err, model.ErrIPScanChanged)
	require.False(t, model.IPBlocked(ip))
	require.NoError(t, db.Model(&model.TopUp{}).Where("trade_no = ?", "paid").Update("user_id", 5).Error)
	w := request("POST", "/run", string(body))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var queued struct{ Data model.SystemTaskResponse }
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &queued))
	require.NotEmpty(t, queued.Data.TaskID)
	require.Equal(t, http.StatusConflict, request("POST", "/run", string(body)).Code)
	task, ok, err := model.ClaimSystemTask(queued.Data.ID, queued.Data.Type, "scan-worker", now+60)
	require.NoError(t, err)
	require.True(t, ok)
	linkedIPDisableHandler{}.Run(t.Context(), task, "scan-worker")
	done, err := model.GetSystemTaskByTaskID(queued.Data.TaskID)
	require.NoError(t, err)
	require.Equal(t, model.SystemTaskStatusSucceeded, done.Status, done.Error)
	var result model.LinkedIPScanResult
	require.NoError(t, common.UnmarshalJsonStr(done.Result, &result))
	require.Equal(t, 1, result.NewIPCount)
	require.Equal(t, 4, result.Disabled)
	require.Equal(t, 1, result.Recharged)
	require.True(t, model.IPBlocked(ip))
	require.False(t, model.IPBlocked(other))
	var disabled []int
	require.NoError(t, db.Model(&model.User{}).Where("status = ?", common.UserStatusDisabled).Order("id").Pluck("id", &disabled).Error)
	require.Equal(t, []int{1, 2, 3, 4}, disabled)
	require.Equal(t, http.StatusConflict, request("POST", "/run", string(body)).Code)
	again, err := model.PreviewLinkedIPScan(t.Context())
	require.NoError(t, err)
	require.Zero(t, again.NewIPCount)
	require.Zero(t, again.Disabled)
	require.Equal(t, 1, again.BlockedIPCount)
}
