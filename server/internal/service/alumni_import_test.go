package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/dto"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
	"github.com/xuri/excelize/v2"
)

func buildXLSXReader(headers []string, rows [][]string) (*bytes.Reader, error) {
	f := excelize.NewFile()
	defer f.Close()

	sw, err := f.NewStreamWriter("Sheet1")
	if err != nil {
		return nil, err
	}

	headerVals := make([]any, len(headers))
	for i, h := range headers {
		headerVals[i] = h
	}
	if err := sw.SetRow("A1", headerVals); err != nil {
		return nil, err
	}

	for i, row := range rows {
		vals := make([]any, len(row))
		for j, v := range row {
			vals[j] = v
		}
		cell, _ := excelize.CoordinatesToCellName(1, i+2)
		if err := sw.SetRow(cell, vals); err != nil {
			return nil, err
		}
	}

	if err := sw.Flush(); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}

	return bytes.NewReader(buf.Bytes()), nil
}

func importAsSuperAdmin(svc *AlumniService, reader *bytes.Reader) (*dto.AlumniImportResult, error) {
	domainID := uint64(1)
	return svc.Import(context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, &domainID, reader)
}

type fakeImportDataDomainStore struct {
	domains []*model.DataDomain
}

func (s *fakeImportDataDomainStore) ListActiveDataDomains(context.Context) ([]*model.DataDomain, error) {
	return s.domains, nil
}

func (s *fakeImportDataDomainStore) ListDataDomains(context.Context) ([]*model.DataDomain, error) {
	return s.domains, nil
}

func (s *fakeImportDataDomainStore) ListAdminDataDomainIDs(context.Context, uint64) ([]uint64, error) {
	return nil, nil
}

func (s *fakeImportDataDomainStore) ListAdminPermissionCodes(context.Context, uint64) ([]string, error) {
	return nil, nil
}

// currentRow 构造当前 17 列模板的一行。
func currentRow(name, level, grade, domain string) []string {
	return []string{name, level, grade, "", "", "", "", "", "", "", "", "", "", "", "", "", domain}
}

// legacyRow 构造 15 列历史模板的一行（无培养层次、无所属领域）。
func legacyRow(name, grade string) []string {
	return []string{name, grade, "", "", "", "", "", "", "", "", "", "", "", "", ""}
}

// legacyDomainRow 构造 16 列历史模板的一行（含所属领域）。
func legacyDomainRow(name, grade, domain string) []string {
	return append(legacyRow(name, grade), domain)
}

func TestImportValidatesDataDomainPerRowForMultiDomainAdmin(t *testing.T) {
	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{
		currentRow("本科生校友", "本科", "2020级", common.DataDomainUndergraduate),
		currentRow("MPA校友", "硕士", "2020级", common.DataDomainMPA),
		currentRow("未知领域", "硕士", "2020级", "unknown"),
		{"空领域", "硕士", "2020级"},
	})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	svc := NewAlumniService(store, nil, &fakeImportDataDomainStore{domains: []*model.DataDomain{
		{ID: 1, Code: common.DataDomainUndergraduate, Status: common.DataDomainStatusActive},
		{ID: 2, Code: common.DataDomainMPA, Status: common.DataDomainStatusActive},
	}})

	result, err := svc.Import(context.Background(), common.AccessContext{UserID: 7, Role: common.RoleAdmin, DomainIDs: []uint64{1, 3}}, nil, reader)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 1 || len(result.Errors) != 3 {
		t.Fatalf("unexpected import result: %+v", result)
	}
	if len(store.batchInputs) != 1 || store.batchInputs[0].Enrollments[0].DataDomainID != 1 {
		t.Fatalf("unexpected imported data domains: %+v", store.batchInputs)
	}
}

func TestImportAllValidRowsWithLegacyTemplate(t *testing.T) {
	reader, err := buildXLSXReader(legacyAlumniSheetLayout.headers(), [][]string{
		{"张三", "2020级", "2020级MPA", "2020", "李老师", "王教授", "公共管理", "非全日制", "政府", "山东大学", "主任", "济南市", "男", "13800000000"},
		{"李四", "2021级", "2021级MPA", "2021", "赵老师", "钱教授", "工商管理", "全日制", "金融", "银行", "经理", "青岛市", "女", "13900000000"},
		{"王五", "2022级"},
	})
	if err != nil {
		t.Fatalf("failed to build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	result, err := importAsSuperAdmin(NewAlumniService(store, nil, testDataDomainStore()), reader)
	if err != nil {
		t.Fatalf("expected import success, got %v", err)
	}
	if result.Total != 3 || result.Success != 3 || len(result.Errors) != 0 {
		t.Fatalf("unexpected import result: %+v", result)
	}
	if len(store.batchInputs) != 3 {
		t.Fatalf("expected 3 people, got %+v", store.batchInputs)
	}
	if level := store.batchInputs[0].Enrollments[0].TrainingLevel; level != common.TrainingLevelUndergraduate {
		t.Fatalf("legacy undergraduate domain should infer 本科, got %q", level)
	}
}

func TestLegacyTemplateRequiresLevelForAcademicGraduateRows(t *testing.T) {
	reader, err := buildXLSXReader(legacyDomainAlumniSheetLayout.headers(), [][]string{
		legacyDomainRow("学硕校友", "2020级", common.DataDomainAcademicGraduate),
	})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(
		context.Background(),
		common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin},
		nil,
		reader,
	)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 0 || len(result.Errors) != 1 || !strings.Contains(result.Errors[0].Message, "培养层次") {
		t.Fatalf("expected explicit level requirement, got %+v", result)
	}
	if len(store.batchInputs) != 0 {
		t.Fatalf("row without level must not be imported: %+v", store.batchInputs)
	}
}

func TestCurrentTemplateRequiresExplicitTrainingLevel(t *testing.T) {
	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{
		currentRow("无层次校友", "", "2020级", "mpa"),
	})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	result, err := NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()).Import(
		context.Background(),
		common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin},
		nil,
		reader,
	)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 0 || len(result.Errors) != 1 || !strings.Contains(result.Errors[0].Message, "培养层次无效或缺失") {
		t.Fatalf("expected level error, got %+v", result)
	}
}

