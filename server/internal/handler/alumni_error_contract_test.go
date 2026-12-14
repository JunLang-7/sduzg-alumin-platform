package handler

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/middleware"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/repository"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/service"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
	"github.com/gin-gonic/gin"
)

// contractAlumniStore 让契约测试按用例返回指定的服务层错误。
type contractAlumniStore struct {
	stubAlumniStore
	listErr       error
	detailErr     error
	deleteErr     error
	enrollmentErr error
}

func (s *contractAlumniStore) List(context.Context, do.AlumniListQuery, visibility.Scope) ([]do.AlumniRecord, int64, error) {
	return nil, 0, s.listErr
}

func (s *contractAlumniStore) GetDetail(context.Context, uint64, visibility.Scope) (*do.AlumniRecord, error) {
	return nil, s.detailErr
}

func (s *contractAlumniStore) Delete(context.Context, uint64, uint64, visibility.Scope) ([]string, error) {
	return nil, s.deleteErr
}

func (s *contractAlumniStore) GetEnrollment(_ context.Context, _, enrollmentID uint64, _ visibility.Scope) (*model.AlumniEnrollment, error) {
	if s.enrollmentErr != nil {
		return nil, s.enrollmentErr
	}
	return &model.AlumniEnrollment{ID: enrollmentID}, nil
}

// contractFileStore 为附件契约测试提供可控的文件元数据。
type contractFileStore struct {
	repository.AlumniFileStore
	record *model.AlumniFile
	err    error
}

func (s *contractFileStore) GetByIDAnyStatus(context.Context, uint64) (*model.AlumniFile, error) {
	return s.record, s.err
}

func contractAccess() *common.AccessContext {
	return &common.AccessContext{
		UserID:      1,
		Role:        common.RoleSuperAdmin,
		Permissions: map[string]bool{common.PermissionAlumniFilesManage: true},
	}
}

func contractRouter(method, path string, access *common.AccessContext, handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Handle(method, path, func(c *gin.Context) {
		if access != nil {
			c.Set(middleware.AccessContextKey, access)
		}
		handler(c)
	})
	return engine
}

func performContractRequest(t *testing.T, engine *gin.Engine, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func newContractAlumniHandler(store *contractAlumniStore) *AlumniHandler {
	return NewAlumniHandler(service.NewAlumniService(store, nil))
}

func newContractFileHandler(alumniStore *contractAlumniStore, fileStore *contractFileStore) *AlumniFileHandler {
	return NewAlumniFileHandler(service.NewAlumniFileService(fileStore, alumniStore, nil, nil))
}

// TestAlumniListErrorContract 锁定列表接口的 HTTP 状态、业务码与文案。
func TestAlumniListErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		status  int
		code    int
		message string
	}{
		{"权限不足", common.ErrPermissionDenied, http.StatusForbidden, 40300, "权限不足"},
		{"数据库不可用", common.ErrDatabaseUnavailable, http.StatusServiceUnavailable, 50300, "database is unavailable"},
		{"未登记错误", errors.New("secret internal failure"), http.StatusInternalServerError, 50000, "internal server error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newContractAlumniHandler(&contractAlumniStore{listErr: tc.err})
			engine := contractRouter(http.MethodGet, "/alumni", contractAccess(), h.List)
			rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodGet, "/alumni", nil))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
			if strings.Contains(rec.Body.String(), "secret") {
				t.Fatalf("响应泄露了内部错误：%s", rec.Body.String())
			}
		})
	}
}

// TestAlumniDetailErrorContract 锁定详情接口的既有契约。
func TestAlumniDetailErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		status  int
		code    int
		message string
	}{
		{"档案不存在", common.ErrAlumniNotFound, http.StatusNotFound, 40400, "对应校友不存在"},
		{"多段学籍", common.ErrAlumniMultiEnrollment, http.StatusConflict, 40900, "该校友档案暂不支持整人删除"},
		{"数据库不可用", common.ErrDatabaseUnavailable, http.StatusServiceUnavailable, 50300, "database is unavailable"},
		{"未登记错误", errors.New("secret internal failure"), http.StatusInternalServerError, 50000, "internal server error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newContractAlumniHandler(&contractAlumniStore{detailErr: tc.err})
			engine := contractRouter(http.MethodGet, "/alumni/:id", contractAccess(), h.Detail)
			rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodGet, "/alumni/42", nil))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestAlumniDeleteErrorContract 锁定删除接口的既有契约。
func TestAlumniDeleteErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		status  int
		code    int
		message string
	}{
		{"存在无权维护的历史学籍", common.ErrAlumniHiddenEnrollment, http.StatusConflict, 40900, "存在无权维护的历史学籍，无法整人删除"},
		{"档案不存在", common.ErrAlumniNotFound, http.StatusNotFound, 40400, "对应校友不存在"},
		{"未登记错误", errors.New("delete failed"), http.StatusInternalServerError, 50000, "internal server error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newContractAlumniHandler(&contractAlumniStore{deleteErr: tc.err})
			engine := contractRouter(http.MethodDelete, "/admin/alumni/:id", contractAccess(), h.Delete)
			rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodDelete, "/admin/alumni/42", nil))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestAlumniImportErrorContract 锁定导入接口的关键错误文案。
