package service

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/xuri/excelize/v2"
)

type baselineCell struct {
	Value   string `json:"value"`
	Type    string `json:"type"`
	Formula string `json:"formula"`
}

type baselineSheet struct {
	Name string           `json:"name"`
	Rows [][]baselineCell `json:"rows"`
}

type baselineWorkbook struct {
	Sheets []baselineSheet `json:"sheets"`
}

func cellTypeName(cellType excelize.CellType) string {
	switch cellType {
	case excelize.CellTypeBool:
		return "bool"
	case excelize.CellTypeDate:
		return "date"
	case excelize.CellTypeError:
		return "error"
	case excelize.CellTypeFormula:
		return "formula"
	case excelize.CellTypeInlineString:
		return "inline_string"
	case excelize.CellTypeNumber:
		return "number"
	case excelize.CellTypeSharedString:
		return "shared_string"
	default:
		return "unset"
	}
}

func baselineExportRow() do.AlumniExportRow {
	return do.AlumniExportRow{
		Profile: &model.AlumniProfile{
			ID:             1,
			Name:           "张三",
			Industry:       new("=HYPERLINK(\"https://example.com\")"),
			WorkUnit:       new("+单位"),
			Position:       new("-主任"),
			MailingAddress: new("@地址"),
			Gender:         new("男"),
			Mobile:         new("13800000000"),
			Email:          new("'quoted@example.com"),
		},
		Enrollment: &model.AlumniEnrollment{
			ID:            11,
			AlumniID:      1,
			DataDomainID:  3,
			TrainingLevel: common.TrainingLevelMaster,
			Grade:         "2020级",
			ClassName:     new("MPA班"),
			Cohort:        new("2020"),
			Counselor:     new("李老师"),
			Mentor:        new("王老师"),
			Major:         new("公共管理"),
			TrainingMode:  new("非全日制"),
		},
	}
}

func baselineDomainCodes() map[uint64]string {
	return map[uint64]string{3: "mpa"}
}

func xlsxManifest(data []byte) ([]byte, error) {
	file, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer file.Close()

	workbook := baselineWorkbook{}
	for _, sheet := range file.GetSheetList() {
		rows, err := file.GetRows(sheet)
		if err != nil {
			return nil, err
		}
		entry := baselineSheet{Name: sheet, Rows: make([][]baselineCell, 0, len(rows))}
		for rowIndex := range rows {
			row := make([]baselineCell, 0, len(rows[rowIndex]))
			for columnIndex := range rows[rowIndex] {
				cell, err := excelize.CoordinatesToCellName(columnIndex+1, rowIndex+1)
				if err != nil {
					return nil, err
				}
				value, err := file.GetCellValue(sheet, cell)
				if err != nil {
					return nil, err
				}
				cellType, err := file.GetCellType(sheet, cell)
				if err != nil {
					return nil, err
				}
				formula, err := file.GetCellFormula(sheet, cell)
				if err != nil {
					return nil, err
				}
				row = append(row, baselineCell{Value: value, Type: cellTypeName(cellType), Formula: formula})
			}
			entry.Rows = append(entry.Rows, row)
		}
		workbook.Sheets = append(workbook.Sheets, entry)
	}
	return json.MarshalIndent(workbook, "", "  ")
}

// TestWriteBaselineFixtures 只在旧提交（3975a30）的临时 worktree 里运行，
// 用来固化改动前的 CSV/XLSX 基线；正常测试运行会跳过。
func TestWriteBaselineFixtures(t *testing.T) {
	dir := os.Getenv("BASELINE_DIR")
	if dir == "" {
		t.Skip("BASELINE_DIR is not set")
	}
	row := baselineExportRow()

	csvResult, err := buildCSV([]do.AlumniExportRow{row}, baselineDomainCodes())
	if err != nil {
		t.Fatalf("build csv: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "export_baseline.csv"), csvResult.Data, 0o644); err != nil {
		t.Fatalf("write csv fixture: %v", err)
	}

	xlsxResult, err := buildXLSX([]do.AlumniExportRow{row}, baselineDomainCodes())
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "export_baseline.xlsx"), xlsxResult.Data, 0o644); err != nil {
		t.Fatalf("write xlsx fixture: %v", err)
	}
	manifest, err := xlsxManifest(xlsxResult.Data)
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "export_baseline_xlsx.json"), manifest, 0o644); err != nil {
		t.Fatalf("write manifest fixture: %v", err)
	}
}

