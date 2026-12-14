package handler

import (
	"errors"
	"net/http"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/response"
	"github.com/gin-gonic/gin"
)

// errorMapping 是一次业务错误对外的 HTTP 契约：状态码、业务码与文案。
type errorMapping struct {
	Status  int
	Code    int
	Message string
}

// errorRule 把业务错误与 HTTP 契约绑定。使用切片而非 map，保证匹配顺序稳定、
// 便于逐项断言，也避免同一错误登记两次。
type errorRule struct {
	Err     error
	Mapping errorMapping
}

// errorProfile 描述单个接口（族）对默认错误表的补充。
//
// Fallback 是未登记错误的兜底文案，为空时使用 internalServerMessage；
// FallbackStatus 与 FallbackCode 覆盖兜底响应的 HTTP 状态与业务码，零值保持 500 与 50000；
// FallbackFromError 让兜底文案取错误原文，仅用于历史上直接返回业务提示的接口；
// Passthrough 跳过默认错误表，只使用 Overrides 与兜底；
// Overrides 只用于保留同一业务错误在不同接口既有的不同返回，统一前不得新增。
type errorProfile struct {
	Fallback          string
	FallbackStatus    int
	FallbackCode      int
	FallbackFromError bool
	Passthrough       bool
	Overrides         []errorRule
}

const internalServerMessage = "internal server error"