func TestAlumniImportErrorContract(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		content  string
		status   int
		code     int
		message  string
	}{
		{
			name:     "文件格式不正确",
			filename: "broken.txt",
			content:  "this is not a spreadsheet",
			status:   http.StatusBadRequest,
			code:     40000,
			message:  "文件格式不正确，请使用导出的模板文件",
		},
		{
			name:     "表头不正确",
			filename: "alumni.csv",
			content:  "foo,bar\n1,2\n",
			status:   http.StatusBadRequest,
			code:     40000,
			message:  "表头不正确，应使用当前 17 列模板；15 列通用模板和 16 列含所属领域历史模板仍可导入",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newContractAlumniHandler(&contractAlumniStore{})
			engine := contractRouter(http.MethodPost, "/admin/alumni/import", contractAccess(), h.Import)
			rec := performContractRequest(t, engine, importContractRequest(t, tc.filename, tc.content))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestAlumniFileUploadErrorContract 锁定上传地址接口的关键错误。
func TestAlumniFileUploadErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		store   *contractAlumniStore
		status  int
		code    int
		message string
	}{
		{
			name:    "文件类型不支持",
			body:    `{"file_type":"degree_archive","original_name":"a.txt","mime_type":"text/plain"}`,
			store:   &contractAlumniStore{},
			status:  http.StatusUnsupportedMediaType,
			code:    41500,
			message: "不支持的文件类型，仅允许 PDF、Word、JPG、PNG",
		},
		{
			name:    "学籍不存在",
			body:    `{"file_type":"degree_archive","original_name":"a.pdf","mime_type":"application/pdf"}`,
			store:   &contractAlumniStore{},
			status:  http.StatusNotFound,
			code:    40400,
			message: "对应校友或学籍不存在",
		},
		{
			name:    "数据库不可用",
			body:    `{"file_type":"degree_archive","original_name":"a.pdf","mime_type":"application/pdf"}`,
			store:   &contractAlumniStore{},
			status:  http.StatusServiceUnavailable,
			code:    50300,
			message: "数据库服务不可用",
		},
		{
			name:    "未登记错误",
			body:    `{"file_type":"degree_archive","original_name":"a.pdf","mime_type":"application/pdf"}`,
			store:   &contractAlumniStore{},
			status:  http.StatusInternalServerError,
			code:    50000,
			message: "文件上传失败",
		},
	}

	// 通过 GetEnrollment 控制 service 返回的错误；文件类型用例在前置校验即返回。
	cases[1].store.enrollmentErr = common.ErrEnrollmentNotFound
	cases[2].store.enrollmentErr = common.ErrDatabaseUnavailable
	cases[3].store.enrollmentErr = errors.New("dial object storage: secret")

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newContractFileHandler(tc.store, &contractFileStore{})
			engine := contractRouter(http.MethodPost, "/admin/alumni/:id/enrollments/:enrollmentId/files/upload-url", contractAccess(), h.RequestUpload)
			req := httptest.NewRequest(http.MethodPost, "/admin/alumni/9/enrollments/11/files/upload-url", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := performContractRequest(t, engine, req)
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
			if strings.Contains(rec.Body.String(), "secret") {
				t.Fatalf("响应泄露了内部错误：%s", rec.Body.String())
			}
		})
	}
}

// TestAlumniFileDownloadErrorContract 锁定下载地址接口的既有契约。
func TestAlumniFileDownloadErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		store   *contractAlumniStore
		status  int
		code    int
		message string
	}{
		{"学籍不存在按文件不存在处理", &contractAlumniStore{enrollmentErr: common.ErrEnrollmentNotFound}, http.StatusNotFound, 40401, "文件不存在"},
		{"校友不存在按文件不存在处理", &contractAlumniStore{enrollmentErr: common.ErrAlumniNotFound}, http.StatusNotFound, 40401, "文件不存在"},
		{"数据库不可用", &contractAlumniStore{enrollmentErr: common.ErrDatabaseUnavailable}, http.StatusServiceUnavailable, 50300, "数据库服务不可用"},
		{"未登记错误", &contractAlumniStore{enrollmentErr: errors.New("presign failed")}, http.StatusInternalServerError, 50000, "获取下载链接失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newContractFileHandler(tc.store, &contractFileStore{})
			engine := contractRouter(http.MethodGet, "/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId/download", contractAccess(), h.DownloadURL)
			rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodGet, "/admin/alumni/9/enrollments/11/files/13/download", nil))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestAlumniFileDeleteErrorContract 锁定删除草稿接口的既有契约。
