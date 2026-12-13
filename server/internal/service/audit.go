package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/dto"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/repository"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
)

// AuditService 提供操作历史查询，不提供历史记录修改、删除或恢复能力。
type AuditService struct {
	audits repository.AuditStore
	alumni repository.AlumniStore
}

func NewAuditService(audits repository.AuditStore, alumni ...repository.AlumniStore) *AuditService {
	service := &AuditService{audits: audits}
	if len(alumni) > 0 {
		service.alumni = alumni[0]
	}
	return service
}

// List 查询全局或指定校友的操作历史。
func (s *AuditService) List(ctx context.Context, access common.AccessContext, req dto.AuditListRequest) (common.Pager[dto.AuditOperation], error) {
	query, err := req.ToQuery()
	if err != nil {
		return common.NewPager[dto.AuditOperation](nil, query.Page, 0), err
	}
	if s == nil || s.audits == nil {
		return common.NewPager[dto.AuditOperation](nil, query.Page, 0), common.ErrDatabaseUnavailable
	}
	if !access.IsAdministrator() {
		return common.NewPager[dto.AuditOperation](nil, query.Page, 0), common.ErrPermissionDenied
	}
	query = applyAuditAccess(query, access)

	items, total, err := s.audits.List(ctx, query)
	if err != nil {
		return common.NewPager[dto.AuditOperation](nil, query.Page, 0), err
	}

	result := make([]dto.AuditOperation, 0, len(items))
	for _, item := range items {
		result = append(result, mapAuditOperation(item, query.TargetID, false, false))
	}
	return common.NewPager(result, query.Page, total), nil
}

