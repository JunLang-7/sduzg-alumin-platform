package service

import (
	"errors"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
)

func enrollmentSetUint64(value uint64) *uint64 { return &value }
func enrollmentSetUint32(value uint32) *uint32 { return &value }

// enrollmentSetExisting 构造一段操作者当前可访问的已保存学籍。
func enrollmentSetExisting(id, domainID uint64, level, grade string, version uint32) *model.AlumniEnrollment {
	return &model.AlumniEnrollment{
		ID: id, AlumniID: 42, DataDomainID: domainID, TrainingLevel: level, Grade: grade,
		Status: common.AlumniStatusActive, Version: version,
	}
}

// enrollmentSetUpdate 构造一次既有学籍修改提交；domainID 为 0 表示省略数据域。
func enrollmentSetUpdate(id uint64, version uint32, domainID uint64, level, grade string) do.AlumniEnrollmentInput {
	return do.AlumniEnrollmentInput{
		ID: id, Version: version, DataDomainID: domainID, TrainingLevel: level, Grade: grade,
	}
}

// enrollmentSetCreate 构造一次新增学籍提交；domainID 为 0 表示省略数据域。
func enrollmentSetCreate(domainID uint64, level, grade string) do.AlumniEnrollmentInput {
	return do.AlumniEnrollmentInput{DataDomainID: domainID, TrainingLevel: level, Grade: grade}
}

// enrollmentSetDelete 构造一次显式删除提交。
func enrollmentSetDelete(id uint64, version uint32) do.AlumniEnrollmentInput {
	return do.AlumniEnrollmentInput{ID: id, Version: version, Deleted: true}
}

// enrollmentSetCategoryCodes 是测试使用的数据域到培养类别编码映射。
func enrollmentSetCategoryCodes() map[uint64]string {
	return map[uint64]string{
		1: common.DataDomainCodeUndergraduate,
		2: common.DataDomainCodeMPA,
		3: common.DataDomainCodeAcademicGraduate,
	}
}

