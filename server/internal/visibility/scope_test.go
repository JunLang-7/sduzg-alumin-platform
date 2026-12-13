package visibility

import (
	"errors"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
)

func uint64Pointer(value uint64) *uint64 {
	return &value
}

func TestZeroValueAndEmptyInputAreNone(t *testing.T) {
	var zero Scope
	if !zero.IsNone() || zero.IsAll() || zero.Allows(1) {
		t.Fatalf("zero Scope = %+v, want None", zero)
	}
	if !Of(nil).IsNone() || !Of([]uint64{0}).IsNone() {
		t.Fatal("Of with no usable ids should be None")
	}
}

func TestOfNormalizesDuplicateAndZeroIDs(t *testing.T) {
	scope := Of([]uint64{2, 0, 2, 7})
	if scope.IsNone() || scope.IsAll() {
		t.Fatalf("Of returned %+v", scope)
	}
	if !scope.Allows(2) || !scope.Allows(7) {
		t.Fatal("assigned domains should be allowed")
	}
	if scope.Allows(0) || scope.Allows(3) {
		t.Fatal("zero or unassigned domains must not be allowed")
	}
}

func TestFromFollowsRoleRules(t *testing.T) {
	alumniID := uint64(9)
	cases := []struct {
		name   string
		access common.AccessContext
		all    bool
		none   bool
	}{
		{"super admin", common.AccessContext{Role: common.RoleSuperAdmin}, true, false},
		{"admin with domains", common.AccessContext{Role: common.RoleAdmin, DomainIDs: []uint64{1, 2}}, false, false},
		{"admin without domains", common.AccessContext{Role: common.RoleAdmin}, false, true},
		{"alumni", common.AccessContext{Role: common.RoleAlumni, AlumniID: &alumniID}, true, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			scope := From(testCase.access)
			if scope.IsAll() != testCase.all || scope.IsNone() != testCase.none {
				t.Fatalf("From() = %+v, want all=%v none=%v", scope, testCase.all, testCase.none)
			}
		})
	}
}

func TestNarrowRejectsDomainsOutsideScope(t *testing.T) {
	scope := Of([]uint64{3})

	narrowed, err := scope.Narrow(uint64Pointer(3))
	if err != nil {
		t.Fatalf("Narrow(3) error = %v", err)
	}
	if !narrowed.Allows(3) || narrowed.Allows(4) {
		t.Fatalf("Narrow(3) = %+v", narrowed)
	}

	unchanged, err := scope.Narrow(nil)
	if err != nil || !unchanged.Allows(3) {
		t.Fatalf("Narrow(nil) = %+v, %v", unchanged, err)
	}

	if _, err := scope.Narrow(uint64Pointer(4)); !errors.Is(err, common.ErrPermissionDenied) {
		t.Fatalf("Narrow(4) error = %v, want ErrPermissionDenied", err)
	}
	if _, err := None().Narrow(nil); err != nil {
		t.Fatalf("Narrow(nil) on None error = %v", err)
	}
}

func TestTargetResolvesWriteDomain(t *testing.T) {
	cases := []struct {
		name     string
		scope    Scope
		request  *uint64
		wantID   uint64
		wantAuto bool
		wantErr  error
	}{
		{"single domain auto", Of([]uint64{5}), nil, 5, true, nil},
		{"single domain explicit", Of([]uint64{5}), uint64Pointer(5), 5, false, nil},
		{"single domain explicit zero", Of([]uint64{5}), uint64Pointer(0), 5, true, nil},
		{"single domain cross", Of([]uint64{5}), uint64Pointer(6), 0, false, common.ErrPermissionDenied},
		{"multi domain unresolved", Of([]uint64{5, 6}), nil, 0, false, nil},
		{"multi domain explicit", Of([]uint64{5, 6}), uint64Pointer(6), 6, false, nil},
		{"multi domain cross", Of([]uint64{5, 6}), uint64Pointer(7), 0, false, common.ErrPermissionDenied},
		{"no domain", None(), nil, 0, false, common.ErrPermissionDenied},
		{"unrestricted unresolved", All(), nil, 0, false, nil},
		{"unrestricted explicit", All(), uint64Pointer(8), 8, false, nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			id, auto, err := testCase.scope.Target(testCase.request)
			if !errors.Is(err, testCase.wantErr) {
				t.Fatalf("Target() error = %v, want %v", err, testCase.wantErr)
			}
			if id != testCase.wantID || auto != testCase.wantAuto {
				t.Fatalf("Target() = (%d, %v), want (%d, %v)", id, auto, testCase.wantID, testCase.wantAuto)
			}
		})
	}
}
