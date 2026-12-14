package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/dto"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/logger"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/repository"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
	"go.uber.org/zap"
)

// maxAuditBatchRecords 限制导入审计保存的档案快照数。档案关联与实际总数独立保存。
const maxAuditBatchRecords = 200

// AuditTrail 是审计写入的唯一入口。调用方只提供操作人与变更集，
// 字段标签、敏感值转换、数据域名称、管理范围与操作日志格式都在这里解析。
type AuditTrail struct {
	events  AuditEventWriter
	logs    OperationLogWriter
	users   repository.UserStore
	domains repository.AccessControlStore
	// domainNamesCache 缓存一次业务操作内的数据域名称，避免每个学籍事件重复查询。
	domainNamesCache map[uint64]string
}

// NewAuditTrail 组装审计写入需要的依赖；未注入用户或事件写入器时个人与学籍审计停用。
func NewAuditTrail(events AuditEventWriter, logs OperationLogWriter, users repository.UserStore, domains repository.AccessControlStore) *AuditTrail {
	return &AuditTrail{events: events, logs: logs, users: users, domains: domains}
}

// Enabled 报告个人与学籍审计是否已经配置。调用方据此决定是否预先读取变更前快照。
func (t *AuditTrail) Enabled() bool {
	return t.events != nil && t.users != nil
}

// AuditProfileChange 是个人档案变更集：前后快照由保存流程提供，
// Domains 是档案当前学籍涉及的数据域，用于按可访问学籍裁剪历史可见性。
type AuditProfileChange struct {
	Before  *model.AlumniProfile
	After   *model.AlumniProfile
	Domains []uint64
}

// AuditEnrollmentChange 是一段学籍及其附件的变更集。学籍标签、数据域名称与
// 跨类别更正所需的额外数据域都由审计层推导，调用方不再拼接。
type AuditEnrollmentChange struct {
	AlumniID   uint64
	AlumniName string
	Before     *model.AlumniEnrollment
	After      *model.AlumniEnrollment
	Files      []do.AlumniFileChange
}

// AuditImportRow 是批量导入中一条成功档案的公开快照。ID 在事务内补齐，
// EnrollmentCount 只用于校验导入行仍然是一人一段学籍。
type AuditImportRow struct {
	ID              uint64
	Name            string
	DataDomainID    uint64
	Grade           string
	TrainingLevel   string
	ClassName       string
	Major           string
	TrainingMode    string
	EnrollmentCount int
}

// AuditImportChange 是批量导入变更集：汇总信息与逐行快照都来自同一次导入。
type AuditImportChange struct {
	Total                   int
	Success                 int
	Failed                  int
	SensitiveFieldsIncluded bool
	Rows                    []AuditImportRow
	CreatedIDs              []uint64
}

// AuditChangeSet 是审计写入使用的唯一变更集类型：个人档案差异、学籍差异、
// 文件变更与批量导入都通过它描述，一次操作只设置其中一个变更类型。
// 新增审计字段只需扩展审计层的字段表，调用点保持不变。
type AuditChangeSet struct {
	Action     string
	Source     string
	Reason     string
	Profile    *AuditProfileChange
	Enrollment *AuditEnrollmentChange
	Import     *AuditImportChange
}

// AuditFieldValue 是审计字段的原始前后值。标签与敏感标记由审计层字段表给出，
// 敏感值在转换成 AuditChange 时统一脱敏。
type AuditFieldValue struct {
	Field     string
	Label     string
	Sensitive bool
	Before    string
	After     string
	// WithoutCurrent 用于文件变更：只记录本次移除与新增，不写当前值。
	WithoutCurrent bool
}

// Record 写入一条审计记录。个人、学籍与批量导入共用这一条路径；
// 审计写入失败不覆盖已经成功的业务操作，只记录告警。
func (t *AuditTrail) Record(ctx context.Context, actor common.AccessContext, changeSet AuditChangeSet) {
	switch {
	case changeSet.Import != nil:
		if t.logs == nil {
			return
		}
		log, err := t.ImportLog(ctx, actor, changeSet)
		if err != nil {
			logger.Warn("failed to build import audit", zap.Uint64("operator_id", actor.UserID), zap.Error(err))
			return
		}
		if err := t.logs.Write(ctx, log); err != nil {
			logger.Warn("failed to write import audit", zap.Uint64("operator_id", actor.UserID), zap.Error(err))
		}
	case changeSet.Enrollment != nil:
		t.recordEnrollment(ctx, actor, changeSet)
	case changeSet.Profile != nil:
		t.recordProfile(ctx, actor, changeSet)
	}
}