func TestEnrollmentSetValidate(t *testing.T) {
	mpaEnrollment := enrollmentSetExisting(11, 2, common.TrainingLevelMaster, "2020级", 1)
	academicEnrollment := enrollmentSetExisting(12, 3, common.TrainingLevelDoctor, "2019级", 1)

	cases := []struct {
		name      string
		existing  []*model.AlumniEnrollment
		scope     visibility.Scope
		codes     map[uint64]string
		submitted []do.AlumniEnrollmentInput
		wantErr   error
		// assert 仅在 wantErr 为空时执行，用于断言返回的归一提交。
		assert func(t *testing.T, validated []do.AlumniEnrollmentInput)
	}{
		{
			name:      "更新已有学籍并保留省略的数据域",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 1, 0, common.TrainingLevelMaster, "2021级")},
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 1 || validated[0].DataDomainID != 2 || validated[0].Grade != "2021级" {
					t.Fatalf("unexpected validation result: %+v", validated)
				}
			},
		},
		{
			name:      "新增学籍按单域自动补齐目标数据域",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetCreate(0, common.TrainingLevelMaster, "2021级")},
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 1 || validated[0].ID != 0 || validated[0].DataDomainID != 2 {
					t.Fatalf("new enrollment must be assigned the only allowed domain: %+v", validated)
				}
			},
		},
		{
			name:      "显式删除一段并保留其他学籍",
			existing:  []*model.AlumniEnrollment{mpaEnrollment, academicEnrollment},
			scope:     visibility.Of([]uint64{2, 3}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetDelete(11, 1)},
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 1 || !validated[0].Deleted || validated[0].ID != 11 {
					t.Fatalf("delete flag not forwarded: %+v", validated)
				}
			},
		},
		{
			name:     "全量视野删除同时新增不触发最后一段",
			existing: []*model.AlumniEnrollment{mpaEnrollment},
			scope:    visibility.All(),
			codes:    enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{
				enrollmentSetDelete(11, 1),
				enrollmentSetCreate(3, common.TrainingLevelDoctor, "2022级"),
			},
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 2 {
					t.Fatalf("expected delete and create to be forwarded: %+v", validated)
				}
			},
		},
		{
			name:      "空提交不改动任何学籍",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.All(),
			codes:     enrollmentSetCategoryCodes(),
			submitted: nil,
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 0 {
					t.Fatalf("omitted enrollments must not be treated as delete: %+v", validated)
				}
			},
		},
		{
			name:      "跨域更正拥有目标域权限",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2, 3}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 1, 3, common.TrainingLevelMaster, "2020级")},
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 1 || validated[0].DataDomainID != 3 {
					t.Fatalf("cross-domain correction not forwarded: %+v", validated)
				}
			},
		},
		{
			name:      "受限视野删除唯一可见段",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetDelete(11, 1)},
			// 隐藏学籍由仓储按全部有效学籍统计，规则模块不能提前拒绝。
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 1 || !validated[0].Deleted {
					t.Fatalf("limited-scope delete must be forwarded for repository arbitration: %+v", validated)
				}
			},
		},
		{
			name:      "全量视野删除最后一段",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.All(),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetDelete(11, 1)},
			wantErr:   common.ErrLastEnrollment,
		},
		{
			name:     "重复提交同一段学籍",
			existing: []*model.AlumniEnrollment{mpaEnrollment},
			scope:    visibility.All(),
			codes:    enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{
				enrollmentSetUpdate(11, 1, 2, common.TrainingLevelMaster, "2020级"),
				enrollmentSetUpdate(11, 1, 2, common.TrainingLevelMaster, "2021级"),
			},
			wantErr: common.ErrInvalidRequest,
		},
		{
			name:      "删除未带学籍ID",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.All(),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetDelete(0, 1)},
			wantErr:   common.ErrInvalidRequest,
		},
		{
			name:      "删除未带版本",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.All(),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetDelete(11, 0)},
			wantErr:   common.ErrInvalidRequest,
		},
		{
			name:     "删除学籍同时提交文件变更",
			existing: []*model.AlumniEnrollment{mpaEnrollment},
			scope:    visibility.All(),
			codes:    enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{{
				ID: 11, Version: 1, Deleted: true, RemoveFileIDs: []uint64{42},
			}},
			wantErr: common.ErrInvalidRequest,
		},
		{
			name:      "删除不可见或不存在学籍",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetDelete(99, 1)},
			wantErr:   common.ErrEnrollmentNotFound,
		},
		{
			name:      "删除版本不匹配",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2, 3}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetDelete(11, 2)},
			wantErr:   common.ErrVersionConflict,
		},
		{
			name:      "新增学籍携带已存文件",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{{DataDomainID: 2, TrainingLevel: common.TrainingLevelMaster, Grade: "2021级", ActivateFileIDs: []uint64{42}}},
			wantErr:   common.ErrInvalidRequest,
		},
		{
			name:      "新增学籍缺少年级",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetCreate(2, common.TrainingLevelMaster, "")},
			wantErr:   common.ErrInvalidRequest,
		},
		{
			name:      "新增学籍使用待核验层次",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetCreate(2, common.TrainingLevelUnverified, "2020级")},
			wantErr:   common.ErrInvalidTrainingLevel,
		},
		{
			name:      "多域视野新增学籍未填数据域",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2, 3}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetCreate(0, common.TrainingLevelMaster, "2021级")},
			wantErr:   common.ErrInvalidDataDomain,
		},
		{
			name:      "新增学籍越域",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetCreate(3, common.TrainingLevelMaster, "2021级")},
			wantErr:   common.ErrPermissionDenied,
		},
		{
			name:      "已有学籍版本为0",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 0, 2, common.TrainingLevelMaster, "2020级")},
			wantErr:   common.ErrVersionConflict,
		},
		{
			name:      "已有学籍版本不匹配",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 2, 2, common.TrainingLevelMaster, "2020级")},
			wantErr:   common.ErrVersionConflict,
		},
		{
			name:      "已有学籍缺少年级",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 1, 2, common.TrainingLevelMaster, "")},
			wantErr:   common.ErrInvalidRequest,
		},
		{
			name:     "已有学籍保留待核验层次",
			existing: []*model.AlumniEnrollment{enrollmentSetExisting(11, 3, common.TrainingLevelUnverified, "2012级", 1)},
			scope:    visibility.Of([]uint64{3}),
			codes:    enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{
				enrollmentSetUpdate(11, 1, 3, common.TrainingLevelUnverified, "2012级"),
			},
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 1 || validated[0].TrainingLevel != common.TrainingLevelUnverified {
					t.Fatalf("legacy unverified enrollment must stay editable: %+v", validated)
				}
			},
		},
		{
			name:      "已有学籍使用非法层次",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 1, 2, "bachelor", "2020级")},
			wantErr:   common.ErrInvalidTrainingLevel,
		},
		{
			name:      "已有学籍不可见",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(99, 1, 2, common.TrainingLevelMaster, "2020级")},
			wantErr:   common.ErrEnrollmentNotFound,
		},
		{
			name:      "跨域更正缺少目标域权限",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 1, 3, common.TrainingLevelMaster, "2020级")},
			wantErr:   common.ErrPermissionDenied,
		},
		{
			name:      "层次与培养类别不匹配",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 1, 2, common.TrainingLevelDoctor, "2020级")},
			wantErr:   common.ErrEnrollmentCategoryMismatch,
		},
		{
			name:      "层次与培养类别匹配",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     enrollmentSetCategoryCodes(),
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 1, 2, common.TrainingLevelMaster, "2020级")},
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 1 {
					t.Fatalf("expected one validated enrollment, got %+v", validated)
				}
			},
		},
		{
			name:      "未配置类别编码时跳过组合校验",
			existing:  []*model.AlumniEnrollment{mpaEnrollment},
			scope:     visibility.Of([]uint64{2}),
			codes:     nil,
			submitted: []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 1, 2, common.TrainingLevelDoctor, "2020级")},
			assert: func(t *testing.T, validated []do.AlumniEnrollmentInput) {
				t.Helper()
				if len(validated) != 1 {
					t.Fatalf("expected category check to be skipped, got %+v", validated)
				}
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			set := NewEnrollmentSet(testCase.existing, testCase.scope).WithCategoryCodes(testCase.codes)
			validated, err := set.Validate(testCase.submitted)
			if testCase.wantErr != nil {
				if !errors.Is(err, testCase.wantErr) {
					t.Fatalf("Validate() error = %v, want %v", err, testCase.wantErr)
				}
				if validated != nil {
					t.Fatalf("rejected submission must not return validated enrollments: %+v", validated)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() unexpected error = %v", err)
			}
			if testCase.assert != nil {
				testCase.assert(t, validated)
			}
		})
	}
}

