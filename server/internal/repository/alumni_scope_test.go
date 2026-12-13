package repository

import (
	"strings"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
)

func TestEnrollmentFilterSQLAppliesScope(t *testing.T) {
	condition, args := enrollmentFilterSQL(do.AlumniListQuery{}, "e", false, visibility.Of([]uint64{2, 3}))
	if !strings.Contains(condition, "e.data_domain_id IN (?,?)") {
		t.Fatalf("restricted scope condition = %q, want data domain IN clause", condition)
	}
	if len(args) != 3 || args[0] != common.AlumniStatusActive || args[1] != uint64(2) || args[2] != uint64(3) {
		t.Fatalf("restricted scope args = %v", args)
	}

	condition, args = enrollmentFilterSQL(do.AlumniListQuery{}, "e", false, visibility.All())
	if strings.Contains(condition, "data_domain_id") {
		t.Fatalf("unrestricted scope must not filter data domains: %q", condition)
	}
	if len(args) != 1 || args[0] != common.AlumniStatusActive {
		t.Fatalf("unrestricted scope args = %v", args)
	}
}