// recordProfile 记录个人共享字段变化。
func (t *AuditTrail) recordProfile(ctx context.Context, actor common.AccessContext, changeSet AuditChangeSet) {
	if !t.Enabled() {
		return
	}
	change := changeSet.Profile
	target := change.After
	if target == nil {
		target = change.Before
	}
	if target == nil || target.ID == 0 {
		return
	}
	changes := auditChanges(profileAuditFieldValues(changeSet.Action, change.Before, change.After))
	// 修改没有任何字段差异时不写 update，避免产生空审计。
	if len(changes) == 0 && changeSet.Action == AuditActionUpdate {
		return
	}
	operator, ok := t.operator(ctx, actor.UserID)
	if !ok {
		return
	}
	targetID := target.ID
	event := AuditEvent{
		Operator:        operator,
		Action:          changeSet.Action,
		Source:          changeSet.Source,
		ManagementScope: defaultAuditScope,
		Reason:          changeSet.Reason,
		TargetType:      auditTargetAlumni,
		TargetID:        &targetID,
		TargetName:      target.Name,
		Changes:         changes,
		DataDomainIDs:   append([]uint64(nil), change.Domains...),
	}
	t.writeEvent(ctx, event, "failed to write alumni audit", target.ID, 0)
}

// recordEnrollment 记录具体学籍段的字段与文件变化。日志仍以校友个人 ID 关联，
// 并附带学籍 ID 与标签，便于详情页定位到具体学籍。
func (t *AuditTrail) recordEnrollment(ctx context.Context, actor common.AccessContext, changeSet AuditChangeSet) {
	if !t.Enabled() {
		return
	}
	change := changeSet.Enrollment
	var enrollmentID uint64
	if change.After != nil {
		enrollmentID = change.After.ID
	} else if change.Before != nil {
		enrollmentID = change.Before.ID
	}
	if enrollmentID == 0 {
		return
	}

	domainNames := t.domainNames(ctx)
	values := enrollmentAuditFieldValues(changeSet.Action, change.Before, change.After, domainNames)
	values = append(values, enrollmentFileAuditFieldValues(enrollmentID, change.Files)...)
	changes := auditChanges(values)
	if len(changes) == 0 && changeSet.Action == AuditActionUpdate {
		return
	}
	operator, ok := t.operator(ctx, actor.UserID)
	if !ok {
		return
	}

	domainID := uint64(0)
	if change.After != nil {
		domainID = change.After.DataDomainID
	} else if change.Before != nil {
		domainID = change.Before.DataDomainID
	}
	// 跨类别更正同时携带新旧两侧的字段值：事件只在目标类别下声明归属，
	// 但要求查询者同时拥有原类别与目标类别，避免单侧管理员读到另一侧数据。
	var requiredDomainIDs []uint64
	if change.Before != nil && change.After != nil && change.Before.DataDomainID != change.After.DataDomainID {
		requiredDomainIDs = []uint64{change.Before.DataDomainID, change.After.DataDomainID}
	}

	target := change.After
	if target == nil {
		target = change.Before
	}
	targetID := change.AlumniID
	label := enrollmentLabel(target, domainNames)
	// 管理范围沿用该学籍数据域的名称；名称缺失时由写入层回退默认文案。
	managementScope := domainNames[domainID]
	event := AuditEvent{
		Operator:              operator,
		Action:                changeSet.Action,
		Source:                changeSet.Source,
		ManagementScope:       managementScope,
		Reason:                changeSet.Reason,
		TargetType:            auditTargetAlumni,
		TargetID:              &targetID,
		TargetName:            change.AlumniName,
		TargetMeta:            label,
		Changes:               changes,
		DataDomainIDs:         []uint64{domainID},
		RequiredDataDomainIDs: requiredDomainIDs,
		EnrollmentID:          &enrollmentID,
		EnrollmentLabel:       label,
	}
	t.writeEvent(ctx, event, "failed to write enrollment audit", targetID, enrollmentID)
}