func TestBuildImportAuditRequiresOneEnrollmentPerRow(t *testing.T) {
	for _, count := range []int{0, 2} {
		t.Run(fmt.Sprintf("%d enrollments", count), func(t *testing.T) {
			inputs := []do.AlumniCreateInput{{
				Enrollments: make([]do.AlumniEnrollmentInput, count),
			}}
			audit, err := buildImportAuditForTest(common.AccessContext{UserID: 7, Role: common.RoleSuperAdmin},
				inputs, []uint64{1}, importAuditDetail{Total: 1, Success: 1})
			want := fmt.Sprintf("import audit: row 1 has %d enrollments, want 1", count)
			if audit != nil || err == nil || err.Error() != want {
				t.Fatalf("buildImportAuditForTest() = (%v, %v), want (nil, %q)", audit, err, want)
			}
		})
	}
}

func TestImportAuditTruncatesBatchRecords(t *testing.T) {
	domainID := uint64(1)
	total := maxAuditBatchRecords + 1
	inputs := make([]do.AlumniCreateInput, 0, total)
	createdIDs := make([]uint64, 0, total)
	for i := 0; i < total; i++ {
		inputs = append(inputs, do.AlumniCreateInput{
			Personal: do.AlumniPersonalInput{Name: fmt.Sprintf("校友%04d", i+1)},
			Enrollments: []do.AlumniEnrollmentInput{{
				DataDomainID: domainID, TrainingLevel: common.TrainingLevelUndergraduate, Grade: "2020级",
			}},
		})
		createdIDs = append(createdIDs, uint64(i+1))
	}

	audit, err := buildImportAuditForTest(common.AccessContext{UserID: 7, Role: common.RoleSuperAdmin},
		inputs, createdIDs, importAuditDetail{Total: total, Success: total})
	if err != nil || audit.Detail == nil {
		t.Fatalf("build import audit log: %v", err)
	}
	var detail importAuditDetail
	if err := json.Unmarshal([]byte(*audit.Detail), &detail); err != nil {
		t.Fatalf("parse import audit detail: %v", err)
	}
	if len(detail.BatchCreatedAlumni) != maxAuditBatchRecords {
		t.Fatalf("saved batch records = %d, want %d", len(detail.BatchCreatedAlumni), maxAuditBatchRecords)
	}
	if detail.BatchCreatedAlumniTotal != total || !detail.BatchCreatedAlumniTruncated {
		t.Fatalf("unexpected truncation metadata: total=%d truncated=%v", detail.BatchCreatedAlumniTotal, detail.BatchCreatedAlumniTruncated)
	}
	if len(detail.BatchMemberDomains) != total || detail.BatchMemberDomains[createdIDs[total-1]] != domainID {
		t.Fatalf("missing member beyond the snapshot limit: %d members", len(detail.BatchMemberDomains))
	}
	if len(*audit.Detail) > 256*1024 {
		t.Fatalf("import audit detail is too large: %d bytes", len(*audit.Detail))
	}
}

func TestImportAuditKeepsBatchRecordsUnderLimit(t *testing.T) {
	inputs := make([]do.AlumniCreateInput, 0, maxAuditBatchRecords)
	createdIDs := make([]uint64, 0, maxAuditBatchRecords)
	for i := 0; i < maxAuditBatchRecords; i++ {
		inputs = append(inputs, do.AlumniCreateInput{
			Personal: do.AlumniPersonalInput{Name: fmt.Sprintf("校友%04d", i+1)},
			Enrollments: []do.AlumniEnrollmentInput{{
				DataDomainID: 1, TrainingLevel: common.TrainingLevelUndergraduate, Grade: "2020级",
			}},
		})
		createdIDs = append(createdIDs, uint64(i+1))
	}
	audit, err := buildImportAuditForTest(common.AccessContext{UserID: 7, Role: common.RoleSuperAdmin},
		inputs, createdIDs, importAuditDetail{Total: maxAuditBatchRecords, Success: maxAuditBatchRecords})
	if err != nil || audit.Detail == nil {
		t.Fatalf("build import audit log: %v", err)
	}
	var detail importAuditDetail
	if err := json.Unmarshal([]byte(*audit.Detail), &detail); err != nil {
		t.Fatalf("parse import audit detail: %v", err)
	}
	if len(detail.BatchCreatedAlumni) != maxAuditBatchRecords || detail.BatchCreatedAlumniTruncated {
		t.Fatalf("under-limit import should keep all records: %+v", detail)
	}
}

