package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/config"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/middleware"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/repository"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/service"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// contractUserStore 让认证与管理员接口按用例返回指定用户或错误。
type contractUserStore struct {
	repository.UserStore
	user *model.User
	err  error
}

func (s *contractUserStore) FindByID(context.Context, uint64) (*model.User, error) {
	return s.user, s.err
}

// contractAccessStore 只占位满足管理员服务的依赖，测试不会读取数据域。
type contractAccessStore struct {
	repository.AccessControlStore
}

// contractVerifyCodeStore 控制发送验证码的频次与存储结果。
type contractVerifyCodeStore struct {
	repository.VerifyCodeStore
	lastSend time.Time
	saveErr  error
}

func (s *contractVerifyCodeStore) LastSendTime(context.Context, string) (time.Time, error) {
	return s.lastSend, nil
}

func (s *contractVerifyCodeStore) IncrementSendCount(context.Context, string) (int64, error) {
	return 1, nil
}

func (s *contractVerifyCodeStore) Save(context.Context, string, string) error {
	return s.saveErr
}

func (s *contractVerifyCodeStore) Verify(context.Context, string, string) (bool, error) {
	return true, nil
}

// contractAuditStore 让审计契约测试按用例返回指定错误。
type contractAuditStore struct {
	repository.AuditStore
	listErr   error
	detailErr error
}

func (s *contractAuditStore) List(context.Context, do.AuditQuery, visibility.Scope) ([]repository.AuditEntry, int64, error) {
	return nil, 0, s.listErr
}

func (s *contractAuditStore) GetByID(context.Context, uint64, do.AuditQuery, visibility.Scope) (*repository.AuditEntry, error) {
	return nil, s.detailErr
}

// contractDashboardStore 让大屏契约测试按用例返回指定错误。
type contractDashboardStore struct {
	overviewErr     error
	distributionErr error
}

func (s *contractDashboardStore) Overview(context.Context, []uint64) (do.DashboardOverviewStats, error) {
	return do.DashboardOverviewStats{}, s.overviewErr
}

func (s *contractDashboardStore) Distribution(context.Context, do.DashboardDistributionQuery) ([]do.DashboardDistributionItem, error) {
	return nil, s.distributionErr
}

func restAccess(role string, userID uint64) *common.AccessContext {
	return &common.AccessContext{UserID: userID, Role: role}
}