func (t *AuditTrail) writeEvent(ctx context.Context, event AuditEvent, message string, alumniID, enrollmentID uint64) {
	if err := t.events.WriteAudit(ctx, event); err != nil {
		fields := []zap.Field{zap.Uint64("alumni_id", alumniID), zap.String("action", event.Action), zap.Error(err)}
		if enrollmentID != 0 {
			fields = append(fields, zap.Uint64("enrollment_id", enrollmentID))
		}
		logger.Warn(message, fields...)
	}
}

func (t *AuditTrail) operator(ctx context.Context, userID uint64) (*model.User, bool) {
	operator, err := t.users.FindByID(ctx, userID)
	if err != nil {
		logger.Warn("failed to load audit operator", zap.Uint64("operator_id", userID), zap.Error(err))
		return nil, false
	}
	return operator, true
}

// domainNames 返回数据域 ID 到名称的映射；包含已停用数据域，保证历史文案可还原。
func (t *AuditTrail) domainNames(ctx context.Context) map[uint64]string {
	if t.domainNamesCache != nil {
		return t.domainNamesCache
	}
	names := make(map[uint64]string)
	if t.domains != nil {
		if domains, err := t.domains.ListDataDomains(ctx); err == nil {
			for _, domain := range domains {
				if domain != nil {
					names[domain.ID] = domain.Name
				}
			}
		}
	}
	t.domainNamesCache = names
	return names
}

// auditChanges 把字段表给出的原始差异转换成写入 operation_logs.detail 的结构，
// 敏感值在这里统一转换为“首次填写 / 已修改 / 已清空”等状态描述。
func auditChanges(values []AuditFieldValue) []AuditChange {
	changes := make([]AuditChange, 0, len(values))
	for _, value := range values {
		change := buildAuditChange(value.Field, value.Label, value.Sensitive, value.Before, value.After)
		if value.WithoutCurrent {
			change.CurrentValue = ""
		}
		changes = append(changes, change)
	}
	return changes
}

// TrainingLevelLabel 返回培养层次的稳定中文名称。
func TrainingLevelLabel(level string) string {
	switch level {
	case common.TrainingLevelUndergraduate:
		return "本科"
	case common.TrainingLevelMaster:
		return "硕士"
	case common.TrainingLevelDoctor:
		return "博士"
	case common.TrainingLevelUnverified:
		return "待核验"
	default:
		return "未填写"
	}
}

type auditField struct {
	name      string
	label     string
	sensitive bool
	value     func(*model.AlumniProfile) string
}

var personalAuditFields = []auditField{
	{name: "name", label: "姓名", value: func(p *model.AlumniProfile) string { return p.Name }},
	{name: "industry", label: "行业", value: func(p *model.AlumniProfile) string { return optionalProfileValue(p.Industry) }},
	{name: "work_unit", label: "工作单位", sensitive: true, value: func(p *model.AlumniProfile) string { return optionalProfileValue(p.WorkUnit) }},
	{name: "position", label: "职务", sensitive: true, value: func(p *model.AlumniProfile) string { return optionalProfileValue(p.Position) }},
	{name: "mailing_address", label: "通讯地址", sensitive: true, value: func(p *model.AlumniProfile) string { return optionalProfileValue(p.MailingAddress) }},
	{name: "gender", label: "性别", value: func(p *model.AlumniProfile) string { return optionalProfileValue(p.Gender) }},
	{name: "mobile", label: "手机号", sensitive: true, value: func(p *model.AlumniProfile) string { return optionalProfileValue(p.Mobile) }},
	{name: "email", label: "邮箱", sensitive: true, value: func(p *model.AlumniProfile) string { return optionalProfileValue(p.Email) }},
}

type enrollmentAuditField struct {
	name      string
	label     string
	value     func(*model.AlumniEnrollment) string
	sensitive bool
}