func TestImportWritesAuditWithoutProfileValues(t *testing.T) {
	reader, err := buildXLSXReader(legacyAlumniSheetLayout.headers(), [][]string{{"张三", "2020级", "", "", "", "", "", "", "", "山东大学"}})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	domainID := uint64(1)
	svc := NewAlumniService(store, nil, testDataDomainStore())

	result, err := svc.Import(context.Background(), common.AccessContext{UserID: 7, Role: common.RoleSuperAdmin}, &domainID, reader)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 1 || store.batchAudit == nil {
		t.Fatalf("expected one successful import audit, result=%+v log=%+v", result, store.batchAudit)
	}
	log := store.batchAudit
	if log.Action != AuditActionImport || log.TargetType != auditTargetBatch || log.OperatorID != 7 || log.OperatorRole != common.RoleSuperAdmin || log.Detail == nil {
		t.Fatalf("unexpected import audit log: %+v", log)
	}
	if !strings.Contains(*log.Detail, "张三") {
		t.Fatalf("import audit detail does not contain the created alumni name: %s", *log.Detail)
	}
	if strings.Contains(*log.Detail, "山东大学") {
		t.Fatalf("import audit detail contains sensitive profile value: %s", *log.Detail)
	}
	var detail importAuditDetail
	if err := json.Unmarshal([]byte(*log.Detail), &detail); err != nil {
		t.Fatalf("parse import audit detail: %v", err)
	}
	if detail.Total != 1 || detail.Success != 1 || detail.Failed != 0 || len(detail.DataDomainIDs) != 1 || detail.DataDomainIDs[0] != domainID || !detail.SensitiveFieldsIncluded {
		t.Fatalf("unexpected import audit detail: %+v", detail)
	}
	if len(detail.BatchCreatedAlumni) != 1 || detail.BatchCreatedAlumni[0].Name != "张三" {
		t.Fatalf("expected created alumni in import detail: %+v", detail.BatchCreatedAlumni)
	}
	if _, ok := detail.BatchCreatedAlumni[0].FieldValues["work_unit"]; ok {
		t.Fatalf("sensitive work unit was persisted in import detail: %+v", detail.BatchCreatedAlumni[0].FieldValues)
	}
}

func TestAuditManagementScopeRendersScope(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope visibility.Scope
		want  string
	}{
		{name: "all", scope: visibility.All(), want: defaultAuditScope},
		{name: "none", scope: visibility.None(), want: defaultAuditScope},
		{name: "single domain", scope: visibility.Of([]uint64{2}), want: "MPA专业学位研究生"},
		{name: "multiple domains", scope: visibility.Of([]uint64{1, 3}), want: "本科生、学术学位研究生"},
		{name: "unknown domain", scope: visibility.Of([]uint64{99}), want: defaultAuditScope},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore())
			if got := auditManagementScope(context.Background(), svc.dataDomains, tc.scope); got != tc.want {
				t.Fatalf("auditManagementScope(%+v) = %q, want %q", tc.scope, got, tc.want)
			}
		})
	}

	// 未注入数据域仓储时仍返回默认文案，不阻断导入审计。
	withoutDomains := NewAlumniService(&fakeAlumniStore{}, nil)
	if got := auditManagementScope(context.Background(), withoutDomains.dataDomains, visibility.Of([]uint64{1})); got != defaultAuditScope {
		t.Fatalf("scope name without domain store = %q, want %q", got, defaultAuditScope)
	}
}

func TestAuditManagementScopeFollowsDataDomainDisplayOrder(t *testing.T) {
	// 数据域的配置展示顺序与 ID 顺序相反：ID 1/2/3 展示为 学术、MPA、本科。
	reversed := &fakeImportDataDomainStore{domains: []*model.DataDomain{
		{ID: 3, Code: common.DataDomainAcademicGraduate, Name: "学术学位研究生", Status: common.DataDomainStatusActive},
		{ID: 2, Code: common.DataDomainMPA, Name: "MPA专业学位研究生", Status: common.DataDomainStatusActive},
		{ID: 1, Code: common.DataDomainUndergraduate, Name: "本科生", Status: common.DataDomainStatusActive},
	}}
	svc := NewAlumniService(&fakeAlumniStore{}, nil, reversed)

	if got, want := auditManagementScope(context.Background(), svc.dataDomains, visibility.Of([]uint64{1, 2})), "MPA专业学位研究生、本科生"; got != want {
		t.Fatalf("management scope = %q, want display order %q", got, want)
	}
	if got, want := auditManagementScope(context.Background(), svc.dataDomains, visibility.Of([]uint64{1, 2, 3})), "学术学位研究生、MPA专业学位研究生、本科生"; got != want {
		t.Fatalf("management scope = %q, want display order %q", got, want)
	}
}

func TestImportAuditManagementScopeUsesImportedDomains(t *testing.T) {
	for _, tc := range []struct {
		name    string
		access  common.AccessContext
		target  *uint64
		headers []string
		rows    [][]string
		want    string
	}{
		{
			name: "per-row domains for multi-domain admin",
			// 授权域包含学术学位研究生，但本次只导入本科与 MPA，文案不得出现未导入的域。
			access:  common.AccessContext{UserID: 7, Role: common.RoleAdmin, DomainIDs: []uint64{1, 2, 3}},
			headers: currentAlumniSheetLayout.headers(),
			rows: [][]string{
				currentRow("本科生校友", "本科", "2020级", common.DataDomainUndergraduate),
				currentRow("MPA校友", "硕士", "2021级", common.DataDomainMPA),
			},
			want: "本科生、MPA专业学位研究生",
		},
		{
			name:    "explicit target domain for super admin",
			access:  common.AccessContext{UserID: 7, Role: common.RoleSuperAdmin},
			target:  new(uint64(2)),
			headers: legacyAlumniSheetLayout.headers(),
			rows:    [][]string{{"张三", "2020级"}},
			want:    "MPA专业学位研究生",
		},
		{
			name:    "single domain admin without target",
			access:  common.AccessContext{UserID: 7, Role: common.RoleAdmin, DomainIDs: []uint64{2}},
			headers: legacyAlumniSheetLayout.headers(),
			rows:    [][]string{{"李四", "2020级"}},
			want:    "MPA专业学位研究生",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, err := buildXLSXReader(tc.headers, tc.rows)
			if err != nil {
				t.Fatalf("build xlsx: %v", err)
			}
			store := &fakeAlumniStore{}
			svc := NewAlumniService(store, nil, testDataDomainStore())
			result, err := svc.Import(context.Background(), tc.access, tc.target, reader)
			if err != nil {
				t.Fatalf("Import() error = %v", err)
			}
			if result.Success != len(tc.rows) || store.batchAudit == nil || store.batchAudit.Detail == nil {
				t.Fatalf("expected import audit log for every row, result=%+v log=%+v", result, store.batchAudit)
			}
			var detail importAuditDetail
			if err := json.Unmarshal([]byte(*store.batchAudit.Detail), &detail); err != nil {
				t.Fatalf("parse import audit detail: %v", err)
			}
			if detail.ManagementScope != tc.want {
				t.Fatalf("import management scope = %q, want %q", detail.ManagementScope, tc.want)
			}
			if len(detail.DataDomainIDs) == 0 {
				t.Fatalf("import audit lost its data domain ids: %+v", detail)
			}
		})
	}
}

