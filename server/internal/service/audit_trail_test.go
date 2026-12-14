package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/dto"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
)

type captureLogWriter struct {
	logs []*model.OperationLog
}

func (w *captureLogWriter) Write(_ context.Context, log *model.OperationLog) error {
	w.logs = append(w.logs, log)
	return nil
}

func auditTrailForTest(writer AuditEventWriter, logs OperationLogWriter) *AuditTrail {
	users := &fakeUserStore{usersByID: map[uint64]*model.User{7: auditOperatorUser()}}
	return NewAuditTrail(writer, logs, users, testDataDomainStore())
}

// buildImportAuditForTest 供导入测试按变更集构造审计日志，与导入写入路径共用同一实现。
func buildImportAuditForTest(operator common.AccessContext, inputs []do.AlumniCreateInput, createdIDs []uint64, detail importAuditDetail) (*model.OperationLog, error) {
	changeSet := newImportAuditChangeSet(inputs, &dto.AlumniImportResult{Total: detail.Total, Success: detail.Success})
	changeSet, err := changeSet.WithCreatedProfileIDs(createdIDs)
	if err != nil {
		return nil, err
	}
	return NewAuditTrail(nil, nil, nil, nil).ImportLog(context.Background(), operator, changeSet)
}

func TestAuditTrailProfileChangeSetOnlyCarriesChangedFields(t *testing.T) {
	oldUnit := "旧单位"
	newUnit := "新单位"
	before := &model.AlumniProfile{ID: 42, Name: "张三", WorkUnit: &oldUnit}
	after := &model.AlumniProfile{ID: 42, Name: "张三", WorkUnit: &newUnit}

	writer := &captureAuditWriter{}
	auditTrailForTest(writer, nil).Record(context.Background(), auditOperator(), AuditChangeSet{
		Action:  AuditActionUpdate,
		Source:  "admin",
		Reason:  "管理员修改个人信息",
		Profile: &AuditProfileChange{Before: before, After: after},
	})
	if len(writer.events) != 1 {
		t.Fatalf("audit events = %d, want 1", len(writer.events))
	}
	event := writer.events[0]
	if len(event.Changes) != 1 || event.Changes[0].FieldName != "work_unit" || event.Changes[0].FieldLabel != "工作单位" {
		t.Fatalf("change set should only include the changed field: %+v", event.Changes)
	}
	if event.TargetName != before.Name || event.TargetID == nil || *event.TargetID != before.ID {
		t.Fatalf("unexpected audit target: %+v", event)
	}
}

func TestAuditTrailProfileChangeSetTracksAllRegisteredFields(t *testing.T) {
	before := &model.AlumniProfile{ID: 42, Name: "张三"}
	after := &model.AlumniProfile{
		ID:             42,
		Name:           "张三",
		Industry:       ptr("教育"),
		WorkUnit:       ptr("山东大学"),
		Position:       ptr("主任"),
		MailingAddress: ptr("济南市"),
		Gender:         ptr("男"),
		Mobile:         ptr("13800000000"),
		Email:          ptr("zhangsan@example.com"),
	}
	values := profileAuditFieldValues(AuditActionUpdate, before, after)
	if len(values) != len(personalAuditFields)-1 {
		t.Fatalf("field values = %d, want all changed registered fields", len(values))
	}
	// 新增审计字段只需扩展字段表，构造结果自动带上标签与敏感标记。
	for _, value := range values {
		if value.Label == "" {
			t.Fatalf("field %q is missing its label", value.Field)
		}
	}
}

func TestAuditTrailSkipsUnchangedUpdate(t *testing.T) {
	profile := &model.AlumniProfile{ID: 42, Name: "张三", Status: common.AlumniStatusActive}
	enrollment := auditEnrollment(11, 42)

	writer := &captureAuditWriter{}
	trail := auditTrailForTest(writer, nil)
	trail.Record(context.Background(), auditOperator(), AuditChangeSet{
		Action:  AuditActionUpdate,
		Profile: &AuditProfileChange{Before: profile, After: profile},
	})
	trail.Record(context.Background(), auditOperator(), AuditChangeSet{
		Action:     AuditActionUpdate,
		Enrollment: &AuditEnrollmentChange{AlumniID: 42, AlumniName: profile.Name, Before: enrollment, After: enrollment},
	})
	if len(writer.events) != 0 {
		t.Fatalf("unchanged update wrote %d audit events: %+v", len(writer.events), writer.events)
	}

	// 删除是状态变化，没有字段差异也必须写入。
	trail.Record(context.Background(), auditOperator(), AuditChangeSet{
		Action:  AuditActionDelete,
		Profile: &AuditProfileChange{Before: profile},
	})
	if len(writer.events) != 1 || writer.events[0].Changes[0].FieldName != "status" {
		t.Fatalf("delete audit = %+v, want one status change", writer.events)
	}
}