var enrollmentAuditFields = []enrollmentAuditField{
	{name: "data_domain_id", label: "培养类别", value: func(e *model.AlumniEnrollment) string {
		return enrollmentDomainLabel(e.DataDomainID)
	}},
	{name: "training_level", label: "培养层次", value: func(e *model.AlumniEnrollment) string {
		return TrainingLevelLabel(e.TrainingLevel)
	}},
	{name: "grade", label: "年级", value: func(e *model.AlumniEnrollment) string { return e.Grade }},
	{name: "class_name", label: "班级", value: func(e *model.AlumniEnrollment) string { return optionalEnrollmentValue(e.ClassName) }},
	{name: "cohort", label: "届数", value: func(e *model.AlumniEnrollment) string { return optionalEnrollmentValue(e.Cohort) }},
	{name: "counselor", label: "辅导员", value: func(e *model.AlumniEnrollment) string { return optionalEnrollmentValue(e.Counselor) }},
	{name: "mentor", label: "导师", value: func(e *model.AlumniEnrollment) string { return optionalEnrollmentValue(e.Mentor) }},
	{name: "major", label: "专业", value: func(e *model.AlumniEnrollment) string { return optionalEnrollmentValue(e.Major) }},
	{name: "training_mode", label: "培养方式", value: func(e *model.AlumniEnrollment) string { return optionalEnrollmentValue(e.TrainingMode) }},
	{name: "remark", label: "管理员备注", sensitive: true, value: func(e *model.AlumniEnrollment) string { return optionalEnrollmentValue(e.Remark) }},
}

// profileAuditFieldValues 按个人档案字段表产出原始差异；删除只记录状态变化。
func profileAuditFieldValues(action string, before, after *model.AlumniProfile) []AuditFieldValue {
	if action == AuditActionDelete {
		return []AuditFieldValue{{
			Field:  "status",
			Label:  "档案状态",
			Before: common.AlumniStatusActive,
			After:  common.AlumniStatusDeleted,
		}}
	}

	values := make([]AuditFieldValue, 0)
	for _, field := range personalAuditFields {
		beforeValue := "未填写"
		afterValue := "未填写"
		if before != nil {
			beforeValue = field.value(before)
		}
		if after != nil {
			afterValue = field.value(after)
		}
		if beforeValue == afterValue {
			continue
		}
		values = append(values, AuditFieldValue{
			Field:     field.name,
			Label:     field.label,
			Sensitive: field.sensitive,
			Before:    beforeValue,
			After:     afterValue,
		})
	}
	return values
}

// enrollmentAuditFieldValues 按学籍字段表产出原始差异；数据域名称只在这里解析。
func enrollmentAuditFieldValues(action string, before, after *model.AlumniEnrollment, domainNames map[uint64]string) []AuditFieldValue {
	if action == AuditActionDelete {
		return []AuditFieldValue{{
			Field:  "status",
			Label:  "学籍状态",
			Before: common.AlumniStatusActive,
			After:  common.AlumniStatusDeleted,
		}}
	}

	values := make([]AuditFieldValue, 0)
	for _, field := range enrollmentAuditFields {
		beforeValue := "未填写"
		afterValue := "未填写"
		if before != nil {
			beforeValue = field.value(before)
		}
		if after != nil {
			afterValue = field.value(after)
		}
		if beforeValue == afterValue {
			continue
		}
		if field.name == "data_domain_id" {
			if after != nil && domainNames[after.DataDomainID] != "" {
				beforeValue = domainDisplayValue(before, domainNames)
				afterValue = domainNames[after.DataDomainID]
			}
		}
		values = append(values, AuditFieldValue{
			Field:     field.name,
			Label:     field.label,
			Sensitive: field.sensitive,
			Before:    beforeValue,
			After:     afterValue,
		})
	}
	return values
}