func TestImportForcesAssignedDataDomainAndReportsUnauthorizedSensitiveWrite(t *testing.T) {
	reader, err := buildXLSXReader(legacyAlumniSheetLayout.headers(), [][]string{{"张三", "2020级"}})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	svc := NewAlumniService(store, nil, testDataDomainStore())
	assignedDomainID := uint64(2)
	if _, err := svc.Import(context.Background(), common.AccessContext{
		UserID: 7, Role: common.RoleAdmin, DomainIDs: []uint64{assignedDomainID},
	}, nil, reader); err != nil {
		t.Fatalf("expected import success, got %v", err)
	}
	if len(store.batchInputs) != 1 || store.batchInputs[0].Enrollments[0].DataDomainID != assignedDomainID {
		t.Fatalf("expected imported profile to use assigned domain %d, got %+v", assignedDomainID, store.batchInputs)
	}

	reader, err = buildXLSXReader(legacyAlumniSheetLayout.headers(), [][]string{{"李四", "2020级", "", "", "", "", "", "", "", "", "主任"}})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	result, err := svc.Import(context.Background(), common.AccessContext{
		UserID: 7, Role: common.RoleAdmin, DomainIDs: []uint64{assignedDomainID},
	}, nil, reader)
	if err != nil {
		t.Fatalf("expected partial import result, got %v", err)
	}
	if result.Success != 0 || len(result.Errors) != 1 || result.Errors[0].Row != 2 || result.Errors[0].Message != "无权导入敏感字段" {
		t.Fatalf("expected sensitive row error, got %+v", result)
	}
}

func TestImportDedupesExactEnrollmentButKeepsDifferentPeople(t *testing.T) {
	rows := [][]string{
		{"张三", "2020级", "2020级MPA", "2020", "", "", "", "", "", "", "", "", "", "13800000000"},
		{"张三", "2020级", "2020级MPA", "2020", "", "", "", "", "", "", "", "", "", "13800000000"},
		{"张三", "2020级", "2020级MPA", "2020", "", "", "", "", "", "", "", "", "", "13900000000"},
		{"张三", "2020级", "2020级MPA", "2020", "", "", "", "", "", "", "", "", "", " 13800000000 "},
	}
	reader, err := buildXLSXReader(legacyAlumniSheetLayout.headers(), rows)
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	result, err := importAsSuperAdmin(NewAlumniService(store, nil, testDataDomainStore()), reader)
	if err != nil {
		t.Fatalf("expected import success, got %v", err)
	}
	if result.Success != 2 || len(result.Errors) != 2 {
		t.Fatalf("expected duplicate rows rejected, got %+v", result)
	}
	if len(store.batchInputs) != 2 {
		t.Fatalf("expected two distinct people, got %+v", store.batchInputs)
	}
}

func TestImportDoesNotInferIdentityFromSameNameAndMobile(t *testing.T) {
	rows := [][]string{
		{"张同学", "本科", "2015", "", "", "", "", "行政管理", "", "", "", "", "", "", "13800000001", "", "undergraduate"},
		{"张同学", "硕士", "2019", "", "", "", "", "行政管理", "", "", "", "", "", "", "13800000001", "", "academic_graduate"},
	}
	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), rows)
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin, UserID: 1}, nil, reader)
	if err != nil {
		t.Fatalf("expected import success, got %v", err)
	}
	if result.Success != 2 || len(result.Errors) != 0 {
		t.Fatalf("unexpected import result: %+v", result)
	}
	if len(store.batchInputs) != 2 || len(store.batchInputs[0].Enrollments) != 1 || len(store.batchInputs[1].Enrollments) != 1 {
		t.Fatalf("expected two independent people with one enrollment each, got %+v", store.batchInputs)
	}
	if store.batchInputs[0].Enrollments[0].TrainingLevel != common.TrainingLevelUndergraduate ||
		store.batchInputs[1].Enrollments[0].TrainingLevel != common.TrainingLevelMaster {
		t.Fatalf("unexpected independent enrollment levels: %+v", store.batchInputs[0].Enrollments)
	}
}

