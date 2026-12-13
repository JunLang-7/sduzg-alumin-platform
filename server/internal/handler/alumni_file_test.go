package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/middleware"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/repository"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/response"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/service"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
	"github.com/gin-gonic/gin"
)

type downloadEnrollmentStore struct {
	repository.AlumniStore
}

func (downloadEnrollmentStore) GetEnrollment(context.Context, uint64, uint64, visibility.Scope) (*model.AlumniEnrollment, error) {
	return nil, common.ErrEnrollmentNotFound
}

func TestAlumniFileDownloadAccessErrors(t *testing.T) {
	h := NewAlumniFileHandler(service.NewAlumniFileService(nil, downloadEnrollmentStore{}, nil, nil))
	tests := []struct {
		name       string
		access     *common.AccessContext
		wantStatus int
		wantCode   int
	}{
		{"unauthenticated", nil, http.StatusUnauthorized, response.CodeUnauthorized},
		{"without file permission", &common.AccessContext{Role: common.RoleAdmin}, http.StatusForbidden, response.CodeForbidden},
		{
			"without visible domain",
			&common.AccessContext{Role: common.RoleAdmin, Permissions: map[string]bool{common.PermissionAlumniFilesManage: true}},
			http.StatusNotFound,
			response.CodeFileNotFound,
		},
		{
			"outside visible domain",
			&common.AccessContext{
				Role:        common.RoleAdmin,
				DomainIDs:   []uint64{2},
				Permissions: map[string]bool{common.PermissionAlumniFilesManage: true},
			},
			http.StatusNotFound,
			response.CodeFileNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := gin.New()
			router.GET("/admin/alumni/:id/enrollments/:enrollmentId/files/:fileId/download", func(c *gin.Context) {
				if tt.access != nil {
					c.Set(middleware.AccessContextKey, tt.access)
				}
				h.DownloadURL(c)
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/admin/alumni/9/enrollments/11/files/13/download", nil)
			router.ServeHTTP(rec, req)

			var body response.Body
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if rec.Code != tt.wantStatus || body.Code != tt.wantCode || body.Data != nil {
				t.Fatalf("got HTTP %d, body %s; want HTTP %d, code %d and no data", rec.Code, rec.Body, tt.wantStatus, tt.wantCode)
			}
		})
	}
}