// enrollmentFileAuditFieldValues 使用实际提交成功的文件快照，草稿清理不产生正式变更。
func enrollmentFileAuditFieldValues(enrollmentID uint64, files []do.AlumniFileChange) []AuditFieldValue {
	var values []AuditFieldValue
	for _, archive := range []struct{ field, label string }{
		{common.FileTypeDegreeArchive, "学位档案"},
		{common.FileTypeAcademicRecord, "学籍档案"},
	} {
		var added, removed []string
		for _, file := range files {
			if file.EnrollmentID != enrollmentID || file.FileType != archive.field {
				continue
			}
			value := fmt.Sprintf("%s（文件ID：%d）", file.OriginalName, file.FileID)
			if file.Removed {
				removed = append(removed, value)
			} else {
				added = append(added, value)
			}
		}
		if len(added) == 0 && len(removed) == 0 {
			continue
		}
		values = append(values, AuditFieldValue{
			Field:          archive.field,
			Label:          archive.label + "（本次移除 / 新增）",
			Before:         strings.Join(removed, "；"),
			After:          strings.Join(added, "；"),
			WithoutCurrent: true,
		})
	}
	return values
}

func buildAuditChange(name, label string, sensitive bool, oldValue, newValue string) AuditChange {
	change := AuditChange{
		FieldName:  name,
		FieldLabel: label,
		Sensitive:  sensitive,
	}
	if sensitive {
		change.OldValue, change.NewValue = sensitiveTransition(oldValue, newValue)
		change.CurrentValue = change.NewValue
		return change
	}
	change.OldValue = oldValue
	change.NewValue = newValue
	change.CurrentValue = newValue
	return change
}

func sensitiveTransition(oldValue, newValue string) (string, string) {
	oldFilled := oldValue != "未填写"
	newFilled := newValue != "未填写"
	switch {
	case !oldFilled && newFilled:
		return "未填写", "首次填写"
	case oldFilled && !newFilled:
		return "已填写", "已清空"
	default:
		return "已填写", "已修改"
	}
}

// domainDisplayValue 供审计字段值使用；具体数据域名称由变更集在审计层解析。
func domainDisplayValue(enrollment *model.AlumniEnrollment, domainNames map[uint64]string) string {
	if enrollment == nil {
		return "未填写"
	}
	if name := domainNames[enrollment.DataDomainID]; name != "" {
		return name
	}
	return enrollmentDomainLabel(enrollment.DataDomainID)
}

func enrollmentDomainLabel(id uint64) string {
	if id == 0 {
		return "未填写"
	}
	return fmt.Sprintf("数据域 #%d", id)
}

func optionalProfileValue(value *string) string {
	if value == nil || *value == "" {
		return "未填写"
	}
	return *value
}

func optionalEnrollmentValue(value *string) string {
	if value == nil || *value == "" {
		return "未填写"
	}
	return *value
}

func enrollmentLabel(enrollment *model.AlumniEnrollment, domainNames map[uint64]string) string {
	if enrollment == nil {
		return ""
	}
	parts := make([]string, 0, 3)
	if enrollment.Grade != "" {
		parts = append(parts, enrollment.Grade+"级")
	}
	if label := TrainingLevelLabel(enrollment.TrainingLevel); label != "未填写" {
		parts = append(parts, label)
	}
	if name := domainNames[enrollment.DataDomainID]; name != "" {
		parts = append(parts, name)
	}
	return strings.Join(parts, " · ")
}

// importAuditDetail 是批量导入操作日志的持久化结构。
type importAuditDetail struct {
	SchemaVersion               int                `json:"schema_version"`
	TargetName                  string             `json:"target_name,omitempty"`
	TargetMeta                  string             `json:"target_meta,omitempty"`
	ManagementScope             string             `json:"management_scope,omitempty"`
	Source                      string             `json:"source,omitempty"`
	Reason                      string             `json:"reason,omitempty"`
	Status                      string             `json:"status,omitempty"`
	DataDomainIDs               []uint64           `json:"data_domain_ids,omitempty"`
	Total                       int                `json:"total"`
	Success                     int                `json:"success"`
	Failed                      int                `json:"failed"`
	SensitiveFieldsIncluded     bool               `json:"sensitive_fields_included"`
	BatchImportFields           []auditBatchField  `json:"batch_import_fields,omitempty"`
	BatchMemberDomains          map[uint64]uint64  `json:"batch_member_domains,omitempty"`
	BatchCreatedAlumni          []auditBatchRecord `json:"batch_created_alumni,omitempty"`
	BatchCreatedAlumniTotal     int                `json:"batch_created_alumni_total,omitempty"`
	BatchCreatedAlumniTruncated bool               `json:"batch_created_alumni_truncated,omitempty"`
	BatchHiddenSensitiveCount   int                `json:"batch_hidden_sensitive_count,omitempty"`
}

