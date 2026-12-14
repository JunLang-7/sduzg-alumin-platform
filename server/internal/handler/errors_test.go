package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/response"
	"github.com/gin-gonic/gin"
)

// errorTableExpectation 锁定 errorTable 的每一项；表项变动必须同时修改这里，
// 避免重构顺手改变接口契约。
type errorTableExpectation struct {
	err     error
	status  int
	code    int
	message string
}

func expectedErrorTable() []errorTableExpectation {
	return []errorTableExpectation{
		{common.ErrPermissionDenied, http.StatusForbidden, response.CodeForbidden, "权限不足"},
		{common.ErrDatabaseUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "database is unavailable"},
		{common.ErrCacheUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "服务不可用"},
		{common.ErrStorageUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "存储服务不可用"},
		{common.ErrDataDomainUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据域不可用"},
		{common.ErrAlumniNotFound, http.StatusNotFound, response.CodeNotFound, "对应校友不存在"},
		{common.ErrEnrollmentNotFound, http.StatusNotFound, response.CodeNotFound, "对应学籍不存在或不在可维护范围"},
		{common.ErrFileNotFound, http.StatusNotFound, response.CodeFileNotFound, "文件不存在"},
		{common.ErrAuditNotFound, http.StatusNotFound, response.CodeNotFound, "操作记录不存在"},
		{common.ErrHistoryEntryNotFound, http.StatusNotFound, response.CodeNotFound, "院史内容不存在"},
		{common.ErrHistoryContributionNotFound, http.StatusNotFound, response.CodeNotFound, "院史内容不存在"},
		{common.ErrHistoryAttachmentNotFound, http.StatusNotFound, response.CodeNotFound, "院史内容不存在"},
		{common.ErrUserNotFound, http.StatusUnauthorized, response.CodeUnauthorized, "unauthorized"},
		{common.ErrAccountDisabled, http.StatusForbidden, response.CodeForbidden, "account is disabled"},
		{common.ErrAlumniProfileUnbound, http.StatusForbidden, response.CodeForbidden, "当前账号未绑定校友档案"},
		{common.ErrInvalidCredentials, http.StatusUnauthorized, response.CodeUnauthorized, "用户名或密码错误"},
		{common.ErrAlumniNotMatch, http.StatusUnauthorized, response.CodeUnauthorized, "未找到匹配的校友信息"},
		{common.ErrAccountLocked, http.StatusTooManyRequests, response.CodeTooManyRequests, "账号已临时锁定，请稍后再试"},
		{common.ErrRateLimited, http.StatusTooManyRequests, response.CodeTooManyRequests, "操作过于频繁，请稍后再试"},
		{common.ErrInvalidAccountRole, http.StatusForbidden, response.CodeForbidden, "账号角色无效，请联系管理员"},
		{common.ErrInvalidRequest, http.StatusBadRequest, response.CodeBadRequest, "invalid request"},
		{common.ErrInvalidAccountFormat, http.StatusBadRequest, response.CodeBadRequest, "账号须为 4-32 位，以字母开头，仅可包含字母、数字、下划线和连字符"},
		{common.ErrInvalidMobileFormat, http.StatusBadRequest, response.CodeBadRequest, "手机号格式不正确"},
		{common.ErrAccountAlreadyExists, http.StatusBadRequest, response.CodeBadRequest, "账号已存在"},
		{common.ErrCannotModifySuper, http.StatusBadRequest, response.CodeBadRequest, "不能修改超级管理员授权"},
		{common.ErrCannotDeleteSelf, http.StatusBadRequest, response.CodeBadRequest, "不能删除自己"},
		{common.ErrCannotDeleteSuper, http.StatusBadRequest, response.CodeBadRequest, "不能删除超级管理员账号"},
		{common.ErrCodeInvalid, http.StatusBadRequest, response.CodeBadRequest, "验证码错误"},
		{common.ErrCodeExpired, http.StatusBadRequest, response.CodeBadRequest, "验证码已过期"},
		{common.ErrCodeConsumed, http.StatusBadRequest, response.CodeBadRequest, "验证码已被使用"},
		{common.ErrInvalidTrainingLevel, http.StatusBadRequest, response.CodeBadRequest, "培养层次无效"},
		{common.ErrEnrollmentCategoryMismatch, http.StatusBadRequest, response.CodeBadRequest, "培养层次与培养类别不匹配"},
		{common.ErrInvalidDataDomain, http.StatusBadRequest, response.CodeBadRequest, "数据域无效"},
		{common.ErrImportInvalidHeader, http.StatusBadRequest, response.CodeBadRequest, "表头不正确，应使用当前 17 列模板；15 列通用模板和 16 列含所属领域历史模板仍可导入"},
		{common.ErrImportNoDataRows, http.StatusBadRequest, response.CodeBadRequest, "文件里没有可导入的数据行（只有表头或空白行）"},
		{common.ErrImportDomainRequired, http.StatusBadRequest, response.CodeBadRequest, "未指定培养类别：请在导入时选择目标培养类别，或使用含“所属领域”列的模板"},
		{common.ErrImportRowLimit, http.StatusBadRequest, response.CodeBadRequest, "单次最多导入 20000 条数据，请拆分文件后重试"},
		{common.ErrVersionConflict, http.StatusConflict, response.CodeConflict, "数据已被其他管理员修改，请重新加载后再保存"},
		{common.ErrLastEnrollment, http.StatusConflict, response.CodeConflict, "至少保留一段有效学籍"},
		{common.ErrAlumniMultiEnrollment, http.StatusConflict, response.CodeConflict, "该校友档案暂不支持整人删除"},
		{common.ErrAlumniHiddenEnrollment, http.StatusConflict, response.CodeConflict, "存在无权维护的历史学籍，无法整人删除"},
		{common.ErrFileNotDraft, http.StatusConflict, response.CodeConflict, "正式附件需通过保存全部修改移除"},
		{common.ErrInvalidHistoryState, http.StatusConflict, response.CodeBadRequest, "投稿当前状态不允许此操作"},
		{common.ErrFileTooLarge, http.StatusRequestEntityTooLarge, response.CodeFileTooLarge, "文件大小超过限制（最大 50MB）"},
		{common.ErrFileTypeNotAllowed, http.StatusUnsupportedMediaType, response.CodeFileTypeNotAllowed, "不支持的文件类型，仅允许 PDF、Word、JPG、PNG"},
	}
}

func TestErrorTableMatchesContract(t *testing.T) {
	expected := expectedErrorTable()
	if len(errorTable) != len(expected) {
		t.Fatalf("错误表登记了 %d 项，期望 %d 项；新增或删除业务错误时必须同步契约", len(errorTable), len(expected))
	}

	registered := make(map[error]bool, len(errorTable))
	for _, rule := range errorTable {
		if rule.Err == nil {
			t.Fatal("错误表存在 nil 业务错误")
		}
		if registered[rule.Err] {
			t.Fatalf("业务错误 %v 在错误表中重复登记", rule.Err)
		}
		registered[rule.Err] = true
		if rule.Mapping.Status < 400 {
			t.Fatalf("业务错误 %v 的 HTTP 状态 %d 不是错误状态", rule.Err, rule.Mapping.Status)
		}
		if rule.Mapping.Code == response.CodeSuccess {
			t.Fatalf("业务错误 %v 登记了成功业务码", rule.Err)
		}
		if strings.TrimSpace(rule.Mapping.Message) == "" {
			t.Fatalf("业务错误 %v 缺少响应文案", rule.Err)
		}
	}

	for _, want := range expected {
		got, ok := lookupError(errorTable, want.err)
		if !ok {
			t.Errorf("业务错误 %v 未登记", want.err)
			continue
		}
		if got.Status != want.status || got.Code != want.code || got.Message != want.message {
			t.Errorf("业务错误 %v 契约变化：got {%d %d %q}，want {%d %d %q}",
				want.err, got.Status, got.Code, got.Message, want.status, want.code, want.message)
		}
	}
}

func TestErrorTableMatchesWrappedErrors(t *testing.T) {
	wrapped := fmt.Errorf("save alumni: %w", common.ErrVersionConflict)
	got, ok := lookupError(errorTable, wrapped)
	if !ok {
		t.Fatal("包装后的业务错误未匹配到错误表")
	}
	if got.Status != http.StatusConflict || got.Code != response.CodeConflict {
		t.Fatalf("包装后的业务错误映射错误：%+v", got)
	}
}

func TestRespondErrorDefaultsUnknownToInternalServerError(t *testing.T) {
	rec := callAdapter(t, errors.New("dial mysql: password=secret"), errorProfile{})
	assertErrorBody(t, rec, http.StatusInternalServerError, response.CodeInternalError, internalServerMessage)
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("响应泄露了内部错误信息：%s", rec.Body.String())
	}
}