// TestEnrollmentSetValidateDoesNotMutateSubmitted 确认规则模块不修改调用方持有的
// 提交内容：服务层用返回的归一结果覆盖提交，避免隐式副作用。
func TestEnrollmentSetValidateDoesNotMutateSubmitted(t *testing.T) {
	set := NewEnrollmentSet(
		[]*model.AlumniEnrollment{enrollmentSetExisting(11, 2, common.TrainingLevelMaster, "2020级", 1)},
		visibility.Of([]uint64{2}),
	).WithCategoryCodes(enrollmentSetCategoryCodes())
	submitted := []do.AlumniEnrollmentInput{enrollmentSetUpdate(11, 1, 0, common.TrainingLevelMaster, "2020级")}

	validated, err := set.Validate(submitted)
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if submitted[0].DataDomainID != 0 {
		t.Fatalf("submitted input was mutated: %+v", submitted[0])
	}
	if validated[0].DataDomainID != 2 {
		t.Fatalf("validated output should carry the existing domain: %+v", validated[0])
	}
}

// TestEnrollmentSetValidateRejectsEmptyScope 确认没有可见数据域时不能保存新学籍。
func TestEnrollmentSetValidateRejectsEmptyScope(t *testing.T) {
	set := NewEnrollmentSet(nil, visibility.None())
	_, err := set.Validate([]do.AlumniEnrollmentInput{enrollmentSetCreate(2, common.TrainingLevelMaster, "2020级")})
	if !errors.Is(err, common.ErrPermissionDenied) {
		t.Fatalf("Validate() error = %v, want ErrPermissionDenied", err)
	}
}