func TestImportKeepsValidRowsAndSkipsOutOfScopeOrInvalidRows(t *testing.T) {
	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{
		currentRow("有效校友", "硕士", "2020级", common.DataDomainMPA),
		currentRow("越域校友", "本科", "2021级", common.DataDomainUndergraduate),
		currentRow("无效领域", "硕士", "2022级", "unknown"),
	})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	svc := NewAlumniService(store, nil, &fakeImportDataDomainStore{domains: []*model.DataDomain{
		{ID: 1, Code: common.DataDomainUndergraduate, Name: "本科生", Status: common.DataDomainStatusActive},
		{ID: 2, Code: common.DataDomainMPA, Name: "MPA", Status: common.DataDomainStatusActive},
	}})

	result, err := svc.Import(context.Background(), common.AccessContext{
		UserID: 7, Role: common.RoleAdmin, DomainIDs: []uint64{2, 3},
	}, nil, reader)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Total != 3 || result.Success != 1 || len(result.Errors) != 2 {
		t.Fatalf("unexpected import result: %+v", result)
	}
	if len(store.batchInputs) != 1 || len(store.batchInputs[0].Enrollments) != 1 || store.batchInputs[0].Enrollments[0].DataDomainID != 2 {
		t.Fatalf("only the valid row may be written, got %+v", store.batchInputs)
	}
	if !strings.Contains(result.Errors[0].Message, "无权导入该所属领域") {
		t.Fatalf("expected out-of-scope row error, got %+v", result.Errors[0])
	}
	if !strings.Contains(result.Errors[1].Message, "所属领域无效") {
		t.Fatalf("expected invalid-domain row error, got %+v", result.Errors[1])
	}
}

// TestImportEnrollmentSetRulesKeepValidRows 确认导入逐行复用 EnrollmentSet 后，
// 同一张表的有效行、越域行、无效域行与层次类别不匹配行仍按行返回错误，
// 且只有有效行写入。
func TestImportEnrollmentSetRulesKeepValidRows(t *testing.T) {
	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{
		currentRow("有效校友", "硕士", "2020级", common.DataDomainMPA),
		currentRow("越域校友", "本科", "2021级", common.DataDomainUndergraduate),
		currentRow("无效领域校友", "硕士", "2022级", "unknown"),
		currentRow("类别不匹配校友", "博士", "2023级", common.DataDomainMPA),
	})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	svc := NewAlumniService(store, nil, &fakeImportDataDomainStore{domains: []*model.DataDomain{
		{ID: 1, Code: common.DataDomainUndergraduate, Name: "本科生", Status: common.DataDomainStatusActive},
		{ID: 2, Code: common.DataDomainMPA, Name: "MPA", Status: common.DataDomainStatusActive},
	}})

	// 多域管理员才走“按所属领域列逐行判权”的分支；单域管理员会被
	// 自动落到唯一授权域并给出目标类别不一致的提示。
	result, err := svc.Import(context.Background(), common.AccessContext{
		UserID: 7, Role: common.RoleAdmin, DomainIDs: []uint64{2, 3},
	}, nil, reader)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Total != 4 || result.Success != 1 || len(result.Errors) != 3 {
		t.Fatalf("unexpected import result: %+v", result)
	}
	for index, wantRow := range []int{3, 4, 5} {
		if result.Errors[index].Row != wantRow {
			t.Fatalf("row error %d = %+v, want row %d", index, result.Errors[index], wantRow)
		}
	}
	if !strings.Contains(result.Errors[0].Message, "无权导入该所属领域") {
		t.Fatalf("expected out-of-scope row error, got %+v", result.Errors[0])
	}
	if !strings.Contains(result.Errors[1].Message, "所属领域无效") {
		t.Fatalf("expected invalid-domain row error, got %+v", result.Errors[1])
	}
	if result.Errors[2].Message != "培养层次与目标培养类别不匹配" {
		t.Fatalf("expected category-mismatch row error, got %+v", result.Errors[2])
	}
	if len(store.batchInputs) != 1 || store.batchInputs[0].Personal.Name != "有效校友" {
		t.Fatalf("only the valid row may be written, got %+v", store.batchInputs)
	}
	if domainID := store.batchInputs[0].Enrollments[0].DataDomainID; domainID != 2 {
		t.Fatalf("valid row domain = %d, want 2", domainID)
	}
}

func TestImportPartialErrors(t *testing.T) {
	reader, err := buildXLSXReader(legacyAlumniSheetLayout.headers(), [][]string{
		{"张三", "2020级"},
		{"", "2021级"},
		{"王五", ""},
	})
	if err != nil {
		t.Fatalf("failed to build xlsx: %v", err)
	}
	result, err := importAsSuperAdmin(NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()), reader)
	if err != nil {
		t.Fatalf("expected import success (partial), got %v", err)
	}
	if result.Total != 3 || result.Success != 1 || len(result.Errors) != 2 {
		t.Fatalf("unexpected import result: %+v", result)
	}
	if result.Errors[0].Row != 3 || result.Errors[1].Row != 4 {
		t.Fatalf("expected row numbers 3 and 4, got %+v", result.Errors)
	}
}

func TestImportEmptyMalformedAndHeaderMismatch(t *testing.T) {
	empty, err := buildXLSXReader(legacyAlumniSheetLayout.headers(), nil)
	if err != nil {
		t.Fatalf("build empty xlsx: %v", err)
	}
	if _, err := importAsSuperAdmin(NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()), empty); !errors.Is(err, common.ErrInvalidRequest) {
		t.Fatalf("expected invalid request for empty file, got %v", err)
	}

	malformed := bytes.NewReader([]byte{'P', 'K', 0x03, 0x04, 0xff, 0x00, 0x00})
	if _, err := importAsSuperAdmin(NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()), malformed); err != common.ErrInvalidRequest {
		t.Fatalf("expected invalid request for malformed workbook, got %v", err)
	}

	bad, err := buildXLSXReader([]string{"名称", "年级"}, [][]string{{"张三", "2020级"}})
	if err != nil {
		t.Fatalf("build bad header xlsx: %v", err)
	}
	if _, err := importAsSuperAdmin(NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()), bad); !errors.Is(err, common.ErrImportInvalidHeader) {
		t.Fatalf("expected header mismatch, got %v", err)
	}
}

