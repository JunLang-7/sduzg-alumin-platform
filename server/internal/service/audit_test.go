package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/dto"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/repository"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
)

type fakeAuditStore struct {
	items       []repository.AuditEntry
	total       int64
	listErr     error
	detail      *repository.AuditEntry
	detailErr   error
	listQuery   do.AuditQuery
	listScope   visibility.Scope
	detailQuery uint64
	detailScope visibility.Scope
}

func (s *fakeAuditStore) List(_ context.Context, query do.AuditQuery, scope visibility.Scope) ([]repository.AuditEntry, int64, error) {
	s.listQuery = query
	s.listScope = scope
	return s.items, s.total, s.listErr
}

func (s *fakeAuditStore) GetByID(_ context.Context, id uint64, query do.AuditQuery, scope visibility.Scope) (*repository.AuditEntry, error) {
	s.detailQuery = id
	s.listQuery = query
	s.detailScope = scope
	return s.detail, s.detailErr
}

type fakeAuditAlumniStore struct {
	*fakeAlumniStore
	profile     *model.AlumniProfile
	enrollments []*model.AlumniEnrollment
	getScope    visibility.Scope
	err         error
}

func (s *fakeAuditAlumniStore) GetDetail(_ context.Context, id uint64, scope visibility.Scope) (*do.AlumniRecord, error) {
	s.getScope = scope
	if s.err != nil {
		return nil, s.err
	}
	if s.profile == nil || s.profile.ID != id {
		return nil, common.ErrAlumniNotFound
	}
	return &do.AlumniRecord{Profile: s.profile, Enrollments: s.enrollments}, nil
}

func TestMapAuditChangeMasksSensitiveValues(t *testing.T) {
	change := mapAuditChange(AuditChange{
		FieldName:  "mobile",
		FieldLabel: "手机号",
		OldValue:   "13812345678",
		NewValue:   "13987654321",
	})
	if !change.Sensitive {
		t.Fatal("expected mobile change to be marked sensitive")
	}
	if change.OldValue != "已填写" || change.NewValue != "已修改" || change.CurrentValue != "已修改" {
		t.Fatalf("unexpected masked values: %+v", change)
	}
}

func TestMapAuditChangePreservesNonSensitiveValues(t *testing.T) {
	change := mapAuditChange(AuditChange{
		FieldName:    "work_unit",
		FieldLabel:   "工作单位",
		OldValue:     "山东某单位",
		NewValue:     "济南某单位",
		CurrentValue: "济南某单位",
	})
	if !change.Sensitive {
		t.Fatal("expected work unit change to be marked sensitive")
	}
	if change.OldValue != "已填写" || change.NewValue != "已修改" || change.CurrentValue != "已修改" {
		t.Fatalf("unexpected masked values: %+v", change)
	}
}

func TestMapAuditChangeMasksAllSensitiveFields(t *testing.T) {
	for _, field := range []string{"mobile", "email", "work_unit", "position", "mailing_address"} {
		t.Run(field, func(t *testing.T) {
			change := mapAuditChange(AuditChange{
				FieldName:    field,
				OldValue:     "旧敏感值",
				NewValue:     "新敏感值",
				CurrentValue: "新敏感值",
			})
			if !change.Sensitive {
				t.Fatalf("field %q was not marked sensitive", field)
			}
			if change.OldValue != "已填写" || change.NewValue != "已修改" || change.CurrentValue != "已修改" {
				t.Fatalf("field %q was not masked: %+v", field, change)
			}
		})
	}
}

