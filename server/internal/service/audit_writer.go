package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
)

const (
	auditTargetAlumni = "alumni_profile"
	auditTargetBatch  = "alumni_batch"
	defaultAuditScope = "全部校友"

	AuditActionCreate = "create"
	AuditActionUpdate = "update"
	AuditActionDelete = "delete"
	AuditActionImport = "import"
)

// normalizeAuditAction 限制审计记录使用稳定的操作类型，避免查询端出现无法识别的自定义值。
func normalizeAuditAction(action string) string {
	switch action {
	case AuditActionCreate, AuditActionUpdate, AuditActionDelete, AuditActionImport:
		return action
	default:
		return ""
	}
}

// AuditChange 是写入 operation_logs.detail 的字段变化结构。
// 敏感字段的 OldValue/NewValue 只保存状态描述，不保存原始值。
type AuditChange struct {
	FieldName    string `json:"field_name"`
	FieldLabel   string `json:"field_label"`
	OldValue     string `json:"old_value"`
	NewValue     string `json:"new_value"`
	CurrentValue string `json:"current_value,omitempty"`
	Sensitive    bool   `json:"sensitive,omitempty"`
}

// auditBatchField 描述批量导入明细中的字段。字段元数据可以写入审计记录，字段值仍按权限单独处理。
type auditBatchField struct {
	FieldName  string `json:"field_name"`
	FieldLabel string `json:"field_label"`
	Sensitive  bool   `json:"sensitive,omitempty"`
}

// auditBatchRecord 只保存批量导入行的公开字段快照；敏感字段在授权查询详情时从校友档案读取。
type auditBatchRecord struct {
	ID          uint64            `json:"id"`
	Name        string            `json:"name"`
	TargetMeta  string            `json:"target_meta,omitempty"`
	FieldValues map[string]string `json:"field_values,omitempty"`
}

var auditBatchPublicFields = []auditBatchField{
	{FieldName: "name", FieldLabel: "姓名"},
	{FieldName: "training_level", FieldLabel: "培养层次"},
	{FieldName: "grade", FieldLabel: "年级"},
	{FieldName: "class_name", FieldLabel: "班级"},
	{FieldName: "major", FieldLabel: "专业"},
	{FieldName: "training_mode", FieldLabel: "培养方式"},
}

var auditBatchSensitiveFields = []auditBatchField{
	{FieldName: "mobile", FieldLabel: "手机号", Sensitive: true},
	{FieldName: "email", FieldLabel: "邮箱", Sensitive: true},
	{FieldName: "work_unit", FieldLabel: "工作单位", Sensitive: true},
	{FieldName: "position", FieldLabel: "职务", Sensitive: true},
	{FieldName: "mailing_address", FieldLabel: "通讯地址", Sensitive: true},
}

func auditBatchFields() []auditBatchField {
	fields := make([]auditBatchField, 0, len(auditBatchPublicFields)+len(auditBatchSensitiveFields))
	fields = append(fields, auditBatchPublicFields...)
	fields = append(fields, auditBatchSensitiveFields...)
	return fields
}

// AuditEvent 是一条业务操作审计事件。
type AuditEvent struct {
	Operator        *model.User
	OperatorID      uint64
	Action          string
	Source          string
	ManagementScope string
	Reason          string
	TargetType      string
	TargetID        *uint64
	TargetName      string
	TargetMeta      string
	Changes         []AuditChange
	DataDomainIDs   []uint64
	// RequiredDataDomainIDs 要求查询者同时拥有全部数据域才可见，
	// 用于跨类别更正这类同时包含新旧两侧信息的事件。
	RequiredDataDomainIDs     []uint64
	EnrollmentID              *uint64
	EnrollmentLabel           string
	BatchImportFields         []auditBatchField
	BatchCreatedAlumni        []auditBatchRecord
	BatchHiddenSensitiveCount int
}

// AuditEventWriter 是业务服务依赖的最小审计写入契约，便于单元测试注入内存写入器。
type AuditEventWriter interface {
	WriteAudit(ctx context.Context, event AuditEvent) error
}