// 三个模板的表头都从同一份列定义派生，历史模板不再维护第二套表头数组。
func TestAlumniSheetLayoutsDeriveFromColumnDefinitions(t *testing.T) {
	for _, column := range alumniSheetColumns {
		if column.header == domainSheetHeader {
			if column.read != nil {
				t.Fatalf("domain column %q must be handled by row-level rules", column.header)
			}
			continue
		}
		if column.read == nil {
			t.Fatalf("column %q has no import reader", column.header)
		}
	}

	for _, layout := range alumniSheetLayouts {
		for _, header := range layout.headers() {
			if sheetColumnIndex(alumniSheetColumns, header) < 0 {
				t.Fatalf("layout header %q is not defined in alumniSheetColumns", header)
			}
		}
	}

	if !equalStrings(currentAlumniSheetLayout.headers(), alumniExportColumnHeaders) {
		t.Fatalf("current layout headers = %v, want export headers %v",
			currentAlumniSheetLayout.headers(), alumniExportColumnHeaders)
	}
	if !currentAlumniSheetLayout.hasDomainColumn() || currentAlumniSheetLayout.inferTrainingLevel() {
		t.Fatalf("current layout must carry domain and training level columns")
	}
	if !legacyDomainAlumniSheetLayout.hasDomainColumn() || !legacyDomainAlumniSheetLayout.inferTrainingLevel() {
		t.Fatalf("16-column legacy layout must carry the domain column and infer training level")
	}
	if legacyAlumniSheetLayout.hasDomainColumn() || !legacyAlumniSheetLayout.inferTrainingLevel() {
		t.Fatalf("15-column legacy layout must not carry the domain column and must infer training level")
	}
	if len(legacyAlumniSheetLayout.headers()) != 15 || len(legacyDomainAlumniSheetLayout.headers()) != 16 {
		t.Fatalf("legacy layout sizes = %d/%d, want 15/16",
			len(legacyAlumniSheetLayout.headers()), len(legacyDomainAlumniSheetLayout.headers()))
	}

	// 列顺序变化时必须拒绝，避免按位置读取时静默错位。
	shuffled := append([]string{}, currentAlumniSheetLayout.headers()...)
	shuffled[0], shuffled[1] = shuffled[1], shuffled[0]
	if _, ok := detectImportLayout(shuffled); ok {
		t.Fatalf("reordered headers must not match any layout: %v", shuffled)
	}
}

// 同一份数据经当前模板与两个历史模板导入，结果必须一致。
func TestImportAllSupportedLayouts(t *testing.T) {
	targetDomainID := uint64(2)
	for _, tc := range []struct {
		name   string
		layout alumniSheetLayout
		row    []string
	}{
		{name: "current 17 columns", layout: currentAlumniSheetLayout, row: currentRow("张三", "硕士", "2020级", "mpa")},
		{name: "legacy 16 columns", layout: legacyDomainAlumniSheetLayout, row: legacyDomainRow("张三", "2020级", "mpa")},
		{name: "legacy 15 columns", layout: legacyAlumniSheetLayout, row: legacyRow("张三", "2020级")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, err := buildXLSXReader(tc.layout.headers(), [][]string{tc.row})
			if err != nil {
				t.Fatalf("build xlsx: %v", err)
			}
			store := &fakeAlumniStore{}
			result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(
				context.Background(),
				common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin},
				&targetDomainID,
				reader,
			)
			if err != nil {
				t.Fatalf("Import() error = %v", err)
			}
			if result.Success != 1 || len(result.Errors) != 0 {
				t.Fatalf("unexpected import result: %+v", result)
			}
			if len(store.batchInputs) != 1 || len(store.batchInputs[0].Enrollments) != 1 {
				t.Fatalf("expected one profile with one enrollment, got %+v", store.batchInputs)
			}
			input := store.batchInputs[0]
			enrollment := input.Enrollments[0]
			if input.Personal.Name != "张三" || enrollment.Grade != "2020级" ||
				enrollment.TrainingLevel != common.TrainingLevelMaster || enrollment.DataDomainID != targetDomainID {
				t.Fatalf("unexpected imported row: %+v", input)
			}
		})
	}
}

func TestParseImportRowSupportsCurrentAndLegacyLayouts(t *testing.T) {
	current := parseImportRow(currentRow("张三", "硕士", "2020级", "mpa"), currentAlumniSheetLayout)
	if current.personal.Name != "张三" || current.enrollment.Grade != "2020级" ||
		current.enrollment.TrainingLevel != common.TrainingLevelMaster {
		t.Fatalf("unexpected current parse: %+v", current)
	}

	legacy := parseImportRow(legacyRow("王五", "2022级"), legacyAlumniSheetLayout)
	if legacy.personal.Name != "王五" || legacy.enrollment.Grade != "2022级" ||
		legacy.enrollment.ClassName != nil || legacy.personal.Mobile != nil {
		t.Fatalf("unexpected legacy parse: %+v", legacy)
	}

	short := parseImportRow([]string{"测试"}, legacyAlumniSheetLayout)
	if short.personal.Name != "测试" || short.enrollment.Grade != "" {
		t.Fatalf("unexpected short row parse: %+v", short)
	}
}