func TestAuditServiceListPassesFiltersAndMapsOperation(t *testing.T) {
	operatorName := "张三"
	targetName := "王海宁"
	targetID := uint64(88)
	createdAt := time.Date(2026, 9, 5, 10, 21, 0, 0, time.UTC)
	detail := `{"schema_version":1,"operator_name":"张三","operator_role_label":"子管理员","target_name":"王海宁","target_meta":"2020级","management_scope":"MPA专业学位研究生","source":"admin","status":"applied"}`
	store := &fakeAuditStore{
		items: []repository.AuditEntry{{
			ID:           17,
			OperatorRole: common.RoleAdmin,
			Action:       AuditActionUpdate,
			TargetType:   "alumni_profile",
			TargetID:     &targetID,
			Detail:       &detail,
			CreatedAt:    createdAt,
			OperatorName: &operatorName,
			TargetName:   &targetName,
		}},
		total: 1,
	}

	pager, err := NewAuditService(store).List(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin}, dto.AuditListRequest{
		Page:            2,
		PageSize:        10,
		StartDate:       "2026-09-01",
		EndDate:         "2026-09-05",
		ManagementScope: " MPA专业学位研究生 ",
		Action:          " update ",
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if store.listQuery.Action != AuditActionUpdate || store.listQuery.ManagementScope != "MPA专业学位研究生" {
		t.Fatalf("unexpected normalized filters: %+v", store.listQuery)
	}
	if store.listQuery.StartAt == nil || store.listQuery.EndAt == nil {
		t.Fatalf("expected date range in query: %+v", store.listQuery)
	}
	if len(pager.Items) != 1 || pager.Total != 1 {
		t.Fatalf("unexpected pager: %+v", pager)
	}
	item := pager.Items[0]
	if item.ID != 17 || item.Operator != "张三" || item.OperatorRoleLabel != "子管理员" || item.TargetName != "王海宁" || item.Action != AuditActionUpdate {
		t.Fatalf("unexpected mapped operation: %+v", item)
	}
	if len(item.Changes) != 0 {
		t.Fatalf("list item should not include field diff: %+v", item.Changes)
	}
}

func TestAuditServiceListMapsDetailScalarColumns(t *testing.T) {
	operatorName := "张三"
	operatorRoleLabel := "子管理员"
	detailTargetID := uint64(99)
	targetName := "王海宁"
	targetMeta := "2020级 · 公共管理"
	managementScope := "MPA专业学位研究生"
	source := "admin_import"
	reason := "导入校友档案"
	status := "applied"

	store := &fakeAuditStore{
		items: []repository.AuditEntry{{
			ID:                      23,
			OperatorRole:            common.RoleAdmin,
			Action:                  AuditActionImport,
			TargetType:              auditTargetBatch,
			CreatedAt:               time.Date(2026, 9, 5, 10, 21, 0, 0, time.UTC),
			DetailOperatorName:      &operatorName,
			DetailOperatorRoleLabel: &operatorRoleLabel,
			DetailTargetID:          &detailTargetID,
			DetailTargetName:        &targetName,
			DetailTargetMeta:        &targetMeta,
			DetailManagementScope:   &managementScope,
			DetailSource:            &source,
			DetailReason:            &reason,
			DetailStatus:            &status,
		}},
		total: 1,
	}

	pager, err := NewAuditService(store).List(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin}, dto.AuditListRequest{})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(pager.Items) != 1 {
		t.Fatalf("unexpected pager: %+v", pager)
	}
	item := pager.Items[0]
	if item.Operator != operatorName || item.OperatorRoleLabel != operatorRoleLabel {
		t.Fatalf("unexpected operator mapping: %+v", item)
	}
	if item.TargetID == nil || *item.TargetID != detailTargetID {
		t.Fatalf("target id = %+v, want %d", item.TargetID, detailTargetID)
	}
	if item.TargetName != targetName || item.TargetMeta != targetMeta || item.ManagementScope != managementScope {
		t.Fatalf("unexpected target mapping: %+v", item)
	}
	if item.Source != source || item.Reason != reason || item.Status != status {
		t.Fatalf("unexpected detail scalar mapping: %+v", item)
	}
	if len(item.Changes) != 0 || len(item.BatchCreatedAlumni) != 0 {
		t.Fatalf("list item should not include detail payload: %+v", item)
	}
}

func TestAuditServiceBatchDetailReportsTruncation(t *testing.T) {
	detail := `{"schema_version":1,"target_name":"校友档案批量导入","batch_created_alumni":[{"id":401,"name":"周七"},{"id":402,"name":"周八"}],"batch_created_alumni_total":5000,"batch_created_alumni_truncated":true}`
	store := &fakeAuditStore{detail: &repository.AuditEntry{
		ID:         24,
		Action:     AuditActionImport,
		TargetType: auditTargetBatch,
		Detail:     &detail,
	}}

	item, err := NewAuditService(store).Detail(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin}, 24, nil)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if len(item.BatchCreatedAlumni) != 2 || item.BatchCreatedAlumniTotal != 5000 || !item.BatchCreatedAlumniTruncated {
		t.Fatalf("unexpected truncation metadata: %+v", item)
	}
}