func restRequest(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func restRouter(method, path string, access *common.AccessContext, handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Handle(method, path, func(c *gin.Context) {
		if access != nil {
			c.Set(middleware.AccessContextKey, access)
			c.Set(middleware.CurrentUserIDKey, access.UserID)
		}
		handler(c)
	})
	return engine
}

func newContractAuthHandler(users repository.UserStore, verify repository.VerifyCodeStore) *AuthHandler {
	return NewAuthHandler(service.NewAuthService(users, nil, nil, verify, config.Config{}))
}

// TestAuthLoginErrorContract 锁定登录接口的认证失败与数据库不可用响应。
func TestAuthLoginErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		status  int
		code    int
		message string
	}{
		{"凭据错误", `{"account":"","password":""}`, http.StatusUnauthorized, 40100, "用户名或密码错误"},
		{"数据库不可用", `{"account":"nobody","password":"bad"}`, http.StatusServiceUnavailable, 50300, "database is unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newContractAuthHandler(nil, nil)
			engine := restRouter(http.MethodPost, "/auth/login", nil, h.Login)
			rec := performContractRequest(t, engine, restRequest(http.MethodPost, "/auth/login", tc.body))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestAuthUpdateContactErrorContract 锁定本人联系方式接口的 404 覆盖与 503 路径。
func TestAuthUpdateContactErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		store   *contractUserStore
		status  int
		code    int
		message string
	}{
		{"用户不存在", &contractUserStore{err: common.ErrUserNotFound}, http.StatusNotFound, 40400, "用户不存在"},
		{"数据库不可用", &contractUserStore{err: common.ErrDatabaseUnavailable}, http.StatusServiceUnavailable, 50300, "database is unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newContractAuthHandler(tc.store, nil)
			engine := restRouter(http.MethodPut, "/alumni/me/contact", restAccess(common.RoleAlumni, 1), h.UpdateContact)
			rec := performContractRequest(t, engine, restRequest(http.MethodPut, "/alumni/me/contact", `{"mobile":"13800000000","code":"888888"}`))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestAuthSendVerifyCodeErrorContract 锁定发送验证码的既有 400/503 语义。
func TestAuthSendVerifyCodeErrorContract(t *testing.T) {
	t.Run("目标格式不正确", func(t *testing.T) {
		h := newContractAuthHandler(nil, nil)
		engine := restRouter(http.MethodPost, "/auth/verify-code/send", nil, h.SendVerifyCode)
		rec := performContractRequest(t, engine, restRequest(http.MethodPost, "/auth/verify-code/send", `{"target":"not-a-phone","purpose":"login"}`))
		assertErrorBody(t, rec, http.StatusBadRequest, 40000, "目标格式不正确")
	})

	t.Run("频次限制仍返回 400", func(t *testing.T) {
		h := newContractAuthHandler(nil, &contractVerifyCodeStore{lastSend: time.Now()})
		engine := restRouter(http.MethodPost, "/auth/verify-code/send", nil, h.SendVerifyCode)
		rec := performContractRequest(t, engine, restRequest(http.MethodPost, "/auth/verify-code/send", `{"target":"13800000000","purpose":"login"}`))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":40000`) {
			t.Fatalf("发送验证码频次限制契约变化：HTTP %d %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "请勿频繁发送") {
			t.Fatalf("频次提示未保留：%s", rec.Body.String())
		}
	})
}

// TestAuthSetupPasswordErrorContract 锁定首次设置密码接口始终返回 400 的既有行为。
func TestAuthSetupPasswordErrorContract(t *testing.T) {
	h := newContractAuthHandler(nil, nil)
	engine := restRouter(http.MethodPost, "/auth/setup-password", nil, h.SetupPassword)
	body := `{"registration_token":"token","new_password":"abc12345","confirm_password":"abc12345"}`
	rec := performContractRequest(t, engine, restRequest(http.MethodPost, "/auth/setup-password", body))
	assertErrorBody(t, rec, http.StatusBadRequest, 40000, "database unavailable")
}

// TestAdminCreateErrorContract 锁定新增管理员接口的权限与数据库错误。
func TestAdminCreateErrorContract(t *testing.T) {
	body := `{"account":"manager01","password":"InitPass123","domain_ids":[1]}`
	cases := []struct {
		name    string
		access  *common.AccessContext
		status  int
		code    int
		message string
	}{
		{"非超级管理员", restAccess(common.RoleAdmin, 2), http.StatusForbidden, 40300, "权限不足"},
		{"数据库不可用", restAccess(common.RoleSuperAdmin, 1), http.StatusServiceUnavailable, 50300, "database is unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewAdminHandler(service.NewAdminService(nil))
			engine := restRouter(http.MethodPost, "/admins", tc.access, h.Create)
			rec := performContractRequest(t, engine, restRequest(http.MethodPost, "/admins", body))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestAdminAccessErrorContract 锁定管理员详情与删除接口保留的既有错误。
func TestAdminAccessErrorContract(t *testing.T) {
	t.Run("管理员不存在", func(t *testing.T) {
		h := NewAdminHandler(service.NewAdminService(&contractUserStore{err: common.ErrUserNotFound}, &contractAccessStore{}))
		engine := restRouter(http.MethodGet, "/admins/:id", restAccess(common.RoleSuperAdmin, 1), h.Detail)
		rec := performContractRequest(t, engine, restRequest(http.MethodGet, "/admins/3", ""))
		assertErrorBody(t, rec, http.StatusNotFound, 40400, "对应管理员不存在")
	})

	t.Run("不能删除自己", func(t *testing.T) {
		h := NewAdminHandler(service.NewAdminService(&contractUserStore{}))
		engine := restRouter(http.MethodDelete, "/admins/:id", restAccess(common.RoleSuperAdmin, 1), h.Delete)
		rec := performContractRequest(t, engine, restRequest(http.MethodDelete, "/admins/1", ""))
		assertErrorBody(t, rec, http.StatusBadRequest, 40000, "不能删除自己")
	})
}

// TestHistoryErrorContract 锁定院史接口的权限、数据库与存储错误。
func TestHistoryErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		route   string
		path    string
		access  *common.AccessContext
		body    string
		handle  func(*HistoryHandler) gin.HandlerFunc
		status  int
		code    int
		message string
	}{
		{"删除词条权限不足", http.MethodDelete, "/entries/:id", "/entries/1", restAccess(common.RoleAlumni, 1), "", func(h *HistoryHandler) gin.HandlerFunc { return h.DeleteEntry }, http.StatusForbidden, 40300, "权限不足"},
		{"删除词条数据库不可用", http.MethodDelete, "/entries/:id", "/entries/1", restAccess(common.RoleSuperAdmin, 1), "", func(h *HistoryHandler) gin.HandlerFunc { return h.DeleteEntry }, http.StatusServiceUnavailable, 50300, "database is unavailable"},
		{"删除申请缺少原因", http.MethodPost, "/entries/:id/deletion-requests", "/entries/1/deletion-requests", restAccess(common.RoleSuperAdmin, 1), `{}`, func(h *HistoryHandler) gin.HandlerFunc { return h.RequestEntryDeletion }, http.StatusBadRequest, 40000, "请填写删除原因（最多2000字）"},
		{"附件上传存储不可用", http.MethodPost, "/contributions/:id/attachments/upload-url", "/contributions/1/attachments/upload-url", restAccess(common.RoleSuperAdmin, 1), `{"original_name":"a.pdf","mime_type":"application/pdf","description":"d","source_note":"s","rights_note":"r"}`, func(h *HistoryHandler) gin.HandlerFunc { return h.RequestAttachmentUpload }, http.StatusServiceUnavailable, 50300, "storage is unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHistoryHandler(service.NewHistoryService(nil, nil))
			engine := restRouter(tc.method, tc.route, tc.access, tc.handle(h))
			rec := performContractRequest(t, engine, restRequest(tc.method, tc.path, tc.body))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestAuditErrorContract 锁定审计列表与详情的筛选、缺失与兜底文案。
func TestAuditErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		access  *common.AccessContext
		store   *contractAuditStore
		status  int
		code    int
		message string
	}{
		{"筛选条件不正确", "/audit?start_date=bad", restAccess(common.RoleSuperAdmin, 1), &contractAuditStore{}, http.StatusBadRequest, 40000, "操作历史筛选条件不正确"},
		{"列表兜底文案", "/audit", restAccess(common.RoleSuperAdmin, 1), &contractAuditStore{listErr: errors.New("boom")}, http.StatusInternalServerError, 50000, "操作历史加载失败"},
		{"记录不存在", "/audit/7", restAccess(common.RoleSuperAdmin, 1), &contractAuditStore{detailErr: common.ErrAuditNotFound}, http.StatusNotFound, 40400, "操作记录不存在"},
		{"详情兜底文案", "/audit/7", restAccess(common.RoleSuperAdmin, 1), &contractAuditStore{detailErr: errors.New("boom")}, http.StatusInternalServerError, 50000, "操作详情加载失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewAuditHandler(service.NewAuditService(tc.store))
			if tc.path == "/audit" || strings.HasPrefix(tc.path, "/audit?") {
				engine := restRouter(http.MethodGet, "/audit", tc.access, h.List)
				rec := performContractRequest(t, engine, restRequest(http.MethodGet, tc.path, ""))
				assertErrorBody(t, rec, tc.status, tc.code, tc.message)
				return
			}
			engine := restRouter(http.MethodGet, "/audit/:id", tc.access, h.Detail)
			rec := performContractRequest(t, engine, restRequest(http.MethodGet, tc.path, ""))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestDashboardErrorContract 锁定大屏接口的权限、维度与兜底错误。
func TestDashboardErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		access  *common.AccessContext
		store   *contractDashboardStore
		handle  func(*DashboardHandler) gin.HandlerFunc
		route   string
		status  int
		code    int
		message string
	}{
		{"概览权限不足", "/dashboard/overview", restAccess(common.RoleAlumni, 1), &contractDashboardStore{}, func(h *DashboardHandler) gin.HandlerFunc { return h.Overview }, "/dashboard/overview", http.StatusForbidden, 40300, "权限不足"},
		{"概览数据库不可用", "/dashboard/overview", restAccess(common.RoleSuperAdmin, 1), &contractDashboardStore{overviewErr: common.ErrDatabaseUnavailable}, func(h *DashboardHandler) gin.HandlerFunc { return h.Overview }, "/dashboard/overview", http.StatusServiceUnavailable, 50300, "database is unavailable"},
		{"分布维度无效", "/dashboard/distribution?dimension=name", restAccess(common.RoleSuperAdmin, 1), &contractDashboardStore{}, func(h *DashboardHandler) gin.HandlerFunc { return h.Distribution }, "/dashboard/distribution", http.StatusBadRequest, 40000, "invalid dimension"},
		{"分布兜底文案", "/dashboard/distribution?dimension=grade", restAccess(common.RoleSuperAdmin, 1), &contractDashboardStore{distributionErr: errors.New("boom")}, func(h *DashboardHandler) gin.HandlerFunc { return h.Distribution }, "/dashboard/distribution", http.StatusInternalServerError, 50000, "internal server error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewDashboardHandler(service.NewDashboardService(tc.store))
			engine := restRouter(http.MethodGet, tc.route, tc.access, tc.handle(h))
			rec := performContractRequest(t, engine, restRequest(http.MethodGet, tc.path, ""))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestHealthReadyErrorContract 锁定健康检查对数据库与 Redis 不可用的响应。
func TestHealthReadyErrorContract(t *testing.T) {
	t.Run("数据库不可用", func(t *testing.T) {
		db, err := gorm.Open(mysql.New(mysql.Config{
			DSN:                       "user:pass@tcp(127.0.0.1:1)/db?timeout=100ms",
			SkipInitializeWithVersion: true,
		}), &gorm.Config{DisableAutomaticPing: true})
		if err != nil {
			t.Fatalf("准备测试数据库连接失败：%v", err)
		}
		h := NewHealthHandler(config.Config{}, db, nil)
		engine := restRouter(http.MethodGet, "/health/ready", nil, h.Ready)
		rec := performContractRequest(t, engine, restRequest(http.MethodGet, "/health/ready", ""))
		assertErrorBody(t, rec, http.StatusServiceUnavailable, 50300, "database is unavailable")
	})

	t.Run("Redis 不可用", func(t *testing.T) {
		client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", DialTimeout: 100 * time.Millisecond, MaxRetries: -1})
		t.Cleanup(func() { _ = client.Close() })
		h := NewHealthHandler(config.Config{}, nil, client)
		engine := restRouter(http.MethodGet, "/health/ready", nil, h.Ready)
		rec := performContractRequest(t, engine, restRequest(http.MethodGet, "/health/ready", ""))
		assertErrorBody(t, rec, http.StatusServiceUnavailable, 50300, "redis is unavailable")
	})
}