func TestAuditTrailMasksSensitiveProfileValues(t *testing.T) {
	oldMobile := "13800000000"
	newMobile := "13900000000"
	writer := &captureAuditWriter{}
	auditTrailForTest(writer, nil).Record(context.Background(), auditOperator(), AuditChangeSet{
		Action: AuditActionUpdate,
		Profile: &AuditProfileChange{
			Before: &model.AlumniProfile{ID: 42, Name: "张三", Mobile: &oldMobile},
			After:  &model.AlumniProfile{ID: 42, Name: "张三", Mobile: &newMobile},
		},
	})
	if len(writer.events) != 1 || len(writer.events[0].Changes) != 1 {
		t.Fatalf("audit events = %+v, want one mobile change", writer.events)
	}
	change := writer.events[0].Changes[0]
	if !change.Sensitive || change.OldValue != "已填写" || change.NewValue != "已修改" {
		t.Fatalf("sensitive change was not masked: %+v", change)
	}
	payload, _ := json.Marshal(change)
	if strings.Contains(string(payload), oldMobile) || strings.Contains(string(payload), newMobile) {
		t.Fatalf("sensitive raw value leaked: %s", payload)
	}
}

func TestAuditTrailRecordsFileChangesInsideModule(t *testing.T) {
	enrollment := auditEnrollment(11, 42)
	writer := &captureAuditWriter{}
	auditTrailForTest(writer, nil).Record(context.Background(), auditOperator(), AuditChangeSet{
		Action: AuditActionUpdate,
		Enrollment: &AuditEnrollmentChange{
			AlumniID:   42,
			AlumniName: "张三",
			Before:     enrollment,
			After:      enrollment,
			Files: []do.AlumniFileChange{
				{EnrollmentID: 11, FileID: 42, FileType: common.FileTypeDegreeArchive, OriginalName: "学位证明.pdf"},
				{EnrollmentID: 11, FileID: 43, FileType: common.FileTypeAcademicRecord, OriginalName: "旧学籍.pdf", Removed: true},
			},
		},
	})
	if len(writer.events) != 1 {
		t.Fatalf("file-only update audit events = %d, want 1", len(writer.events))
	}
	event := writer.events[0]
	if len(event.Changes) != 2 {
		t.Fatalf("file changes = %+v, want two archive changes", event.Changes)
	}
	if event.Changes[0].FieldName != "degree_archive" || event.Changes[0].FieldLabel != "学位档案（本次移除 / 新增）" || event.Changes[0].NewValue != "学位证明.pdf（文件ID：42）" {
		t.Fatalf("unexpected degree archive change: %+v", event.Changes[0])
	}
	if event.Changes[1].FieldName != "academic_record" || event.Changes[1].OldValue != "旧学籍.pdf（文件ID：43）" {
		t.Fatalf("unexpected academic record change: %+v", event.Changes[1])
	}
	for _, change := range event.Changes {
		if change.CurrentValue != "" {
			t.Fatalf("file change %q should not carry a current value: %+v", change.FieldName, change)
		}
	}
	if event.EnrollmentLabel != "2020级级 · 硕士 · 学术学位研究生" {
		t.Fatalf("enrollment label = %q, want the domain name resolved inside the audit layer", event.EnrollmentLabel)
	}
}

func TestAuditTrailImportChangeSetWritesOneOperationLog(t *testing.T) {
	inputs := []do.AlumniCreateInput{{
		Personal: do.AlumniPersonalInput{Name: "张三", WorkUnit: ptr("山东大学")},
		Enrollments: []do.AlumniEnrollmentInput{{
			DataDomainID: 1, TrainingLevel: common.TrainingLevelMaster, Grade: "2020级", Major: ptr("公共管理"),
		}},
	}}
	changeSet := newImportAuditChangeSet(inputs, &dto.AlumniImportResult{Total: 1, Success: 1})
	changeSet, err := changeSet.WithCreatedProfileIDs([]uint64{501})
	if err != nil {
		t.Fatalf("WithCreatedProfileIDs() error = %v", err)
	}

	logs := &captureLogWriter{}
	auditTrailForTest(nil, logs).Record(context.Background(), common.AccessContext{UserID: 7, Role: common.RoleSuperAdmin}, changeSet)
	if len(logs.logs) != 1 {
		t.Fatalf("import audit logs = %d, want exactly one", len(logs.logs))
	}
	log := logs.logs[0]
	if log.Action != AuditActionImport || log.TargetType != auditTargetBatch || log.OperatorID != 7 || log.OperatorRole != common.RoleSuperAdmin || log.Detail == nil {
		t.Fatalf("unexpected import operation log: %+v", log)
	}
	if strings.Contains(*log.Detail, "山东大学") {
		t.Fatalf("import audit detail contains sensitive profile value: %s", *log.Detail)
	}
	var detail importAuditDetail
	if err := json.Unmarshal([]byte(*log.Detail), &detail); err != nil {
		t.Fatalf("parse import audit detail: %v", err)
	}
	if detail.Total != 1 || detail.Success != 1 || detail.Failed != 0 || !detail.SensitiveFieldsIncluded {
		t.Fatalf("unexpected import detail counters: %+v", detail)
	}
	if detail.ManagementScope != "本科生" {
		t.Fatalf("management scope = %q, want 本科生", detail.ManagementScope)
	}
	if len(detail.BatchMemberDomains) != 1 || detail.BatchMemberDomains[501] != 1 {
		t.Fatalf("batch member domains = %+v", detail.BatchMemberDomains)
	}
	if len(detail.BatchCreatedAlumni) != 1 || detail.BatchCreatedAlumni[0].Name != "张三" {
		t.Fatalf("batch snapshots = %+v", detail.BatchCreatedAlumni)
	}
}