func TestAuditServiceBatchDetailFallsBackForLegacyRecords(t *testing.T) {
	detail := `{"schema_version":1,"batch_created_alumni":[{"id":401,"name":"周七"}]}`
	store := &fakeAuditStore{detail: &repository.AuditEntry{
		ID:         25,
		Action:     AuditActionImport,
		TargetType: auditTargetBatch,
		Detail:     &detail,
	}}

	item, err := NewAuditService(store).Detail(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin}, 25, nil)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if item.BatchCreatedAlumniTotal != 1 || item.BatchCreatedAlumniTruncated {
		t.Fatalf("legacy record should not be marked truncated: %+v", item)
	}
}

func TestAuditServiceBatchDetailProjectsSelectedProfile(t *testing.T) {
	detail := `{
		"target_name":"校友档案批量导入","target_meta":"3 条校友档案",
		"batch_member_domains":{"701":2,"702":2,"703":2},
		"batch_created_alumni":[
			{"id":701,"name":"测试档案甲","target_meta":"2020级","field_values":{"grade":"2020级","email":"private@example.test"}},
			{"id":702,"name":"测试档案乙","target_meta":"2021级","field_values":{"grade":"2021级"}}
		],
		"batch_created_alumni_total":3,
		"batch_created_alumni_truncated":true,
		"changes":[{"field_name":"grade","new_value":"批次级明细"}]
	}`
	for _, tc := range []struct {
		name         string
		profileID    uint64
		wantSnapshot bool
	}{
		{name: "with snapshot", profileID: 701, wantSnapshot: true},
		{name: "without snapshot", profileID: 703},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeAuditStore{detail: &repository.AuditEntry{
				ID: 25, Action: AuditActionImport, TargetType: auditTargetBatch, Detail: &detail,
			}}
			alumni := &fakeAuditAlumniStore{err: errors.New("profile-scoped detail should use the saved snapshot")}
			service := NewAuditService(store, alumni)
			item, err := service.Detail(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin}, 25, &tc.profileID)
			if err != nil {
				t.Fatalf("Detail() error = %v", err)
			}
			if store.listQuery.TargetID == nil || *store.listQuery.TargetID != tc.profileID {
				t.Fatalf("detail query must be scoped to the selected profile: %+v", store.listQuery)
			}
			if item.TargetID == nil || *item.TargetID != tc.profileID || item.Action != AuditActionImport ||
				len(item.Changes) != 0 || item.BatchCreatedAlumniTruncated {
				t.Fatalf("unexpected scoped batch detail: %+v", item)
			}
			if !tc.wantSnapshot {
				if item.TargetName != "校友档案" || item.TargetMeta != "" ||
					len(item.BatchCreatedAlumni) != 0 || item.BatchCreatedAlumniTotal != 0 || len(item.BatchImportFields) != 0 {
					t.Fatalf("expected import summary without a snapshot: %+v", item)
				}
				return
			}
			if item.TargetName != "测试档案甲" || item.TargetMeta != "2020级" ||
				len(item.BatchCreatedAlumni) != 1 || item.BatchCreatedAlumniTotal != 1 {
				t.Fatalf("expected only the selected snapshot: %+v", item)
			}
			snapshot := item.BatchCreatedAlumni[0]
			if snapshot.ID != tc.profileID || snapshot.FieldValues["grade"] != "2020级" {
				t.Fatalf("unexpected snapshot: %+v", snapshot)
			}
			for _, field := range auditBatchSensitiveFields {
				if _, ok := snapshot.FieldValues[field.FieldName]; ok {
					t.Fatalf("scoped snapshot contains sensitive field %q", field.FieldName)
				}
			}
			if len(item.BatchImportFields) != len(auditBatchPublicFields) {
				t.Fatalf("expected only public fields: %+v", item.BatchImportFields)
			}
		})
	}
}

