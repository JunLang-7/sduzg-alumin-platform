package visibility

import (
	"reflect"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/dto"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
)

// sensitiveFields 是屏蔽器声明会清空的字段；新增敏感字段必须同时进这里和 Mask* 方法。
var sensitiveFields = []string{"Mobile", "Email", "WorkUnit", "Position", "MailingAddress"}

// publicProfileFields 是同样是 *string 但允许所有人看到的档案字段。
var publicProfileFields = []string{"Gender", "Industry"}

func stringPointer(value string) *string {
	return &value
}

func populatedDetail() dto.AlumniDetail {
	return dto.AlumniDetail{
		ID:             7,
		Gender:         stringPointer("female"),
		Industry:       stringPointer("education"),
		Mobile:         stringPointer("13800000000"),
		Email:          stringPointer("alumni@example.com"),
		WorkUnit:       stringPointer("unit"),
		Position:       stringPointer("position"),
		MailingAddress: stringPointer("address"),
	}
}

func TestMaskDetailClearsSensitiveFieldsOnly(t *testing.T) {
	detail := populatedDetail()

	NewRedactor(common.AccessContext{}).MaskDetail(&detail, 8)

	for _, name := range sensitiveFields {
		if value := reflect.ValueOf(detail).FieldByName(name); !value.IsNil() {
			t.Fatalf("%s should be masked for another viewer", name)
		}
	}
	if detail.Gender == nil || detail.Industry == nil {
		t.Fatal("public fields should not be masked")
	}
}

func TestMaskDetailAllowsSelfAndPermissionHolder(t *testing.T) {
	selfID := uint64(7)
	self := populatedDetail()
	NewRedactor(common.AccessContext{AlumniID: &selfID}).MaskDetail(&self, 7)
	if self.Mobile == nil {
		t.Fatal("viewer should see own sensitive fields")
	}

	other := populatedDetail()
	NewRedactor(common.AccessContext{AlumniID: &selfID}).MaskDetail(&other, 8)
	if other.Mobile != nil {
		t.Fatal("viewer must not see another alumni's sensitive fields")
	}

	privileged := populatedDetail()
	reader := NewRedactor(common.AccessContext{Permissions: map[string]bool{common.PermissionAlumniSensitiveRead: true}})
	reader.MaskDetail(&privileged, 8)
	if privileged.Mobile == nil {
		t.Fatal("sensitive read permission should keep sensitive fields")
	}
}

func TestMaskListIgnoresSelfException(t *testing.T) {
	selfID := uint64(1)
	items := []dto.AlumniListItem{{
		ID:       1,
		Gender:   stringPointer("male"),
		Mobile:   stringPointer("13800000000"),
		Email:    stringPointer("alumni@example.com"),
		WorkUnit: stringPointer("unit"),
		Position: stringPointer("position"),
	}}

	NewRedactor(common.AccessContext{AlumniID: &selfID}).MaskList(items)

	if items[0].Mobile != nil || items[0].Email != nil || items[0].WorkUnit != nil || items[0].Position != nil {
		t.Fatal("list is an admin entry and must mask sensitive fields")
	}
	if items[0].Gender == nil {
		t.Fatal("public fields should not be masked")
	}
}

func TestMaskExportReturnsCopiesAndKeepsOriginals(t *testing.T) {
	row := do.AlumniExportRow{Profile: &model.AlumniProfile{
		ID:             3,
		Gender:         stringPointer("male"),
		Industry:       stringPointer("education"),
		Mobile:         stringPointer("13800000000"),
		Email:          stringPointer("alumni@example.com"),
		WorkUnit:       stringPointer("unit"),
		Position:       stringPointer("position"),
		MailingAddress: stringPointer("address"),
	}}
	rows := []do.AlumniExportRow{row}

	masked := NewRedactor(common.AccessContext{}).MaskExport(rows)

	if rows[0].Profile.Mobile == nil {
		t.Fatal("cached rows must not be mutated")
	}
	for _, name := range sensitiveFields {
		if value := reflect.ValueOf(masked[0].Profile).Elem().FieldByName(name); !value.IsNil() {
			t.Fatalf("%s should be masked in export", name)
		}
	}
	if masked[0].Profile.Gender == nil {
		t.Fatal("public fields should not be masked in export")
	}
}

func TestEveryStringPointerFieldIsClassified(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeOf(dto.AlumniListItem{}), reflect.TypeOf(dto.AlumniDetail{})} {
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			if field.Type.Kind() != reflect.Ptr || field.Type.Elem().Kind() != reflect.String {
				continue
			}
			if !containsString(sensitiveFields, field.Name) && !containsString(publicProfileFields, field.Name) {
				t.Fatalf("%s.%s 未归类为敏感或公开字段；新增字段时必须明确是否屏蔽", typ.Name(), field.Name)
			}
		}
	}
	for _, name := range sensitiveFields {
		if _, ok := reflect.TypeOf(dto.AlumniDetail{}).FieldByName(name); !ok {
			t.Fatalf("AlumniDetail 缺少声明的敏感字段 %s", name)
		}
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