func TestImportAcceptsDataDomainCodeNameAndID(t *testing.T) {
	cases := []struct {
		name  string
		value string
	}{
		{name: "code", value: "mpa"},
		{name: "code is case insensitive", value: "MPA"},
		{name: "display name", value: "MPA专业学位研究生"},
		{name: "numeric id", value: "2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{currentRow("张三", "硕士", "2020级", tc.value)})
			if err != nil {
				t.Fatalf("build xlsx: %v", err)
			}
			store := &fakeAlumniStore{}
			result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(
				context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, nil, reader)
			if err != nil {
				t.Fatalf("Import() error = %v", err)
			}
			if result.Success != 1 || len(store.batchInputs) != 1 {
				t.Fatalf("unexpected import result: %+v", result)
			}
			if domain := store.batchInputs[0].Enrollments[0].DataDomainID; domain != 2 {
				t.Fatalf("data domain = %d, want 2", domain)
			}
		})
	}
}

func TestImportInvalidDataDomainListsOptions(t *testing.T) {
	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{currentRow("张三", "硕士", "2020级", "unknown")})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	result, err := NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, nil, reader)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 0 || len(result.Errors) != 1 {
		t.Fatalf("unexpected import result: %+v", result)
	}
	message := result.Errors[0].Message
	if !strings.Contains(message, "可选值") || !strings.Contains(message, "undergraduate（本科生）") || !strings.Contains(message, "mpa（MPA专业学位研究生）") {
		t.Fatalf("expected actionable domain error, got %q", message)
	}
}

func TestImportRequiresDomainColumnWithoutTargetDomain(t *testing.T) {
	reader, err := buildXLSXReader(legacyAlumniSheetLayout.headers(), [][]string{{"张三", "2020级"}})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	_, err = NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, nil, reader)
	if !errors.Is(err, common.ErrImportDomainRequired) {
		t.Fatalf("Import() error = %v, want ErrImportDomainRequired", err)
	}
}

func TestImportTemplateExplainsDomainsAndLevelsAndExampleIsImportable(t *testing.T) {
	template, err := buildTemplateXLSX()
	if err != nil {
		t.Fatalf("build template: %v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(template.Data))
	if err != nil {
		t.Fatalf("open template: %v", err)
	}
	defer f.Close()

	rows, err := f.GetRows("Sheet1")
	if err != nil {
		t.Fatalf("read data sheet: %v", err)
	}
	if len(rows) != 1 || len(rows[0]) != len(currentAlumniSheetLayout.headers()) {
		t.Fatalf("unexpected template data sheet: %d rows", len(rows))
	}
	if rows[0][len(rows[0])-1] != "所属领域" {
		t.Fatalf("expected 所属领域 header, got %q", rows[0][len(rows[0])-1])
	}

	notes, err := f.GetRows("填写说明")
	if err != nil {
		t.Fatalf("read note sheet: %v", err)
	}
	var noteText strings.Builder
	for _, row := range notes {
		noteText.WriteString(strings.Join(row, " "))
		noteText.WriteString("\n")
	}
	for _, want := range []string{"undergraduate", "academic_graduate", "mpa", "MPA专业学位研究生", "示例校友", "2024", "数字 ID", "培养层次", "不凭姓名、手机号或邮箱自动归并", "编辑既有校友"} {
		if !strings.Contains(noteText.String(), want) {
			t.Fatalf("template guide missing %q: %s", want, noteText.String())
		}
	}

	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{currentRow("示例校友", "硕士", "2024", "mpa")})
	if err != nil {
		t.Fatalf("build example xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, nil, reader)
	if err != nil {
		t.Fatalf("example row import failed: %v", err)
	}
	if result.Success != 1 {
		t.Fatalf("example row should import successfully: %+v", result)
	}
}

func TestImportTemplateBlankRowIsRejected(t *testing.T) {
	template, err := buildTemplateXLSX()
	if err != nil {
		t.Fatalf("build template: %v", err)
	}
	_, err = NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, nil, bytes.NewReader(template.Data))
	if !errors.Is(err, common.ErrImportNoDataRows) {
		t.Fatalf("Import() error = %v, want ErrImportNoDataRows", err)
	}
}

func TestSingleDomainAdminDomainRules(t *testing.T) {
	crossDomain := currentRow("跨域校友", "硕士", "2020级", "mpa")
	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{crossDomain})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 2, Role: common.RoleAdmin, DomainIDs: []uint64{1}}, nil, reader)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 0 || len(result.Errors) != 1 || !strings.Contains(result.Errors[0].Message, "不一致") {
		t.Fatalf("cross-domain row should be rejected, got %+v", result)
	}
	if len(store.batchInputs) != 0 {
		t.Fatalf("cross-domain row must not be created: %+v", store.batchInputs)
	}

	matching, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{currentRow("MPA校友", "硕士", "2020级", "mpa")})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store = &fakeAlumniStore{}
	result, err = NewAlumniService(store, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 2, Role: common.RoleAdmin, DomainIDs: []uint64{2}}, nil, matching)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 1 || len(store.batchInputs) != 1 || store.batchInputs[0].Enrollments[0].DataDomainID != 2 {
		t.Fatalf("matching row should import into domain 2, got %+v / %+v", result, store.batchInputs)
	}

	blank, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{currentRow("空白领域校友", "本科", "2020级", "")})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store = &fakeAlumniStore{}
	result, err = NewAlumniService(store, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 2, Role: common.RoleAdmin, DomainIDs: []uint64{1}}, nil, blank)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 1 || len(store.batchInputs) != 1 || store.batchInputs[0].Enrollments[0].DataDomainID != 1 {
		t.Fatalf("blank domain should use the only authorized domain, got %+v / %+v", result, store.batchInputs)
	}

	unauthorizedTarget, err := buildXLSXReader(legacyAlumniSheetLayout.headers(), [][]string{{"张三", "2020级"}})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	otherDomainID := uint64(2)
	_, err = NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 2, Role: common.RoleAdmin, DomainIDs: []uint64{1}}, &otherDomainID, unauthorizedTarget)
	if !errors.Is(err, common.ErrPermissionDenied) {
		t.Fatalf("Import() error = %v, want ErrPermissionDenied", err)
	}
}