func TestAuditServiceDetailMapsAndMasksFieldDiff(t *testing.T) {
	targetID := uint64(88)
	detail := `{"schema_version":1,"operator_name":"李四","operator_role_label":"子管理员","target_name":"王海宁","management_scope":"本科生","source":"admin","changes":[{"field_name":"work_unit","field_label":"工作单位","old_value":"旧单位","new_value":"新单位","current_value":"新单位"},{"field_name":"mobile","field_label":"手机号","old_value":"13800000000","new_value":"13900000000"}]}`
	store := &fakeAuditStore{
		detail: &repository.AuditEntry{ID: 19, Action: AuditActionUpdate, OperatorRole: common.RoleAdmin, TargetType: "alumni_profile", TargetID: &targetID, Detail: &detail},
	}

	item, err := NewAuditService(store).Detail(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin}, 19, nil)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if store.detailQuery != 19 || item.TargetName != "王海宁" || item.ManagementScope != "本科生" {
		t.Fatalf("unexpected detail header: %+v", item)
	}
	if len(item.Changes) != 2 {
		t.Fatalf("changes = %d, want 2", len(item.Changes))
	}
	if !item.Changes[0].Sensitive || item.Changes[0].OldValue != "已填写" || item.Changes[0].NewValue != "已修改" {
		t.Fatalf("work unit diff was not masked: %+v", item.Changes[0])
	}
	if !item.Changes[1].Sensitive || item.Changes[1].OldValue != "已填写" || item.Changes[1].NewValue != "已修改" {
		t.Fatalf("sensitive diff was not masked: %+v", item.Changes[1])
	}
}

func TestAuditServiceBatchDetailHidesSensitiveFieldsWithoutPermission(t *testing.T) {
	detail := `{"schema_version":1,"target_name":"校友档案批量导入","batch_created_alumni":[{"id":401,"name":"周七","target_meta":"2020级 · 公共管理","field_values":{"name":"周七","grade":"2020级","mobile":"13800000000","email":"secret@example.com","work_unit":"山东某单位","position":"主任","mailing_address":"济南市"}}],"batch_hidden_sensitive_count":5}`
	store := &fakeAuditStore{detail: &repository.AuditEntry{
		ID:         21,
		Action:     AuditActionImport,
		TargetType: auditTargetBatch,
		Detail:     &detail,
	}}

	item, err := NewAuditService(store).Detail(context.Background(), common.AccessContext{Role: common.RoleAdmin, DomainIDs: []uint64{2}}, 21, nil)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if len(item.BatchImportFields) != len(auditBatchPublicFields) {
		t.Fatalf("visible batch fields = %d, want %d: %+v", len(item.BatchImportFields), len(auditBatchPublicFields), item.BatchImportFields)
	}
	if len(item.BatchCreatedAlumni) != 1 {
		t.Fatalf("batch records = %d, want 1", len(item.BatchCreatedAlumni))
	}
	for _, field := range auditBatchSensitiveFields {
		if _, ok := item.BatchCreatedAlumni[0].FieldValues[field.FieldName]; ok {
			t.Fatalf("unauthorized detail exposed sensitive field %q: %+v", field.FieldName, item.BatchCreatedAlumni[0].FieldValues)
		}
	}
	if item.BatchHiddenSensitiveCount != len(auditBatchSensitiveFields) {
		t.Fatalf("hidden sensitive count = %d, want %d", item.BatchHiddenSensitiveCount, len(auditBatchSensitiveFields))
	}
}

func TestAuditServiceBatchDetailLoadsCompleteSensitiveFieldsWithPermission(t *testing.T) {
	mobile := "13800000000"
	email := "zhouqi@example.com"
	workUnit := "山东某单位"
	position := "主任"
	address := "济南市历下区"
	alumniStore := &fakeAuditAlumniStore{
		fakeAlumniStore: &fakeAlumniStore{},
		profile: &model.AlumniProfile{
			ID:             401,
			Name:           "周七",
			Mobile:         &mobile,
			Email:          &email,
			WorkUnit:       &workUnit,
			Position:       &position,
			MailingAddress: &address,
		},
	}
	detail := `{"schema_version":1,"target_name":"校友档案批量导入","batch_created_alumni":[{"id":401,"name":"周七","target_meta":"2020级 · 公共管理","field_values":{"name":"周七","grade":"2020级"}}],"batch_hidden_sensitive_count":5}`
	store := &fakeAuditStore{detail: &repository.AuditEntry{
		ID:         22,
		Action:     AuditActionImport,
		TargetType: auditTargetBatch,
		Detail:     &detail,
	}}
	access := common.AccessContext{
		Role:        common.RoleAdmin,
		DomainIDs:   []uint64{2},
		Permissions: map[string]bool{common.PermissionAlumniSensitiveRead: true},
	}

	item, err := NewAuditService(store, alumniStore).Detail(context.Background(), access, 22, nil)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if len(item.BatchImportFields) != len(auditBatchPublicFields)+len(auditBatchSensitiveFields) {
		t.Fatalf("authorized batch fields = %d, want %d: %+v", len(item.BatchImportFields), len(auditBatchPublicFields)+len(auditBatchSensitiveFields), item.BatchImportFields)
	}
	values := item.BatchCreatedAlumni[0].FieldValues
	for field, want := range map[string]string{
		"mobile":          mobile,
		"email":           email,
		"work_unit":       workUnit,
		"position":        position,
		"mailing_address": address,
	} {
		if values[field] != want {
			t.Fatalf("authorized field %q = %q, want %q; values=%+v", field, values[field], want, values)
		}
	}
	if !alumniStore.getScope.Allows(2) || alumniStore.getScope.Allows(3) || alumniStore.getScope.IsAll() {
		t.Fatalf("authorized lookup used unexpected scope: %+v", alumniStore.getScope)
	}
}