func TestAlumniFileDeleteErrorContract(t *testing.T) {
	t.Run("非草稿文件", func(t *testing.T) {
		enrollmentID := uint64(11)
		operatorID := uint64(1)
		alumniStore := &contractAlumniStore{}
		fileStore := &contractFileStore{record: &model.AlumniFile{
			EnrollmentID: &enrollmentID,
			Status:       common.FileStatusActive,
			UploadedBy:   &operatorID,
		}}
		h := newContractFileHandler(alumniStore, fileStore)
		engine := contractRouter(http.MethodDelete, "/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId", contractAccess(), h.Delete)
		rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodDelete, "/admin/alumni/9/enrollments/11/files/13", nil))
		assertErrorBody(t, rec, http.StatusConflict, 40900, "正式附件需通过保存全部修改移除")
	})

	t.Run("文件不存在", func(t *testing.T) {
		h := newContractFileHandler(&contractAlumniStore{enrollmentErr: common.ErrEnrollmentNotFound}, &contractFileStore{})
		engine := contractRouter(http.MethodDelete, "/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId", contractAccess(), h.Delete)
		rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodDelete, "/admin/alumni/9/enrollments/11/files/13", nil))
		assertErrorBody(t, rec, http.StatusNotFound, 40401, "文件不存在")
	})

	t.Run("未登记错误", func(t *testing.T) {
		h := newContractFileHandler(&contractAlumniStore{enrollmentErr: errors.New("boom")}, &contractFileStore{})
		engine := contractRouter(http.MethodDelete, "/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId", contractAccess(), h.Delete)
		rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodDelete, "/admin/alumni/9/enrollments/11/files/13", nil))
		assertErrorBody(t, rec, http.StatusInternalServerError, 50000, "删除失败")
	})
}

// TestAlumniFileListErrorContract 锁定文件列表接口把校友/学籍/文件缺失合并为同一 404 的行为。
func TestAlumniFileListErrorContract(t *testing.T) {
	cases := []struct {
		name    string
		store   *contractAlumniStore
		status  int
		code    int
		message string
	}{
		{"校友不存在", &contractAlumniStore{detailErr: common.ErrAlumniNotFound}, http.StatusNotFound, 40400, "对应校友、学籍或文件不存在"},
		{"未登记错误", &contractAlumniStore{detailErr: errors.New("boom")}, http.StatusInternalServerError, 50000, "获取文件列表失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newContractFileHandler(tc.store, &contractFileStore{})
			engine := contractRouter(http.MethodGet, "/admin/alumni/:id/files", contractAccess(), h.ListFiles)
			rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodGet, "/admin/alumni/9/files", nil))
			assertErrorBody(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

// TestAlumniFileConfirmErrorContract 锁定确认上传接口的既有契约。
func TestAlumniFileConfirmErrorContract(t *testing.T) {
	t.Run("学籍不存在", func(t *testing.T) {
		h := newContractFileHandler(&contractAlumniStore{enrollmentErr: common.ErrEnrollmentNotFound}, &contractFileStore{})
		engine := contractRouter(http.MethodPost, "/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId/confirm", contractAccess(), h.ConfirmUpload)
		rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodPost, "/admin/alumni/9/enrollments/11/files/13/confirm", nil))
		assertErrorBody(t, rec, http.StatusNotFound, 40400, "对应校友或学籍不存在")
	})

	t.Run("文件记录不存在", func(t *testing.T) {
		h := newContractFileHandler(&contractAlumniStore{}, &contractFileStore{err: common.ErrFileNotFound})
		engine := contractRouter(http.MethodPost, "/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId/confirm", contractAccess(), h.ConfirmUpload)
		rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodPost, "/admin/alumni/9/enrollments/11/files/13/confirm", nil))
		assertErrorBody(t, rec, http.StatusNotFound, 40401, "文件记录不存在或未完成上传")
	})

	t.Run("未登记错误", func(t *testing.T) {
		h := newContractFileHandler(&contractAlumniStore{}, &contractFileStore{err: errors.New("boom")})
		engine := contractRouter(http.MethodPost, "/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId/confirm", contractAccess(), h.ConfirmUpload)
		rec := performContractRequest(t, engine, httptest.NewRequest(http.MethodPost, "/admin/alumni/9/enrollments/11/files/13/confirm", nil))
		assertErrorBody(t, rec, http.StatusInternalServerError, 50000, "确认上传失败")
	})
}

// importContractRequest 构造导入接口的 multipart 请求。
func importContractRequest(t *testing.T, filename, content string) *http.Request {
	t.Helper()

	body := &bytes.Buffer{}
	body.WriteString("--boundary\r\n")
	body.WriteString("Content-Disposition: form-data; name=\"data_domain_id\"\r\n\r\n")
	body.WriteString("1\r\n")
	body.WriteString("--boundary\r\n")
	body.WriteString("Content-Disposition: form-data; name=\"file\"; filename=\"")
	body.WriteString(filename)
	body.WriteString("\"\r\n")
	body.WriteString("Content-Type: application/octet-stream\r\n\r\n")
	body.WriteString(content)
	body.WriteString("\r\n--boundary--\r\n")

	req := httptest.NewRequest(http.MethodPost, "/admin/alumni/import", body)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=boundary")
	return req
}