// Detail 查询单条操作历史及字段差异。
func (s *AuditService) Detail(ctx context.Context, access common.AccessContext, id uint64, targetID *uint64) (*dto.AuditOperation, error) {
	if s == nil || s.audits == nil {
		return nil, common.ErrDatabaseUnavailable
	}
	if !access.IsAdministrator() {
		return nil, common.ErrPermissionDenied
	}
	item, err := s.audits.GetByID(ctx, id, applyAuditAccess(do.AuditQuery{TargetID: targetID}, access))
	if err != nil {
		return nil, err
	}
	sensitiveReadable := access.HasPermission(common.PermissionAlumniSensitiveRead)
	result := mapAuditOperation(*item, targetID, true, sensitiveReadable)
	if targetID != nil && item.TargetType == auditTargetBatch {
		return &result, nil
	}
	if !access.HasPermission(common.PermissionAlumniFilesManage) {
		for i := range result.Changes {
			change := &result.Changes[i]
			if change.FieldName == "degree_archive" || change.FieldName == "academic_record" {
				if change.OldValue != "" {
					change.OldValue = "已移除文件"
				}
				if change.NewValue != "" {
					change.NewValue = "已添加文件"
				}
				change.CurrentValue = change.NewValue
			}
		}
	}
	if err := s.populateBatchSensitiveValues(ctx, access, sensitiveReadable, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func applyAuditAccess(query do.AuditQuery, access common.AccessContext) do.AuditQuery {
	if visibility.From(access).IsAll() {
		return query
	}
	query.RestrictToDataDomains = true
	query.DataDomainIDs = append([]uint64(nil), access.DomainIDs...)
	return query
}

func mapAuditOperation(item repository.AuditEntry, profileID *uint64, includeChanges bool, sensitiveReadable bool) dto.AuditOperation {
	detail := auditLogDetail{}
	if item.Detail != nil && strings.TrimSpace(*item.Detail) != "" {
		_ = json.Unmarshal([]byte(*item.Detail), &detail)
	} else {
		// 列表查询不取整块 detail，改用单独提取的标量列还原相同结构。
		detail = auditDetailFromColumns(item)
	}

	operator := detail.OperatorName
	if operator == "" && item.OperatorName != nil {
		operator = *item.OperatorName
	}
	if operator == "" && item.OperatorAccount != nil {
		operator = *item.OperatorAccount
	}
	if operator == "" {
		operator = "未知用户"
	}

	operatorRole := item.OperatorRole
	if operatorRole == "" {
		operatorRole = roleFromDetail(detail.OperatorRoleLabel)
	}
	roleLabel := detail.OperatorRoleLabel
	if roleLabel == "" {
		roleLabel = auditRoleLabel(operatorRole)
	}

	targetID := item.TargetID
	if targetID == nil {
		targetID = detail.TargetID
	}
	targetName := detail.TargetName
	if targetName == "" && item.TargetName != nil {
		targetName = *item.TargetName
	}
	if targetName == "" && item.TargetType == auditTargetBatch {
		targetName = "校友档案批量导入"
	}
	if targetName == "" {
		targetName = "未命名对象"
	}

	targetMeta := detail.TargetMeta
	managementScope := detail.ManagementScope
	if managementScope == "" {
		managementScope = defaultAuditScope
	}
	source := detail.Source
	if source == "" {
		if operatorRole == common.RoleAlumni {
			source = "alumni_self"
		} else {
			source = "admin"
		}
	}
	status := detail.Status
	if status == "" {
		status = "applied"
	}

	result := dto.AuditOperation{
		ID:                item.ID,
		CreatedAt:         item.CreatedAt,
		Operator:          operator,
		OperatorRole:      operatorRole,
		OperatorRoleLabel: roleLabel,
		TargetID:          targetID,
		TargetType:        item.TargetType,
		TargetName:        targetName,
		TargetMeta:        targetMeta,
		EnrollmentID:      detail.EnrollmentID,
		EnrollmentLabel:   detail.EnrollmentLabel,
		ManagementScope:   managementScope,
		Action:            item.Action,
		Source:            source,
		Reason:            detail.Reason,
		Status:            status,
	}
	if profileID != nil && item.TargetType == auditTargetBatch {
		// 所有权限等级的单人详情都只显示该档案的导入元数据和留存的公开字段。
		result.TargetID = profileID
		result.TargetName = "校友档案"
		result.TargetMeta = ""
		result.EnrollmentID = nil
		result.EnrollmentLabel = ""
		result.Reason = "由批量导入创建此档案"
		if includeChanges {
			for _, record := range detail.BatchCreatedAlumni {
				if record.ID == *profileID {
					result.TargetName = record.Name
					result.TargetMeta = record.TargetMeta
					result.BatchImportFields = mapBatchFields(false)
					result.BatchCreatedAlumni = mapBatchRecords([]auditBatchRecord{record})
					result.BatchCreatedAlumniTotal = 1
					break
				}
			}
		}
		return result
	}
	if includeChanges {
		result.Changes = make([]dto.AuditChange, 0, len(detail.Changes))
		for _, change := range detail.Changes {
			result.Changes = append(result.Changes, mapAuditChange(change))
		}
		if item.TargetType == auditTargetBatch {
			result.BatchImportFields = mapBatchFields(sensitiveReadable)
			result.BatchCreatedAlumni = mapBatchRecords(detail.BatchCreatedAlumni)
			result.BatchCreatedAlumniTotal = detail.BatchCreatedAlumniTotal
			result.BatchCreatedAlumniTruncated = detail.BatchCreatedAlumniTruncated
			if result.BatchCreatedAlumniTotal == 0 {
				// 旧记录没有 total 字段，按实际返回条数兜底且不标截断。
				result.BatchCreatedAlumniTotal = len(result.BatchCreatedAlumni)
			}
			result.BatchHiddenSensitiveCount = detail.BatchHiddenSensitiveCount
			if result.BatchHiddenSensitiveCount == 0 && len(result.BatchCreatedAlumni) > 0 {
				result.BatchHiddenSensitiveCount = len(auditBatchSensitiveFields)
			}
		}
	}
	return result
}

var sensitiveAuditFields = map[string]bool{
	"mobile":          true,
	"email":           true,
	"work_unit":       true,
	"position":        true,
	"mailing_address": true,
}

func mapBatchFields(sensitiveReadable bool) []dto.AuditBatchField {
	fields := make([]dto.AuditBatchField, 0, len(auditBatchPublicFields)+len(auditBatchSensitiveFields))
	for _, field := range auditBatchPublicFields {
		fields = append(fields, dto.AuditBatchField{
			FieldName:  field.FieldName,
			FieldLabel: field.FieldLabel,
		})
	}
	if sensitiveReadable {
		for _, field := range auditBatchSensitiveFields {
			fields = append(fields, dto.AuditBatchField{
				FieldName:  field.FieldName,
				FieldLabel: field.FieldLabel,
				Sensitive:  true,
			})
		}
	}
	return fields
}

func mapBatchRecords(records []auditBatchRecord) []dto.AuditBatchAlumni {
	result := make([]dto.AuditBatchAlumni, 0, len(records))
	for _, record := range records {
		values := make(map[string]string, len(record.FieldValues))
		for _, field := range auditBatchPublicFields {
			if value, ok := record.FieldValues[field.FieldName]; ok {
				values[field.FieldName] = value
			}
		}
		if _, ok := values["name"]; !ok && record.Name != "" {
			values["name"] = record.Name
		}
		result = append(result, dto.AuditBatchAlumni{
			ID:          record.ID,
			Name:        record.Name,
			TargetMeta:  record.TargetMeta,
			FieldValues: values,
		})
	}
	return result
}

func (s *AuditService) populateBatchSensitiveValues(ctx context.Context, access common.AccessContext, sensitiveReadable bool, operation *dto.AuditOperation) error {
	if !sensitiveReadable || operation == nil || operation.TargetType != auditTargetBatch || s.alumni == nil {
		return nil
	}

	dataDomainIDs := access.DomainIDs
	if access.IsSuperAdmin() {
		dataDomainIDs = nil
	}
	for i := range operation.BatchCreatedAlumni {
		record := &operation.BatchCreatedAlumni[i]
		detail, err := s.alumni.GetDetail(ctx, record.ID, dataDomainIDs)
		if errors.Is(err, common.ErrAlumniNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if detail == nil || detail.Profile == nil {
			continue
		}
		profile := detail.Profile
		if record.FieldValues == nil {
			record.FieldValues = make(map[string]string)
		}
		record.FieldValues["mobile"] = stringOrEmpty(profile.Mobile)
		record.FieldValues["email"] = stringOrEmpty(profile.Email)
		record.FieldValues["work_unit"] = stringOrEmpty(profile.WorkUnit)
		record.FieldValues["position"] = stringOrEmpty(profile.Position)
		record.FieldValues["mailing_address"] = stringOrEmpty(profile.MailingAddress)
	}
	return nil
}

func mapAuditChange(change AuditChange) dto.AuditChange {
	if !change.Sensitive && !sensitiveAuditFields[change.FieldName] {
		return dto.AuditChange{
			FieldName:    change.FieldName,
			FieldLabel:   change.FieldLabel,
			OldValue:     change.OldValue,
			NewValue:     change.NewValue,
			CurrentValue: change.CurrentValue,
		}
	}

	oldValue, newValue := safeSensitiveTransition(change.OldValue, change.NewValue)
	return dto.AuditChange{
		FieldName:    change.FieldName,
		FieldLabel:   change.FieldLabel,
		OldValue:     oldValue,
		NewValue:     newValue,
		CurrentValue: newValue,
		Sensitive:    true,
	}
}

func safeSensitiveTransition(oldValue, newValue string) (string, string) {
	oldFilled := sensitiveValueFilled(oldValue)
	newFilled := sensitiveValueFilled(newValue)
	switch {
	case !oldFilled && newFilled:
		return "未填写", "首次填写"
	case oldFilled && !newFilled:
		return "已填写", "已清空"
	case oldFilled && newFilled:
		return "已填写", "已修改"
	default:
		return "未填写", "未填写"
	}
}

func sensitiveValueFilled(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "未填写", "已清空":
		return false
	default:
		return true
	}
}

// auditDetailFromColumns 用列表查询提取的 detail 标量列还原详情结构，
// 与解析整块 detail 得到的结果一致；详情接口仍走 json.Unmarshal。
func auditDetailFromColumns(item repository.AuditEntry) auditLogDetail {
	detail := auditLogDetail{}
	if item.DetailOperatorName != nil {
		detail.OperatorName = *item.DetailOperatorName
	}
	if item.DetailOperatorRoleLabel != nil {
		detail.OperatorRoleLabel = *item.DetailOperatorRoleLabel
	}
	if item.DetailTargetID != nil {
		detail.TargetID = item.DetailTargetID
	}
	if item.DetailTargetName != nil {
		detail.TargetName = *item.DetailTargetName
	}
	if item.DetailTargetMeta != nil {
		detail.TargetMeta = *item.DetailTargetMeta
	}
	if item.DetailManagementScope != nil {
		detail.ManagementScope = *item.DetailManagementScope
	}
	if item.DetailSource != nil {
		detail.Source = *item.DetailSource
	}
	if item.DetailReason != nil {
		detail.Reason = *item.DetailReason
	}
	if item.DetailStatus != nil {
		detail.Status = *item.DetailStatus
	}
	return detail
}

func roleFromDetail(roleLabel string) string {
	switch roleLabel {
	case "超级管理员":
		return common.RoleSuperAdmin
	case "管理员", "主管理员", "子管理员":
		return common.RoleAdmin
	case "校友本人":
		return common.RoleAlumni
	default:
		return ""
	}
}