// TestEnrollmentSetValidateNewEnrollment 覆盖导入逐行复用的新增学籍结构规则：
// 年级、文件变更、培养层次与写入目标。
func TestEnrollmentSetValidateNewEnrollment(t *testing.T) {
	cases := []struct {
		name       string
		scope      visibility.Scope
		input      do.AlumniEnrollmentInput
		wantErr    error
		wantDomain uint64
	}{
		{
			name:       "显式目标域合法",
			scope:      visibility.Of([]uint64{2}),
			input:      enrollmentSetCreate(2, common.TrainingLevelMaster, "2020级"),
			wantDomain: 2,
		},
		{
			name:       "单域自动补齐目标域",
			scope:      visibility.Of([]uint64{2}),
			input:      enrollmentSetCreate(0, common.TrainingLevelMaster, "2020级"),
			wantDomain: 2,
		},
		{
			name:    "缺少年级",
			scope:   visibility.Of([]uint64{2}),
			input:   enrollmentSetCreate(2, common.TrainingLevelMaster, ""),
			wantErr: common.ErrInvalidRequest,
		},
		{
			name:    "培养层次无效",
			scope:   visibility.Of([]uint64{2}),
			input:   enrollmentSetCreate(2, common.TrainingLevelUnverified, "2020级"),
			wantErr: common.ErrInvalidTrainingLevel,
		},
		{
			name:    "多域视野未填数据域",
			scope:   visibility.Of([]uint64{2, 3}),
			input:   enrollmentSetCreate(0, common.TrainingLevelMaster, "2020级"),
			wantErr: common.ErrInvalidDataDomain,
		},
		{
			name:    "显式越域",
			scope:   visibility.Of([]uint64{2}),
			input:   enrollmentSetCreate(3, common.TrainingLevelMaster, "2020级"),
			wantErr: common.ErrPermissionDenied,
		},
		{
			name:    "新增学籍携带文件变更",
			scope:   visibility.Of([]uint64{2}),
			input:   do.AlumniEnrollmentInput{DataDomainID: 2, TrainingLevel: common.TrainingLevelMaster, Grade: "2020级", ActivateFileIDs: []uint64{42}},
			wantErr: common.ErrInvalidRequest,
		},
		{
			name:    "无可见数据域",
			scope:   visibility.None(),
			input:   enrollmentSetCreate(2, common.TrainingLevelMaster, "2020级"),
			wantErr: common.ErrPermissionDenied,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			set := NewEnrollmentSet(nil, testCase.scope)
			validated, err := set.ValidateNewEnrollment(testCase.input)
			if testCase.wantErr != nil {
				if !errors.Is(err, testCase.wantErr) {
					t.Fatalf("ValidateNewEnrollment() error = %v, want %v", err, testCase.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateNewEnrollment() unexpected error = %v", err)
			}
			if validated.DataDomainID != testCase.wantDomain {
				t.Fatalf("validated domain = %d, want %d", validated.DataDomainID, testCase.wantDomain)
			}
		})
	}
}

// TestEnrollmentSetValidateCategories 确认导入与编辑共用同一层次类别组合规则。
func TestEnrollmentSetValidateCategories(t *testing.T) {
	cases := []struct {
		name    string
		codes   map[uint64]string
		item    do.AlumniEnrollmentInput
		wantErr error
	}{
		{
			name:  "组合合法",
			codes: enrollmentSetCategoryCodes(),
			item:  enrollmentSetCreate(2, common.TrainingLevelMaster, "2020级"),
		},
		{
			name:    "组合不合法",
			codes:   enrollmentSetCategoryCodes(),
			item:    enrollmentSetCreate(2, common.TrainingLevelDoctor, "2020级"),
			wantErr: common.ErrEnrollmentCategoryMismatch,
		},
		{
			name:  "未配置类别编码时跳过",
			codes: nil,
			item:  enrollmentSetCreate(2, common.TrainingLevelDoctor, "2020级"),
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			set := NewEnrollmentSet(nil, visibility.All()).WithCategoryCodes(testCase.codes)
			err := set.ValidateCategories([]do.AlumniEnrollmentInput{testCase.item})
			if !errors.Is(err, testCase.wantErr) {
				t.Fatalf("ValidateCategories() error = %v, want %v", err, testCase.wantErr)
			}
		})
	}
}