func TestAuditServiceDetailPropagatesNotFound(t *testing.T) {
	store := &fakeAuditStore{detailErr: common.ErrAuditNotFound}
	_, err := NewAuditService(store).Detail(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin}, 404, nil)
	if !errors.Is(err, common.ErrAuditNotFound) {
		t.Fatalf("Detail() error = %v, want ErrAuditNotFound", err)
	}
}

func TestAuditServiceRestrictsAdminHistoryToAssignedDomains(t *testing.T) {
	store := &fakeAuditStore{}
	access := common.AccessContext{Role: common.RoleAdmin, DomainIDs: []uint64{2, 7}}

	_, err := NewAuditService(store).List(context.Background(), access, dto.AuditListRequest{})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	scope := store.listScope
	if scope.IsAll() || scope.IsNone() {
		t.Fatalf("expected admin audit scope to be limited to assigned domains: %+v", scope)
	}
	if !scope.Allows(2) || !scope.Allows(7) || scope.Allows(3) {
		t.Fatalf("unexpected scoped audit access: %+v", scope)
	}
}

func TestAuditServicePassesEmptyScopeForAdminWithoutDomains(t *testing.T) {
	store := &fakeAuditStore{detail: &repository.AuditEntry{ID: 19}}

	_, err := NewAuditService(store).List(context.Background(), common.AccessContext{Role: common.RoleAdmin}, dto.AuditListRequest{})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if !store.listScope.IsNone() {
		t.Fatalf("admin without domains must get an empty audit scope: %+v", store.listScope)
	}

	_, err = NewAuditService(store).Detail(context.Background(), common.AccessContext{Role: common.RoleAdmin}, 19, nil)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if !store.detailScope.IsNone() {
		t.Fatalf("admin without domains must get an empty detail scope: %+v", store.detailScope)
	}
}

func TestAuditServiceAllowsSuperAdminHistoryAcrossDomains(t *testing.T) {
	store := &fakeAuditStore{detail: &repository.AuditEntry{ID: 19}}

	_, err := NewAuditService(store).List(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin}, dto.AuditListRequest{})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if !store.listScope.IsAll() {
		t.Fatalf("super admin history should not be restricted to assigned domains: %+v", store.listScope)
	}

	_, err = NewAuditService(store).Detail(context.Background(), common.AccessContext{Role: common.RoleSuperAdmin}, 19, nil)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if !store.detailScope.IsAll() {
		t.Fatalf("super admin detail should not be restricted to assigned domains: %+v", store.detailScope)
	}
}

func TestAuditServiceFileChangesRespectFilePermission(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		store := &fakeAuditStore{detail: &repository.AuditEntry{ID: 19, Action: AuditActionUpdate, TargetType: auditTargetAlumni, TargetID: new(uint64(9)), Detail: new(`{"changes":[{"field_name":"degree_archive","old_value":"旧学位.pdf","new_value":"新学位.pdf"},{"field_name":"academic_record","new_value":"学籍.pdf"}]}`)}}
		access := common.AccessContext{Role: common.RoleAdmin, DomainIDs: []uint64{3}, Permissions: map[string]bool{common.PermissionAlumniFilesManage: allowed}}
		item, err := NewAuditService(store).Detail(context.Background(), access, 19, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(item.Changes) != 2 {
			t.Fatalf("missing file changes: %+v", item)
		}
		if allowed {
			if item.Changes[0].OldValue != "旧学位.pdf" || item.Changes[0].NewValue != "新学位.pdf" {
				t.Fatalf("lost authorized file names: %+v", item.Changes)
			}
		} else {
			for _, change := range item.Changes {
				if strings.Contains(change.OldValue+change.NewValue+change.CurrentValue, ".pdf") {
					t.Fatalf("file name leaked without permission: %+v", change)
				}
			}
		}
	}
}