// errorTable 是全站业务错误的默认映射表。
// 新增业务错误时在这里登记一次，handler 不再写 errors.Is 分支。
var errorTable = []errorRule{
	{Err: common.ErrPermissionDenied, Mapping: mapping(http.StatusForbidden, response.CodeForbidden, "权限不足")},
	{Err: common.ErrDatabaseUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "database is unavailable")},
	{Err: common.ErrCacheUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "服务不可用")},
	{Err: common.ErrStorageUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "存储服务不可用")},
	{Err: common.ErrDataDomainUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据域不可用")},

	{Err: common.ErrAlumniNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应校友不存在")},
	{Err: common.ErrEnrollmentNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应学籍不存在或不在可维护范围")},
	{Err: common.ErrFileNotFound, Mapping: mapping(http.StatusNotFound, response.CodeFileNotFound, "文件不存在")},
	{Err: common.ErrAuditNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "操作记录不存在")},
	{Err: common.ErrHistoryEntryNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "院史内容不存在")},
	{Err: common.ErrHistoryContributionNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "院史内容不存在")},
	{Err: common.ErrHistoryAttachmentNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "院史内容不存在")},

	{Err: common.ErrUserNotFound, Mapping: mapping(http.StatusUnauthorized, response.CodeUnauthorized, "unauthorized")},
	{Err: common.ErrAccountDisabled, Mapping: mapping(http.StatusForbidden, response.CodeForbidden, "account is disabled")},
	{Err: common.ErrAlumniProfileUnbound, Mapping: mapping(http.StatusForbidden, response.CodeForbidden, "当前账号未绑定校友档案")},

	{Err: common.ErrInvalidCredentials, Mapping: mapping(http.StatusUnauthorized, response.CodeUnauthorized, "用户名或密码错误")},
	{Err: common.ErrAlumniNotMatch, Mapping: mapping(http.StatusUnauthorized, response.CodeUnauthorized, "未找到匹配的校友信息")},
	{Err: common.ErrAccountLocked, Mapping: mapping(http.StatusTooManyRequests, response.CodeTooManyRequests, "账号已临时锁定，请稍后再试")},
	{Err: common.ErrRateLimited, Mapping: mapping(http.StatusTooManyRequests, response.CodeTooManyRequests, "操作过于频繁，请稍后再试")},
	{Err: common.ErrInvalidAccountRole, Mapping: mapping(http.StatusForbidden, response.CodeForbidden, "账号角色无效，请联系管理员")},

	{Err: common.ErrInvalidRequest, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "invalid request")},
	{Err: common.ErrInvalidAccountFormat, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "账号须为 4-32 位，以字母开头，仅可包含字母、数字、下划线和连字符")},
	{Err: common.ErrInvalidMobileFormat, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "手机号格式不正确")},
	{Err: common.ErrAccountAlreadyExists, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "账号已存在")},
	{Err: common.ErrCannotModifySuper, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "不能修改超级管理员授权")},
	{Err: common.ErrCannotDeleteSelf, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "不能删除自己")},
	{Err: common.ErrCannotDeleteSuper, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "不能删除超级管理员账号")},
	{Err: common.ErrCodeInvalid, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "验证码错误")},
	{Err: common.ErrCodeExpired, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "验证码已过期")},
	{Err: common.ErrCodeConsumed, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "验证码已被使用")},
	{Err: common.ErrInvalidTrainingLevel, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "培养层次无效")},
	{Err: common.ErrEnrollmentCategoryMismatch, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "培养层次与培养类别不匹配")},
	{Err: common.ErrInvalidDataDomain, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "数据域无效")},
	{Err: common.ErrImportInvalidHeader, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "表头不正确，应使用当前 17 列模板；15 列通用模板和 16 列含所属领域历史模板仍可导入")},
	{Err: common.ErrImportNoDataRows, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "文件里没有可导入的数据行（只有表头或空白行）")},
	{Err: common.ErrImportDomainRequired, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "未指定培养类别：请在导入时选择目标培养类别，或使用含“所属领域”列的模板")},
	{Err: common.ErrImportRowLimit, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "单次最多导入 20000 条数据，请拆分文件后重试")},

	{Err: common.ErrVersionConflict, Mapping: mapping(http.StatusConflict, response.CodeConflict, "数据已被其他管理员修改，请重新加载后再保存")},
	{Err: common.ErrLastEnrollment, Mapping: mapping(http.StatusConflict, response.CodeConflict, "至少保留一段有效学籍")},
	{Err: common.ErrAlumniMultiEnrollment, Mapping: mapping(http.StatusConflict, response.CodeConflict, "该校友档案暂不支持整人删除")},
	{Err: common.ErrAlumniHiddenEnrollment, Mapping: mapping(http.StatusConflict, response.CodeConflict, "存在无权维护的历史学籍，无法整人删除")},
	{Err: common.ErrFileNotDraft, Mapping: mapping(http.StatusConflict, response.CodeConflict, "正式附件需通过保存全部修改移除")},
	{Err: common.ErrInvalidHistoryState, Mapping: mapping(http.StatusConflict, response.CodeBadRequest, "投稿当前状态不允许此操作")},

	{Err: common.ErrFileTooLarge, Mapping: mapping(http.StatusRequestEntityTooLarge, response.CodeFileTooLarge, "文件大小超过限制（最大 50MB）")},
	{Err: common.ErrFileTypeNotAllowed, Mapping: mapping(http.StatusUnsupportedMediaType, response.CodeFileTypeNotAllowed, "不支持的文件类型，仅允许 PDF、Word、JPG、PNG")},
}