// newImportAuditChangeSet 把导入解析结果转换成审计变更集。
// 逐行快照只保留公开字段，敏感字段在授权查询详情时从校友档案读取。
func newImportAuditChangeSet(inputs []do.AlumniCreateInput, result *dto.AlumniImportResult) AuditChangeSet {
	rows := make([]AuditImportRow, 0, len(inputs))
	sensitiveFieldsIncluded := false
	for _, input := range inputs {
		if personalContainsSensitiveFields(input.Personal) {
			sensitiveFieldsIncluded = true
		}
		row := AuditImportRow{
			Name:            input.Personal.Name,
			EnrollmentCount: len(input.Enrollments),
		}
		if len(input.Enrollments) > 0 {
			enrollment := input.Enrollments[0]
			row.DataDomainID = enrollment.DataDomainID
			row.Grade = enrollment.Grade
			row.TrainingLevel = enrollment.TrainingLevel
			row.ClassName = stringOrEmpty(enrollment.ClassName)
			row.Major = stringOrEmpty(enrollment.Major)
			row.TrainingMode = stringOrEmpty(enrollment.TrainingMode)
		}
		rows = append(rows, row)
	}
	total, success := 0, 0
	if result != nil {
		total, success = result.Total, result.Success
	}
	return AuditChangeSet{
		Action: AuditActionImport,
		Source: "admin_import",
		Reason: "导入校友档案",
		Import: &AuditImportChange{
			Total:                   total,
			Success:                 success,
			Failed:                  total - success,
			SensitiveFieldsIncluded: sensitiveFieldsIncluded,
			Rows:                    rows,
		},
	}
}

// WithCreatedProfileIDs 在事务内补齐全量档案关联。快照仍按 maxAuditBatchRecords 截断，
// 但成员数据域覆盖所有成功档案。
func (c AuditChangeSet) WithCreatedProfileIDs(createdIDs []uint64) (AuditChangeSet, error) {
	if c.Import == nil {
		return c, fmt.Errorf("import audit: missing import change set")
	}
	change := *c.Import
	if len(createdIDs) != len(change.Rows) {
		return c, fmt.Errorf("import audit: got %d profile IDs for %d rows", len(createdIDs), len(change.Rows))
	}
	for i, id := range createdIDs {
		if id == 0 {
			return c, fmt.Errorf("import audit: missing profile ID for row %d", i+1)
		}
		if change.Rows[i].EnrollmentCount != 1 {
			return c, fmt.Errorf("import audit: row %d has %d enrollments, want 1", i+1, change.Rows[i].EnrollmentCount)
		}
	}
	change.CreatedIDs = append([]uint64(nil), createdIDs...)
	c.Import = &change
	return c, nil
}