func TestExportMatchesBaseline(t *testing.T) {
	row := baselineExportRow()

	wantCSV, err := os.ReadFile("testdata/export_baseline.csv")
	if err != nil {
		t.Fatalf("read csv baseline: %v", err)
	}
	csvResult, err := buildCSV([]do.AlumniExportRow{row}, baselineDomainCodes())
	if err != nil {
		t.Fatalf("build csv: %v", err)
	}
	if !bytes.Equal(csvResult.Data, wantCSV) {
		t.Fatalf("csv output changed:\n got %q\nwant %q", csvResult.Data, wantCSV)
	}

	wantManifestData, err := os.ReadFile("testdata/export_baseline_xlsx.json")
	if err != nil {
		t.Fatalf("read xlsx baseline: %v", err)
	}
	xlsxResult, err := buildXLSX([]do.AlumniExportRow{row}, baselineDomainCodes())
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	gotManifestData, err := xlsxManifest(xlsxResult.Data)
	if err != nil {
		t.Fatalf("build current manifest: %v", err)
	}
	var wantManifest, gotManifest any
	if err := json.Unmarshal(wantManifestData, &wantManifest); err != nil {
		t.Fatalf("decode baseline manifest: %v", err)
	}
	if err := json.Unmarshal(gotManifestData, &gotManifest); err != nil {
		t.Fatalf("decode current manifest: %v", err)
	}
	if !reflect.DeepEqual(wantManifest, gotManifest) {
		t.Fatalf("xlsx manifest changed:\n got %s\nwant %s", gotManifestData, wantManifestData)
	}
}

// TestExportBaselineRoundTripsIntoImport 用 #300 固化的导出基线证明导出文件可直接回灌：
// 表头就是当前导入模板，公式转义在导入侧恰好还原一层。
func TestExportBaselineRoundTripsIntoImport(t *testing.T) {
	want := baselineExportRow()
	for _, name := range []string{"export_baseline.csv", "export_baseline.xlsx"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatalf("read export baseline: %v", err)
			}

			store := &fakeAlumniStore{}
			result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(
				context.Background(),
				common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin},
				nil, // 基线行自带所属领域列
				bytes.NewReader(data),
			)
			if err != nil {
				t.Fatalf("re-import export baseline: %v", err)
			}
			if result.Total != 1 || result.Success != 1 || len(result.Errors) != 0 {
				t.Fatalf("unexpected re-import result: %+v", result)
			}
			if len(store.batchInputs) != 1 || len(store.batchInputs[0].Enrollments) != 1 {
				t.Fatalf("expected one profile with one enrollment, got %+v", store.batchInputs)
			}

			input := store.batchInputs[0]
			enrollment := input.Enrollments[0]
			if enrollment.DataDomainID != 2 {
				t.Fatalf("data domain = %d, want 2 (mpa)", enrollment.DataDomainID)
			}
			got := map[string]string{
				"name":            input.Personal.Name,
				"gender":          stringOrEmpty(input.Personal.Gender),
				"mobile":          stringOrEmpty(input.Personal.Mobile),
				"email":           stringOrEmpty(input.Personal.Email),
				"industry":        stringOrEmpty(input.Personal.Industry),
				"work_unit":       stringOrEmpty(input.Personal.WorkUnit),
				"position":        stringOrEmpty(input.Personal.Position),
				"mailing_address": stringOrEmpty(input.Personal.MailingAddress),
				"training_level":  enrollment.TrainingLevel,
				"grade":           enrollment.Grade,
				"class_name":      stringOrEmpty(enrollment.ClassName),
				"cohort":          stringOrEmpty(enrollment.Cohort),
				"counselor":       stringOrEmpty(enrollment.Counselor),
				"mentor":          stringOrEmpty(enrollment.Mentor),
				"major":           stringOrEmpty(enrollment.Major),
				"training_mode":   stringOrEmpty(enrollment.TrainingMode),
			}
			expected := map[string]string{
				"name":            want.Profile.Name,
				"gender":          stringOrEmpty(want.Profile.Gender),
				"mobile":          stringOrEmpty(want.Profile.Mobile),
				"email":           stringOrEmpty(want.Profile.Email),
				"industry":        stringOrEmpty(want.Profile.Industry),
				"work_unit":       stringOrEmpty(want.Profile.WorkUnit),
				"position":        stringOrEmpty(want.Profile.Position),
				"mailing_address": stringOrEmpty(want.Profile.MailingAddress),
				"training_level":  want.Enrollment.TrainingLevel,
				"grade":           want.Enrollment.Grade,
				"class_name":      stringOrEmpty(want.Enrollment.ClassName),
				"cohort":          stringOrEmpty(want.Enrollment.Cohort),
				"counselor":       stringOrEmpty(want.Enrollment.Counselor),
				"mentor":          stringOrEmpty(want.Enrollment.Mentor),
				"major":           stringOrEmpty(want.Enrollment.Major),
				"training_mode":   stringOrEmpty(want.Enrollment.TrainingMode),
			}
			for field, value := range got {
				if value != expected[field] {
					t.Errorf("%s = %q, want %q", field, value, expected[field])
				}
			}
		})
	}
}