type auditLogDetail struct {
	SchemaVersion               int                `json:"schema_version"`
	OperatorName                string             `json:"operator_name,omitempty"`
	OperatorRoleLabel           string             `json:"operator_role_label,omitempty"`
	TargetID                    *uint64            `json:"target_id,omitempty"`
	TargetName                  string             `json:"target_name,omitempty"`
	TargetMeta                  string             `json:"target_meta,omitempty"`
	EnrollmentID                *uint64            `json:"enrollment_id,omitempty"`
	EnrollmentLabel             string             `json:"enrollment_label,omitempty"`
	ManagementScope             string             `json:"management_scope,omitempty"`
	Source                      string             `json:"source,omitempty"`
	Reason                      string             `json:"reason,omitempty"`
	Status                      string             `json:"status,omitempty"`
	Changes                     []AuditChange      `json:"changes,omitempty"`
	DataDomainIDs               []uint64           `json:"data_domain_ids,omitempty"`
	RequiredDataDomainIDs       []uint64           `json:"required_data_domain_ids,omitempty"`
	BatchImportFields           []auditBatchField  `json:"batch_import_fields,omitempty"`
	BatchCreatedAlumni          []auditBatchRecord `json:"batch_created_alumni,omitempty"`
	BatchCreatedAlumniTotal     int                `json:"batch_created_alumni_total,omitempty"`
	BatchCreatedAlumniTruncated bool               `json:"batch_created_alumni_truncated,omitempty"`
	BatchHiddenSensitiveCount   int                `json:"batch_hidden_sensitive_count,omitempty"`
}

// WriteAudit 写入结构化审计记录。审计写入失败不应覆盖已经成功的业务操作，调用方负责记录告警。
func (l *OperationLogger) WriteAudit(ctx context.Context, event AuditEvent) error {
	if l == nil || l.db == nil {
		return nil
	}
	action := normalizeAuditAction(event.Action)
	if action == "" {
		return fmt.Errorf("unsupported audit action %q", event.Action)
	}

	operatorID := event.OperatorID
	operatorRole := ""
	operatorName := "未知用户"
	operatorRoleLabel := ""
	if event.Operator != nil {
		operatorID = event.Operator.ID
		operatorRole = event.Operator.Role
		operatorName = userDisplayName(event.Operator)
		operatorRoleLabel = auditRoleLabel(event.Operator.Role)
	}
	if operatorID == 0 {
		return fmt.Errorf("audit operator id is required")
	}

	targetType := event.TargetType
	if targetType == "" {
		targetType = auditTargetAlumni
	}
	managementScope := event.ManagementScope
	if managementScope == "" {
		managementScope = defaultAuditScope
	}
	status := "applied"
	detail := auditLogDetail{
		SchemaVersion:             1,
		OperatorName:              operatorName,
		OperatorRoleLabel:         operatorRoleLabel,
		TargetID:                  event.TargetID,
		TargetName:                event.TargetName,
		TargetMeta:                event.TargetMeta,
		ManagementScope:           managementScope,
		Source:                    event.Source,
		Reason:                    event.Reason,
		Status:                    status,
		Changes:                   event.Changes,
		DataDomainIDs:             append([]uint64(nil), event.DataDomainIDs...),
		RequiredDataDomainIDs:     append([]uint64(nil), event.RequiredDataDomainIDs...),
		EnrollmentID:              event.EnrollmentID,
		EnrollmentLabel:           event.EnrollmentLabel,
		BatchImportFields:         append([]auditBatchField(nil), event.BatchImportFields...),
		BatchCreatedAlumni:        append([]auditBatchRecord(nil), event.BatchCreatedAlumni...),
		BatchHiddenSensitiveCount: event.BatchHiddenSensitiveCount,
	}
	detailJSON, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("marshal audit detail: %w", err)
	}
	detailString := string(detailJSON)

	log := &model.OperationLog{
		OperatorID:   operatorID,
		OperatorRole: operatorRole,
		Action:       action,
		TargetType:   targetType,
		TargetID:     event.TargetID,
		Detail:       &detailString,
	}
	return l.Write(ctx, log)
}

func userDisplayName(user *model.User) string {
	if user == nil {
		return "未知用户"
	}
	if user.RealName != nil && *user.RealName != "" {
		return *user.RealName
	}
	if user.Account != "" {
		return user.Account
	}
	return "未知用户"
}

func auditRoleLabel(role string) string {
	switch role {
	case common.RoleSuperAdmin:
		return "超级管理员"
	case common.RoleAdmin:
		return "管理员"
	case common.RoleAlumni:
		return "校友本人"
	default:
		return ""
	}
}