var (
	// createAlumniErrors 保留新增接口对培养层次错误的既有长文案。
	createAlumniErrors = errorProfile{
		Overrides: []errorRule{
			{Err: common.ErrInvalidTrainingLevel, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "培养层次无效，请选择本科、硕士或博士")},
		},
	}

	// updateAlumniErrors 保留编辑接口对目标培养类别与文件归属的既有文案。
	updateAlumniErrors = errorProfile{
		Overrides: []errorRule{
			{Err: common.ErrInvalidDataDomain, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "目标培养类别不可用")},
			{Err: common.ErrFileNotFound, Mapping: mapping(http.StatusNotFound, response.CodeFileNotFound, "文件不存在或不属于该学籍")},
		},
	}

	// importAlumniErrors 保留导入接口的兜底文案与文件格式提示。
	importAlumniErrors = errorProfile{
		Fallback: "服务器内部错误",
		Overrides: []errorRule{
			{Err: common.ErrInvalidRequest, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "文件格式不正确，请使用导出的模板文件")},
		},
	}

	// exportTemplateErrors 保留模板生成失败时的专属兜底文案。
	exportTemplateErrors = errorProfile{Fallback: "导出模板生成失败"}

	// selfAlumniErrors 保留本人资料接口对非校友账号的专属提示。
	selfAlumniErrors = errorProfile{
		Overrides: []errorRule{
			{Err: common.ErrPermissionDenied, Mapping: mapping(http.StatusForbidden, response.CodeForbidden, "仅校友账号可访问本人资料")},
		},
	}

	// uploadFileErrors 保留上传接口的兜底文案与“校友或学籍”合并文案。
	uploadFileErrors = errorProfile{
		Fallback: "文件上传失败",
		Overrides: []errorRule{
			{Err: common.ErrDatabaseUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用")},
			{Err: common.ErrAlumniNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应校友或学籍不存在")},
			{Err: common.ErrEnrollmentNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应校友或学籍不存在")},
		},
	}

	// confirmUploadErrors 保留确认上传接口的兜底文案与未完成上传提示。
	confirmUploadErrors = errorProfile{
		Fallback: "确认上传失败",
		Overrides: []errorRule{
			{Err: common.ErrDatabaseUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用")},
			{Err: common.ErrAlumniNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应校友或学籍不存在")},
			{Err: common.ErrEnrollmentNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应校友或学籍不存在")},
			{Err: common.ErrFileNotFound, Mapping: mapping(http.StatusNotFound, response.CodeFileNotFound, "文件记录不存在或未完成上传")},
		},
	}

	// listFilesErrors 保留列表接口把校友、学籍、文件缺失合并为同一 404 的既有行为。
	listFilesErrors = errorProfile{
		Fallback: "获取文件列表失败",
		Overrides: []errorRule{
			{Err: common.ErrDatabaseUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用")},
			{Err: common.ErrAlumniNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应校友、学籍或文件不存在")},
			{Err: common.ErrEnrollmentNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应校友、学籍或文件不存在")},
			{Err: common.ErrFileNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应校友、学籍或文件不存在")},
		},
	}

	// downloadFileErrors 保留下载接口把校友、学籍缺失统一呈现为文件不存在的既有行为。
	downloadFileErrors = errorProfile{
		Fallback: "获取下载链接失败",
		Overrides: []errorRule{
			{Err: common.ErrDatabaseUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用")},
			{Err: common.ErrAlumniNotFound, Mapping: mapping(http.StatusNotFound, response.CodeFileNotFound, "文件不存在")},
			{Err: common.ErrEnrollmentNotFound, Mapping: mapping(http.StatusNotFound, response.CodeFileNotFound, "文件不存在")},
		},
	}

	// deleteFileErrors 保留删除草稿接口把校友、学籍缺失统一呈现为文件不存在的既有行为。
	deleteFileErrors = errorProfile{
		Fallback: "删除失败",
		Overrides: []errorRule{
			{Err: common.ErrDatabaseUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "数据库服务不可用")},
			{Err: common.ErrAlumniNotFound, Mapping: mapping(http.StatusNotFound, response.CodeFileNotFound, "文件不存在")},
			{Err: common.ErrEnrollmentNotFound, Mapping: mapping(http.StatusNotFound, response.CodeFileNotFound, "文件不存在")},
		},
	}

	// verifyCodeErrors 保留发送验证码接口把频次限制作为 400 业务提示返回的既有行为。
	verifyCodeErrors = errorProfile{
		FallbackStatus:    http.StatusBadRequest,
		FallbackCode:      response.CodeBadRequest,
		FallbackFromError: true,
		Passthrough:       true,
		Overrides: []errorRule{
			{Err: common.ErrInvalidRequest, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "目标格式不正确")},
			{Err: common.ErrCacheUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "服务不可用")},
		},
	}

	// setupPasswordErrors 保留首次设置密码接口把全部失败列为 400 并返回错误原文的既有行为。
	setupPasswordErrors = errorProfile{
		FallbackStatus:    http.StatusBadRequest,
		FallbackCode:      response.CodeBadRequest,
		FallbackFromError: true,
		Passthrough:       true,
	}

	// updateContactErrors 保留本人联系方式接口对用户不存在、占用与参数错误的既有文案。
	updateContactErrors = errorProfile{
		Overrides: []errorRule{
			{Err: common.ErrUserNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "用户不存在")},
			{Err: common.ErrAccountAlreadyExists, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "手机号或邮箱已被占用")},
			{Err: common.ErrInvalidRequest, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "请求参数错误")},
		},
	}

	// adminAccessErrors 保留管理员授权接口把用户缺失呈现为管理员不存在的既有文案。
	adminAccessErrors = errorProfile{
		Overrides: []errorRule{
			{Err: common.ErrUserNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "对应管理员不存在")},
		},
	}

	// historyErrors 保留院史接口对参数、校友、存储与附件的既有文案。
	historyErrors = errorProfile{
		Overrides: []errorRule{
			{Err: common.ErrInvalidRequest, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "请求参数不正确")},
			{Err: common.ErrAlumniNotFound, Mapping: mapping(http.StatusNotFound, response.CodeNotFound, "未找到校友档案")},
			{Err: common.ErrStorageUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "storage is unavailable")},
			{Err: common.ErrFileTypeNotAllowed, Mapping: mapping(http.StatusUnsupportedMediaType, response.CodeFileTypeNotAllowed, "仅支持 JPG、PNG、WebP、PDF")},
			{Err: common.ErrFileTooLarge, Mapping: mapping(http.StatusRequestEntityTooLarge, response.CodeFileTooLarge, "附件超过 10 MB 或单次投稿超过 6 个附件")},
		},
	}

	// auditListErrors 保留操作历史列表的筛选提示与兜底文案。
	auditListErrors = errorProfile{
		Fallback: "操作历史加载失败",
		Overrides: []errorRule{
			{Err: common.ErrInvalidRequest, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "操作历史筛选条件不正确")},
		},
	}

	// auditDetailErrors 保留操作详情加载失败时的专属兜底文案。
	auditDetailErrors = errorProfile{Fallback: "操作详情加载失败"}

	// dashboardDistributionErrors 保留校友分布接口对维度的既有提示。
	dashboardDistributionErrors = errorProfile{
		Overrides: []errorRule{
			{Err: common.ErrInvalidRequest, Mapping: mapping(http.StatusBadRequest, response.CodeBadRequest, "invalid dimension")},
		},
	}

	// healthErrors 保留健康检查对 Redis 不可用的既有文案。
	healthErrors = errorProfile{
		Overrides: []errorRule{
			{Err: common.ErrCacheUnavailable, Mapping: mapping(http.StatusServiceUnavailable, response.CodeServiceUnavailable, "redis is unavailable")},
		},
	}
)