func TestRespondErrorUsesProfileFallback(t *testing.T) {
	rec := callAdapter(t, errors.New("boom"), errorProfile{Fallback: "文件上传失败"})
	assertErrorBody(t, rec, http.StatusInternalServerError, response.CodeInternalError, "文件上传失败")
}

func TestRespondErrorPrefersProfileOverride(t *testing.T) {
	profile := errorProfile{
		Overrides: []errorRule{
			{Err: common.ErrDatabaseUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用")},
		},
	}
	rec := callAdapter(t, fmt.Errorf("query: %w", common.ErrDatabaseUnavailable), profile)
	assertErrorBody(t, rec, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用")
}

func TestRespondErrorFallsThroughToTable(t *testing.T) {
	rec := callAdapter(t, common.ErrPermissionDenied, uploadFileErrors)
	assertErrorBody(t, rec, http.StatusForbidden, response.CodeForbidden, "权限不足")
}

func TestProfileOverridesAreRegisteredInTable(t *testing.T) {
	for name, profile := range map[string]errorProfile{
		"createAlumniErrors":          createAlumniErrors,
		"updateAlumniErrors":          updateAlumniErrors,
		"importAlumniErrors":          importAlumniErrors,
		"exportTemplateErrors":        exportTemplateErrors,
		"selfAlumniErrors":            selfAlumniErrors,
		"uploadFileErrors":            uploadFileErrors,
		"confirmUploadErrors":         confirmUploadErrors,
		"listFilesErrors":             listFilesErrors,
		"downloadFileErrors":          downloadFileErrors,
		"deleteFileErrors":            deleteFileErrors,
		"verifyCodeErrors":            verifyCodeErrors,
		"updateContactErrors":         updateContactErrors,
		"adminAccessErrors":           adminAccessErrors,
		"historyErrors":               historyErrors,
		"auditListErrors":             auditListErrors,
		"auditDetailErrors":           auditDetailErrors,
		"dashboardDistributionErrors": dashboardDistributionErrors,
		"healthErrors":                healthErrors,
	} {
		for _, rule := range profile.Overrides {
			if _, ok := lookupError(errorTable, rule.Err); !ok {
				t.Errorf("%s 覆盖了未在错误表登记的业务错误 %v", name, rule.Err)
			}
		}
	}
}

// TestErrorProfilesPreserveLegacyContract 锁定接口级历史差异：这些映射在统一前
// 必须与迁移前逐字一致，否则就是未被声明的行为变更。
func TestErrorProfilesPreserveLegacyContract(t *testing.T) {
	cases := []struct {
		name    string
		profile errorProfile
		err     error
		status  int
		code    int
		message string
	}{
		{"新增：培养层次长文案", createAlumniErrors, common.ErrInvalidTrainingLevel, http.StatusBadRequest, response.CodeBadRequest, "培养层次无效，请选择本科、硕士或博士"},
		{"编辑：目标培养类别", updateAlumniErrors, common.ErrInvalidDataDomain, http.StatusBadRequest, response.CodeBadRequest, "目标培养类别不可用"},
		{"编辑：文件归属", updateAlumniErrors, common.ErrFileNotFound, http.StatusNotFound, response.CodeFileNotFound, "文件不存在或不属于该学籍"},
		{"导入：文件格式", importAlumniErrors, common.ErrInvalidRequest, http.StatusBadRequest, response.CodeBadRequest, "文件格式不正确，请使用导出的模板文件"},
		{"导入：兜底文案", importAlumniErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "服务器内部错误"},
		{"模板：兜底文案", exportTemplateErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "导出模板生成失败"},
		{"本人资料：非校友账号", selfAlumniErrors, common.ErrPermissionDenied, http.StatusForbidden, response.CodeForbidden, "仅校友账号可访问本人资料"},
		{"上传：数据库不可用", uploadFileErrors, common.ErrDatabaseUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用"},
		{"上传：校友不存在", uploadFileErrors, common.ErrAlumniNotFound, http.StatusNotFound, response.CodeNotFound, "对应校友或学籍不存在"},
		{"上传：学籍不存在", uploadFileErrors, common.ErrEnrollmentNotFound, http.StatusNotFound, response.CodeNotFound, "对应校友或学籍不存在"},
		{"上传：兜底文案", uploadFileErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "文件上传失败"},
		{"确认：文件记录不存在", confirmUploadErrors, common.ErrFileNotFound, http.StatusNotFound, response.CodeFileNotFound, "文件记录不存在或未完成上传"},
		{"确认：数据库不可用", confirmUploadErrors, common.ErrDatabaseUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用"},
		{"确认：兜底文案", confirmUploadErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "确认上传失败"},
		{"列表：文件缺失", listFilesErrors, common.ErrFileNotFound, http.StatusNotFound, response.CodeNotFound, "对应校友、学籍或文件不存在"},
		{"列表：数据库不可用", listFilesErrors, common.ErrDatabaseUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用"},
		{"列表：兜底文案", listFilesErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "获取文件列表失败"},
		{"下载：校友不存在", downloadFileErrors, common.ErrAlumniNotFound, http.StatusNotFound, response.CodeFileNotFound, "文件不存在"},
		{"下载：学籍不存在", downloadFileErrors, common.ErrEnrollmentNotFound, http.StatusNotFound, response.CodeFileNotFound, "文件不存在"},
		{"下载：数据库不可用", downloadFileErrors, common.ErrDatabaseUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用"},
		{"下载：兜底文案", downloadFileErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "获取下载链接失败"},
		{"删除草稿：校友不存在", deleteFileErrors, common.ErrAlumniNotFound, http.StatusNotFound, response.CodeFileNotFound, "文件不存在"},
		{"删除草稿：学籍不存在", deleteFileErrors, common.ErrEnrollmentNotFound, http.StatusNotFound, response.CodeFileNotFound, "文件不存在"},
		{"删除草稿：数据库不可用", deleteFileErrors, common.ErrDatabaseUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用"},
		{"删除草稿：兜底文案", deleteFileErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "删除失败"},
		{"发送验证码：目标格式", verifyCodeErrors, common.ErrInvalidRequest, http.StatusBadRequest, response.CodeBadRequest, "目标格式不正确"},
		{"发送验证码：缓存不可用", verifyCodeErrors, common.ErrCacheUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "服务不可用"},
		{"发送验证码：频次提示原文", verifyCodeErrors, errors.New("今日发送次数已达上限"), http.StatusBadRequest, response.CodeBadRequest, "今日发送次数已达上限"},
		{"发送验证码：跳过默认表", verifyCodeErrors, common.ErrPermissionDenied, http.StatusBadRequest, response.CodeBadRequest, "permission denied"},
		{"首次设置密码：数据库不可用仍按 400", setupPasswordErrors, common.ErrDatabaseUnavailable, http.StatusBadRequest, response.CodeBadRequest, "database unavailable"},
		{"首次设置密码：令牌失效原文", setupPasswordErrors, errors.New("invalid or expired registration token"), http.StatusBadRequest, response.CodeBadRequest, "invalid or expired registration token"},
		{"联系方式：用户不存在", updateContactErrors, common.ErrUserNotFound, http.StatusNotFound, response.CodeNotFound, "用户不存在"},
		{"联系方式：手机号或邮箱占用", updateContactErrors, common.ErrAccountAlreadyExists, http.StatusBadRequest, response.CodeBadRequest, "手机号或邮箱已被占用"},
		{"联系方式：参数错误", updateContactErrors, common.ErrInvalidRequest, http.StatusBadRequest, response.CodeBadRequest, "请求参数错误"},
		{"联系方式：权限不足", updateContactErrors, common.ErrPermissionDenied, http.StatusForbidden, response.CodeForbidden, "权限不足"},
		{"管理员授权：管理员不存在", adminAccessErrors, common.ErrUserNotFound, http.StatusNotFound, response.CodeNotFound, "对应管理员不存在"},
		{"管理员授权：不能改超级管理员", adminAccessErrors, common.ErrCannotModifySuper, http.StatusBadRequest, response.CodeBadRequest, "不能修改超级管理员授权"},
		{"院史：参数错误", historyErrors, common.ErrInvalidRequest, http.StatusBadRequest, response.CodeBadRequest, "请求参数不正确"},
		{"院史：校友不存在", historyErrors, common.ErrAlumniNotFound, http.StatusNotFound, response.CodeNotFound, "未找到校友档案"},
		{"院史：内容不存在", historyErrors, common.ErrHistoryContributionNotFound, http.StatusNotFound, response.CodeNotFound, "院史内容不存在"},
		{"院史：状态不允许", historyErrors, common.ErrInvalidHistoryState, http.StatusConflict, response.CodeBadRequest, "投稿当前状态不允许此操作"},
		{"院史：存储不可用", historyErrors, common.ErrStorageUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "storage is unavailable"},
		{"院史：附件类型", historyErrors, common.ErrFileTypeNotAllowed, http.StatusUnsupportedMediaType, response.CodeFileTypeNotAllowed, "仅支持 JPG、PNG、WebP、PDF"},
		{"院史：附件过大", historyErrors, common.ErrFileTooLarge, http.StatusRequestEntityTooLarge, response.CodeFileTooLarge, "附件超过 10 MB 或单次投稿超过 6 个附件"},
		{"审计列表：筛选条件", auditListErrors, common.ErrInvalidRequest, http.StatusBadRequest, response.CodeBadRequest, "操作历史筛选条件不正确"},
		{"审计列表：兜底文案", auditListErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "操作历史加载失败"},
		{"审计详情：记录不存在", auditDetailErrors, common.ErrAuditNotFound, http.StatusNotFound, response.CodeNotFound, "操作记录不存在"},
		{"审计详情：兜底文案", auditDetailErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "操作详情加载失败"},
		{"大屏分布：维度无效", dashboardDistributionErrors, common.ErrInvalidRequest, http.StatusBadRequest, response.CodeBadRequest, "invalid dimension"},
		{"大屏分布：兜底文案", dashboardDistributionErrors, errors.New("boom"), http.StatusInternalServerError, response.CodeInternalError, "internal server error"},
		{"健康检查：Redis 不可用", healthErrors, common.ErrCacheUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "redis is unavailable"},
		{"健康检查：数据库不可用", healthErrors, common.ErrDatabaseUnavailable, http.StatusServiceUnavailable, response.CodeServiceUnavailable, "database is unavailable"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := callAdapter(t, tc.err, tc.profile)
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

func callAdapter(t *testing.T, err error, profile errorProfile) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	respondErrorWith(c, err, profile)
	return rec
}

func assertErrorBody(t *testing.T, rec *httptest.ResponseRecorder, wantStatus, wantCode int, wantMessage string) {
	t.Helper()

	var body response.Body
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败：%v，正文 %q", err, rec.Body.String())
	}
	if rec.Code != wantStatus || body.Code != wantCode || body.Message != wantMessage || body.Data != nil {
		t.Fatalf("响应契约变化：got HTTP %d {%d %q data=%v}，want HTTP %d {%d %q data=<nil>}",
			rec.Code, body.Code, body.Message, body.Data, wantStatus, wantCode, wantMessage)
	}
}
