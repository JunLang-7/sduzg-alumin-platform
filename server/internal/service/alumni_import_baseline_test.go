package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
)

// TestImportFixedLegacyBaselineSamples 用固定字面量的历史模板样本锁定兼容行为。
// 样本表头是手写常量，不由列定义或解析器生成；列顺序被改坏时表头检测会拒绝，
// 读取位置被改坏时下面的字段断言（辅导员/导师取不同值）会失败。
func TestImportFixedLegacyBaselineSamples(t *testing.T) {
	targetMPA := new(uint64(2))
	cases := []struct {
		name          string
		file          string
		target        *uint64
		wantDomainID  uint64
		wantLevel     string
		wantName      string
		wantGrade     string
		wantClassName string
		wantCounselor string
		wantMentor    string
		wantMajor     string
		wantMode      string
		wantEmail     string
	}{
		{
			name:          "15 columns without level and domain",
			file:          "legacy_import_baseline_15.csv",
			target:        targetMPA,
			wantDomainID:  2,
			wantLevel:     common.TrainingLevelMaster,
			wantName:      "李雷",
			wantGrade:     "2018级",
			wantClassName: "2018级MPA",
			wantCounselor: "赵辅导员",
			wantMentor:    "钱导师",
			wantMajor:     "公共管理",
			wantMode:      "非全日制",
			wantEmail:     "lilei@example.com",
		},
		{
			name:          "16 columns with domain but without level",
			file:          "legacy_import_baseline_16.csv",
			target:        nil,
			wantDomainID:  1,
			wantLevel:     common.TrainingLevelUndergraduate,
			wantName:      "韩梅梅",
			wantGrade:     "2019级",
			wantClassName: "2019级本科班",
			wantCounselor: "孙辅导员",
			wantMentor:    "李导师",
			wantMajor:     "行政管理",
			wantMode:      "全日制",
			wantEmail:     "hanmeimei@example.com",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatalf("read legacy baseline: %v", err)
			}

			store := &fakeAlumniStore{}
			result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(
				context.Background(),
				common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin},
				tc.target,
				bytes.NewReader(data),
			)
			if err != nil {
				t.Fatalf("Import() error = %v", err)
			}
			if result.Total != 1 || result.Success != 1 || len(result.Errors) != 0 {
				t.Fatalf("unexpected import result: %+v", result)
			}
			if len(store.batchInputs) != 1 || len(store.batchInputs[0].Enrollments) != 1 {
				t.Fatalf("expected one profile with one enrollment, got %+v", store.batchInputs)
			}

			input := store.batchInputs[0]
			enrollment := input.Enrollments[0]
			got := map[string]string{
				"name":           input.Personal.Name,
				"grade":          enrollment.Grade,
				"class_name":     stringOrEmpty(enrollment.ClassName),
				"counselor":      stringOrEmpty(enrollment.Counselor),
				"mentor":         stringOrEmpty(enrollment.Mentor),
				"major":          stringOrEmpty(enrollment.Major),
				"training_mode":  stringOrEmpty(enrollment.TrainingMode),
				"email":          stringOrEmpty(input.Personal.Email),
				"training_level": enrollment.TrainingLevel,
			}
			want := map[string]string{
				"name":           tc.wantName,
				"grade":          tc.wantGrade,
				"class_name":     tc.wantClassName,
				"counselor":      tc.wantCounselor,
				"mentor":         tc.wantMentor,
				"major":          tc.wantMajor,
				"training_mode":  tc.wantMode,
				"email":          tc.wantEmail,
				"training_level": tc.wantLevel,
			}
			for field, value := range want {
				if got[field] != value {
					t.Errorf("%s = %q, want %q", field, got[field], value)
				}
			}
			if got["counselor"] == got["mentor"] {
				t.Fatalf("fixture must use distinct counselor and mentor values")
			}
			if enrollment.DataDomainID != tc.wantDomainID {
				t.Fatalf("data domain = %d, want %d", enrollment.DataDomainID, tc.wantDomainID)
			}
		})
	}
}

// TestLegacyBaselineSamplesRejectReorderedHeaders 证明固定样本会因表头顺序变化而失败，
// 而不是在列顺序被改坏后继续“导入成功”。
func TestLegacyBaselineSamplesRejectReorderedHeaders(t *testing.T) {
	for _, file := range []string{"legacy_import_baseline_15.csv", "legacy_import_baseline_16.csv"} {
		t.Run(file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", file))
			if err != nil {
				t.Fatalf("read legacy baseline: %v", err)
			}
			records, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
			if err != nil {
				t.Fatalf("parse legacy baseline: %v", err)
			}
			if len(records) == 0 || len(records[0]) < 6 {
				t.Fatalf("unexpected legacy baseline rows: %v", records)
			}

			// 交换辅导员与导师两列表头，模拟历史模板列顺序被改坏。
			records[0][4], records[0][5] = records[0][5], records[0][4]
			var reordered bytes.Buffer
			writer := csv.NewWriter(&reordered)
			if err := writer.WriteAll(records); err != nil {
				t.Fatalf("write reordered sample: %v", err)
			}

			_, err = NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()).Import(
				context.Background(),
				common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin},
				new(uint64(2)),
				bytes.NewReader(reordered.Bytes()),
			)
			if !errors.Is(err, common.ErrImportInvalidHeader) {
				t.Fatalf("Import() error = %v, want ErrImportInvalidHeader", err)
			}
		})
	}
}