// mapping 收敛错误契约的构造，避免表项里重复写字段名。
func mapping(status, code int, message string) errorMapping {
	return errorMapping{Status: status, Code: code, Message: message}
}

// respondError 用默认错误表翻译业务错误。
func respondError(c *gin.Context, err error) {
	respondErrorWith(c, err, errorProfile{})
}

// respondErrorWith 用接口级 profile 翻译业务错误：先查 profile 覆盖，再查总表。
// 未登记的错误默认返回 500，且只返回兜底文案，不把错误文本写进响应。
func respondErrorWith(c *gin.Context, err error, profile errorProfile) {
	if mapping, ok := lookupError(profile.Overrides, err); ok {
		response.Fail(c, mapping.Status, mapping.Code, mapping.Message)
		return
	}
	if !profile.Passthrough {
		if mapping, ok := lookupError(errorTable, err); ok {
			response.Fail(c, mapping.Status, mapping.Code, mapping.Message)
			return
		}
	}

	message := profile.Fallback
	if profile.FallbackFromError && err != nil {
		message = err.Error()
	}
	if message == "" {
		message = internalServerMessage
	}
	status := profile.FallbackStatus
	if status == 0 {
		status = http.StatusInternalServerError
	}
	code := profile.FallbackCode
	if code == 0 {
		code = response.CodeInternalError
	}
	response.Fail(c, status, code, message)
}

// lookupError 按登记顺序匹配业务错误，支持被 %w 包装的错误。
func lookupError(rules []errorRule, err error) (errorMapping, bool) {
	for _, rule := range rules {
		if errors.Is(err, rule.Err) {
			return rule.Mapping, true
		}
	}
	return errorMapping{}, false
}