func TestImportRejectsDisabledDataDomain(t *testing.T) {
	domains := &fakeImportDataDomainStore{domains: []*model.DataDomain{
		{ID: 1, Code: common.DataDomainUndergraduate, Name: "本科生", Status: common.DataDomainStatusActive},
		{ID: 3, Code: "legacy_program", Name: "历史项目", Status: common.DataDomainStatusDisabled},
	}}
	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{currentRow("历史校友", "硕士", "2010级", "legacy_program")})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	result, err := NewAlumniService(&fakeAlumniStore{}, nil, domains).Import(
		context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, nil, reader)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 0 || len(result.Errors) != 1 || !strings.Contains(result.Errors[0].Message, "已停用") {
		t.Fatalf("expected disabled domain message, got %+v", result)
	}
}

func TestImportRestoresFormulaGuardPrefixes(t *testing.T) {
	cases := map[string]string{
		"'=SUM(A1:A2)":    "=SUM(A1:A2)",
		"'+8613800000000": "+8613800000000",
		"'-1":             "-1",
		"'@user":          "@user",
		"'normal":         "'normal",
	}
	var b strings.Builder
	b.WriteString(strings.Join(currentAlumniSheetLayout.headers(), ","))
	b.WriteString("\n")
	for name := range cases {
		b.WriteString(strings.Join(currentRow(name, "本科", "2020级", "undergraduate"), ","))
		b.WriteString("\n")
	}

	store := &fakeAlumniStore{}
	result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, nil, strings.NewReader(b.String()))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != len(cases) || len(store.batchInputs) != len(cases) {
		t.Fatalf("unexpected import result: %+v", result)
	}
	got := make(map[string]bool, len(store.batchInputs))
	for _, input := range store.batchInputs {
		got[input.Personal.Name] = true
	}
	for input, want := range cases {
		if !got[want] {
			t.Fatalf("input %q was not restored to %q; got %v", input, want, got)
		}
	}
}

func TestImportCSVRowLimit(t *testing.T) {
	line := strings.Join(currentRow("张三", "本科", "2020级", "undergraduate"), ",") + "\n"
	var b strings.Builder
	b.WriteString(strings.Join(currentAlumniSheetLayout.headers(), ","))
	b.WriteString("\n")
	for i := 0; i < maxImportDataRows+1; i++ {
		b.WriteString(line)
	}

	_, err := NewAlumniService(&fakeAlumniStore{}, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, nil, strings.NewReader(b.String()))
	if !errors.Is(err, common.ErrImportRowLimit) {
		t.Fatalf("Import() error = %v, want ErrImportRowLimit", err)
	}
}

func TestImportDatabaseUnavailable(t *testing.T) {
	reader, err := buildXLSXReader(legacyAlumniSheetLayout.headers(), [][]string{{"张三", "2020级"}})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	_, err = importAsSuperAdmin(NewAlumniService(nil, nil), reader)
	if err != common.ErrDatabaseUnavailable {
		t.Fatalf("expected database unavailable, got %v", err)
	}
}

func TestImportExplicitTargetDomainIgnoresDomainColumn(t *testing.T) {
	reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{
		currentRow("目标域校友", "本科", "2020级", "mpa"),
		currentRow("不匹配校友", "硕士", "2020级", "mpa"),
	})
	if err != nil {
		t.Fatalf("build xlsx: %v", err)
	}
	store := &fakeAlumniStore{}
	targetDomainID := uint64(1)
	result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(
		context.Background(), common.AccessContext{UserID: 1, Role: common.RoleSuperAdmin}, &targetDomainID, reader)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	if result.Success != 1 || len(store.batchInputs) != 1 || len(result.Errors) != 1 || result.Errors[0].Row != 3 || !strings.Contains(result.Errors[0].Message, "不匹配") {
		t.Fatalf("unexpected import result: %+v", result)
	}
	if got := store.batchInputs[0].Enrollments[0].DataDomainID; got != targetDomainID {
		t.Fatalf("explicit target domain should win over file column: got %d, want %d", got, targetDomainID)
	}
}

func TestImportPreservesConflictingPersonalRows(t *testing.T) {
	for _, contact := range []string{"mobile", "email"} {
		t.Run(contact, func(t *testing.T) {
			first := currentRow("张三", "本科", "2015", "undergraduate")
			second := currentRow("张三", "硕士", "2019", "academic_graduate")
			first[13], second[13] = "男", "女"
			first[15], second[15] = "first@example.com", "second@example.com"
			if contact == "mobile" {
				first[14], second[14] = "13800000001", "13800000001"
			} else {
				first[15], second[15] = "same@example.com", "same@example.com"
			}
			reader, err := buildXLSXReader(currentAlumniSheetLayout.headers(), [][]string{first, second})
			if err != nil {
				t.Fatal(err)
			}
			store := &fakeAlumniStore{}
			result, err := NewAlumniService(store, nil, testDataDomainStore()).Import(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin, UserID: 1}, nil, reader)
			if err != nil || result.Success != 2 || len(store.batchInputs) != 2 {
				t.Fatalf("rows merged or rejected: result=%+v inputs=%+v err=%v", result, store.batchInputs, err)
			}
			if *store.batchInputs[0].Personal.Gender == *store.batchInputs[1].Personal.Gender || *store.batchInputs[0].Personal.Email != first[15] || *store.batchInputs[1].Personal.Email != second[15] {
				t.Fatalf("lost conflicting personal values: %+v", store.batchInputs)
			}
		})
	}
}