// ImportLog 构造批量导入的操作日志。导入日志与档案写入在同一事务内持久化，
// 因此这里只生成日志，不直接写入。
func (t *AuditTrail) ImportLog(ctx context.Context, actor common.AccessContext, changeSet AuditChangeSet) (*model.OperationLog, error) {
	change := changeSet.Import
	if change == nil {
		return nil, fmt.Errorf("import audit: missing import change set")
	}
	if len(change.CreatedIDs) != len(change.Rows) {
		return nil, fmt.Errorf("import audit: got %d profile IDs for %d rows", len(change.CreatedIDs), len(change.Rows))
	}

	domainSet := make(map[uint64]struct{}, len(change.Rows))
	for _, row := range change.Rows {
		domainSet[row.DataDomainID] = struct{}{}
	}
	domainIDs := make([]uint64, 0, len(domainSet))
	for domainID := range domainSet {
		domainIDs = append(domainIDs, domainID)
	}
	sort.Slice(domainIDs, func(i, j int) bool { return domainIDs[i] < domainIDs[j] })

	memberDomains := make(map[uint64]uint64, len(change.Rows))
	batchRecords := make([]auditBatchRecord, 0, min(len(change.Rows), maxAuditBatchRecords))
	for i, row := range change.Rows {
		id := change.CreatedIDs[i]
		if id == 0 {
			return nil, fmt.Errorf("import audit: missing profile ID for row %d", i+1)
		}
		if row.EnrollmentCount != 1 {
			return nil, fmt.Errorf("import audit: row %d has %d enrollments, want 1", i+1, row.EnrollmentCount)
		}
		// 关联保存全部成功档案，独立于快照上限。
		memberDomains[id] = row.DataDomainID
		if len(batchRecords) >= maxAuditBatchRecords {
			continue
		}
		meta := row.Grade
		if row.Major != "" {
			meta += " · " + row.Major
		}
		batchRecords = append(batchRecords, auditBatchRecord{
			ID:         id,
			Name:       row.Name,
			TargetMeta: meta,
			FieldValues: map[string]string{
				"name":           row.Name,
				"grade":          row.Grade,
				"training_level": TrainingLevelLabel(row.TrainingLevel),
				"class_name":     row.ClassName,
				"major":          row.Major,
				"training_mode":  row.TrainingMode,
			},
		})
	}

	detail := importAuditDetail{
		SchemaVersion:               1,
		TargetName:                  "校友档案批量导入",
		TargetMeta:                  fmt.Sprintf("%d 条校友档案", change.Success),
		ManagementScope:             auditManagementScope(ctx, t.domains, visibility.Of(domainIDs)),
		Source:                      "admin_import",
		Reason:                      "导入校友档案",
		Status:                      "applied",
		DataDomainIDs:               domainIDs,
		Total:                       change.Total,
		Success:                     change.Success,
		Failed:                      change.Failed,
		SensitiveFieldsIncluded:     change.SensitiveFieldsIncluded,
		BatchImportFields:           auditBatchFields(),
		BatchMemberDomains:          memberDomains,
		BatchCreatedAlumni:          batchRecords,
		BatchCreatedAlumniTotal:     len(change.CreatedIDs),
		BatchCreatedAlumniTruncated: len(change.CreatedIDs) > len(batchRecords),
		BatchHiddenSensitiveCount:   len(auditBatchSensitiveFields),
	}
	encoded, err := json.Marshal(detail)
	if err != nil {
		return nil, fmt.Errorf("marshal import audit: %w", err)
	}
	detailText := string(encoded)
	return &model.OperationLog{
		OperatorID:   actor.UserID,
		OperatorRole: actor.Role,
		Action:       AuditActionImport,
		TargetType:   auditTargetBatch,
		Detail:       &detailText,
	}, nil
}

// auditManagementScope 把统一的数据域范围渲染为审计明细里的管理范围名称。
// 范围本身仍由 visibility.Scope 决定，这里只负责 ID 到名称的映射；
// 无可见域、范围不受限或名称缺失时沿用默认文案。
func auditManagementScope(ctx context.Context, domains repository.AccessControlStore, scope visibility.Scope) string {
	filterKind, domainIDs := scope.Filter()
	if filterKind != visibility.FilterSet || domains == nil {
		return defaultAuditScope
	}
	active, err := domains.ListActiveDataDomains(ctx)
	if err != nil {
		return defaultAuditScope
	}
	// Scope 只负责成员判断；名称按数据域配置的展示顺序拼接，避免同一组域
	// 因 ID 顺序与展示顺序不同而存出两种文案，破坏历史筛选的精确匹配。
	wanted := make(map[uint64]struct{}, len(domainIDs))
	for _, id := range domainIDs {
		wanted[id] = struct{}{}
	}
	names := make([]string, 0, len(domainIDs))
	for _, domain := range active {
		if domain == nil {
			continue
		}
		if _, ok := wanted[domain.ID]; !ok || domain.Name == "" {
			continue
		}
		names = append(names, domain.Name)
	}
	if len(names) == 0 {
		return defaultAuditScope
	}
	return strings.Join(names, "、")
}
