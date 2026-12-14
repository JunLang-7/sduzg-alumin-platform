package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/dto"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/logger"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
	"github.com/xuri/excelize/v2"
	"go.uber.org/zap"
)

// alumniSheetColumn 是导入/导出表的一列：表头与取值只在这里声明。
// 导入侧将在后续工单复用同一份定义；当前先驱动导出与模板。
type alumniSheetColumn struct {
	header string
	value  func(row do.AlumniExportRow, domainCode string) string
}

// alumniSheetColumns 是当前导出/模板列：一行一段学籍，个人信息重复填充。
var alumniSheetColumns = []alumniSheetColumn{
	{header: "姓名", value: func(row do.AlumniExportRow, _ string) string { return row.Profile.Name }},
	{header: "培养层次", value: func(row do.AlumniExportRow, _ string) string {
		return TrainingLevelLabel(row.Enrollment.TrainingLevel)
	}},
	{header: "年级", value: func(row do.AlumniExportRow, _ string) string { return row.Enrollment.Grade }},
	{header: "班级", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.ClassName) }},
	{header: "届数", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.Cohort) }},
	{header: "辅导员", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.Counselor) }},
	{header: "导师", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.Mentor) }},
	{header: "专业", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.Major) }},
	{header: "培养方式", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.TrainingMode) }},
	{header: "行业", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Industry) }},
	{header: "工作单位", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.WorkUnit) }},
	{header: "职务", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Position) }},
	{header: "通讯地址", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.MailingAddress) }},
	{header: "性别", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Gender) }},
	{header: "手机号", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Mobile) }},
	{header: "邮箱", value: func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Email) }},
	{header: "所属领域", value: func(_ do.AlumniExportRow, domainCode string) string { return domainCode }},
}

func sheetHeaders(columns []alumniSheetColumn) []string {
	headers := make([]string, len(columns))
	for i, column := range columns {
		headers[i] = column.header
	}
	return headers
}

// alumniExportColumnHeaders 由列定义派生，导出与模板共用同一顺序。
var alumniExportColumnHeaders = sheetHeaders(alumniSheetColumns)

// legacyAlumniColumnHeaders 是不含所属领域的 15 列历史模板顺序，仍可导入。
var legacyAlumniColumnHeaders = []string{
	"姓名", "年级", "班级", "届数", "辅导员", "导师", "专业", "培养方式",
	"行业", "工作单位", "职务", "通讯地址", "性别", "手机号", "邮箱",
}

// legacyDomainColumnHeaders 是 16 列历史模板（15 列 + 所属领域）。
var legacyDomainColumnHeaders = append(append([]string{}, legacyAlumniColumnHeaders...), "所属领域")

// alumniImportColumnHeaders 保持与当前导出列一致，导出文件可直接回灌。
var alumniImportColumnHeaders = append([]string{}, alumniExportColumnHeaders...)

func stringOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// sanitizeExportValue 防止电子表格公式注入。
// 当值以 =、+、-、@ 开头时，前加单引号使其被解释为纯文本。
func sanitizeExportValue(v string) string {
	if v == "" {
		return v
	}
	if v[0] == '=' || v[0] == '+' || v[0] == '-' || v[0] == '@' {
		return "'" + v
	}
	// 值本身以单引号开头时再补一层，配合导入侧只剥一层，保证回灌无损。
	if v[0] == '\'' {
		return "'" + v
	}
	return v
}

func exportRow(row do.AlumniExportRow, domainCode string) []string {
	if row.Profile == nil || row.Enrollment == nil {
		return nil
	}
	values := make([]string, len(alumniSheetColumns))
	for i, column := range alumniSheetColumns {
		values[i] = sanitizeExportValue(column.value(row, domainCode))
	}
	return values
}

// Export 导出当前筛选结果。平铺时一行一段有权限且符合筛选的学籍。
func (s *AlumniService) Export(ctx context.Context, req dto.AlumniExportRequest, operator common.AccessContext) (*ExportResult, error) {
	if s.alumni == nil {
		logger.Error("alumni repository is not initialized")
		return nil, common.ErrDatabaseUnavailable
	}
	if !operator.IsAdministrator() {
		return nil, common.ErrPermissionDenied
	}

	query := req.ToQuery().Normalize()
	if !operator.HasPermission(common.PermissionAlumniSensitiveRead) &&
		(query.WorkUnit != "" || query.Position != "" || query.Mobile != "") {
		return nil, common.ErrPermissionDenied
	}
	query, scope, err := s.scopeListQuery(query, operator)
	if err != nil {
		return nil, err
	}
	if scope.IsNone() && !explicitEmptyDomainFilter(query, operator) {
		return nil, common.ErrPermissionDenied
	}
	query.CanReadSensitive = operator.HasPermission(common.PermissionAlumniSensitiveRead)
	format := req.FormatOrDefault()
	cacheKey := exportCacheKey{Query: query, Scope: scope.Key()}

	// 优先读缓存，避免全表扫描
	if s.exportCache != nil {
		if cached, err := s.exportCache.Get(ctx, cacheKey); err == nil {
			var rows []do.AlumniExportRow
			if json.Unmarshal(cached, &rows) == nil {
				return s.buildAndAuditExport(ctx, operator, query, scope, rows, format)
			}
		}
	}

	rows, err := s.alumni.ListAll(ctx, query, scope)
	if err != nil {
		if errors.Is(err, common.ErrDatabaseUnavailable) {
			logger.Error("database is unavailable", zap.Error(err))
			return nil, common.ErrDatabaseUnavailable
		}
		logger.Error("failed to list alumni for export", zap.Error(err))
		return nil, err
	}

	if s.exportCache != nil {
		if data, err := json.Marshal(rows); err == nil {
			_ = s.exportCache.Set(ctx, cacheKey, data)
		}
	}

	return s.buildAndAuditExport(ctx, operator, query, scope, rows, format)
}

// exportCacheKey 把筛选条件与有效可见范围一起纳入缓存键。
type exportCacheKey struct {
	Query do.AlumniListQuery
	Scope string
}

// exportDomainIDs 返回导出审计记录中的有效数据域。
func exportDomainIDs(query do.AlumniListQuery, scope visibility.Scope) []uint64 {
	if query.DataDomainID != nil {
		return []uint64{*query.DataDomainID}
	}
	if kind, ids := scope.Filter(); kind == visibility.FilterSet {
		slices.Sort(ids)
		return ids
	}
	return nil
}

type exportAuditDetail struct {
	Format                  string   `json:"format"`
	DataDomainIDs           []uint64 `json:"data_domain_ids,omitempty"`
	RecordCount             int      `json:"record_count"`
	SensitiveFieldsIncluded bool     `json:"sensitive_fields_included"`
}

func (s *AlumniService) buildAndAuditExport(ctx context.Context, operator common.AccessContext, query do.AlumniListQuery, scope visibility.Scope, rows []do.AlumniExportRow, format string) (*ExportResult, error) {
	domainCodes, err := s.dataDomainCodeMap(ctx)
	if err != nil {
		logger.Error("failed to load data domains for export", zap.Error(err))
		return nil, err
	}
	missingCodeRows := 0
	nonReimportableRows := 0
	for _, row := range rows {
		if row.Profile == nil || row.Enrollment == nil {
			continue
		}
		if domainCodes[row.Enrollment.DataDomainID] == "" {
			missingCodeRows++
		}
		if strings.TrimSpace(row.Profile.Name) == "" || strings.TrimSpace(row.Enrollment.Grade) == "" {
			nonReimportableRows++
		}
	}
	if missingCodeRows > 0 {
		logger.Warn("export rows missing data domain code", zap.Int("rows", missingCodeRows))
	}
	if nonReimportableRows > 0 {
		logger.Warn("export contains rows that cannot be re-imported", zap.Int("rows", nonReimportableRows))
	}
	result, err := s.buildExport(visibility.NewRedactor(operator).MaskExport(rows), format, domainCodes)
	if err != nil {
		return nil, err
	}
	if s.opLogger != nil {
		detail, err := json.Marshal(exportAuditDetail{
			Format:                  format,
			DataDomainIDs:           exportDomainIDs(query, scope),
			RecordCount:             len(rows),
			SensitiveFieldsIncluded: operator.HasPermission(common.PermissionAlumniSensitiveRead),
		})
		if err == nil {
			detailText := string(detail)
			_ = s.opLogger.Write(ctx, &model.OperationLog{
				OperatorID:   operator.UserID,
				OperatorRole: operator.Role,
				Action:       "export_alumni",
				TargetType:   "alumni_export",
				Detail:       &detailText,
			})
		}
	}
	return result, nil
}

func (s *AlumniService) buildExport(rows []do.AlumniExportRow, format string, domainCodes map[uint64]string) (*ExportResult, error) {
	switch format {
	case "csv":
		return buildCSV(rows, domainCodes)
	default:
		return buildXLSX(rows, domainCodes)
	}
}

// dataDomainCodeMap 返回数据域 ID 到编码的映射；包含已停用数据域，保证历史档案也能导出编码。
func (s *AlumniService) dataDomainCodeMap(ctx context.Context) (map[uint64]string, error) {
	codes := make(map[uint64]string)
	if s.dataDomains == nil {
		return codes, nil
	}
	domains, err := s.dataDomains.ListDataDomains(ctx)
	if err != nil {
		return nil, err
	}
	for _, domain := range domains {
		if domain != nil {
			codes[domain.ID] = domain.Code
		}
	}
	return codes, nil
}

// ExportTemplate 生成导入模板 Excel 文件，包含表头行和一条示例空行。
func (s *AlumniService) ExportTemplate(ctx context.Context) (*ExportResult, error) {
	result, err := buildTemplateXLSX()
	if err != nil {
		logger.Error("failed to build template xlsx", zap.Error(err))
		return nil, fmt.Errorf("build template: %w", err)
	}
	return result, nil
}

func buildTemplateXLSX() (*ExportResult, error) {
	f := excelize.NewFile()
	defer f.Close()

	headerRow := make([]any, len(alumniExportColumnHeaders))
	for i, h := range alumniExportColumnHeaders {
		headerRow[i] = h
	}
	if err := f.SetSheetRow("Sheet1", "A1", &headerRow); err != nil {
		logger.Error("build template: write header", zap.Error(err))
		return nil, fmt.Errorf("write header: %w", err)
	}

	// 数据表只写表头 + 一条空白行；示例与填写规则放到「填写说明」，避免示例数据被误导入。
	emptyRow := make([]any, len(alumniExportColumnHeaders))
	for i := range emptyRow {
		emptyRow[i] = ""
	}
	if err := f.SetSheetRow("Sheet1", "A2", &emptyRow); err != nil {
		logger.Error("build template: write empty row", zap.Error(err))
		return nil, fmt.Errorf("write empty row: %w", err)
	}

	const noteSheet = "填写说明"
	if _, err := f.NewSheet(noteSheet); err != nil {
		logger.Error("build template: create note sheet", zap.Error(err))
		return nil, fmt.Errorf("create note sheet: %w", err)
	}
	notes := [][]any{
		{"所属领域与培养层次填写规则"},
		{"所属领域编码", "显示名称"},
		{"undergraduate", "本科生"},
		{"academic_graduate", "学术学位研究生"},
		{"mpa", "MPA专业学位研究生"},
		{"培养层次可选值：本科 / 硕士 / 博士。"},
		{"所属领域可填写编码（推荐）、显示名称或数字 ID；单域管理员留空时按唯一培养类别处理；显式选择导入目标培养类别时本列被忽略。"},
		{"每个有效行独立创建个人档案及一段初始学籍，不凭姓名、手机号或邮箱自动归并。为同一校友添加学籍，请核验身份后编辑既有校友，不要用多行导入来关联身份。"},
		{"示例：姓名「示例校友」、培养层次「硕士」、年级「2024」、所属领域「mpa」。"},
	}
	for i, row := range notes {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		if err := f.SetSheetRow(noteSheet, cell, &row); err != nil {
			logger.Error("build template: write note row", zap.Error(err))
			return nil, fmt.Errorf("write note row: %w", err)
		}
	}
	f.SetActiveSheet(0)

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		logger.Error("build template: write xlsx to buffer", zap.Error(err))
		return nil, fmt.Errorf("write xlsx: %w", err)
	}

	return &ExportResult{
		Data:        buf.Bytes(),
		ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		Filename:    "alumni_import_template.xlsx",
	}, nil
}

func buildXLSX(rows []do.AlumniExportRow, domainCodes map[uint64]string) (*ExportResult, error) {
	f := excelize.NewFile()
	defer f.Close()

	sw, err := f.NewStreamWriter("Sheet1")
	if err != nil {
		return nil, fmt.Errorf("create stream writer: %w", err)
	}

	headerRow := make([]any, len(alumniExportColumnHeaders))
	for i, h := range alumniExportColumnHeaders {
		headerRow[i] = h
	}
	if err := sw.SetRow("A1", headerRow); err != nil {
		return nil, fmt.Errorf("write header: %w", err)
	}

	rowIndex := 2
	for _, item := range rows {
		row := exportRow(item, domainCodes[rowDomainID(item)])
		if row == nil {
			continue
		}
		vals := make([]any, len(row))
		for j, v := range row {
			vals[j] = v
		}
		cell, _ := excelize.CoordinatesToCellName(1, rowIndex)
		if err := sw.SetRow(cell, vals); err != nil {
			return nil, fmt.Errorf("write row %d: %w", rowIndex, err)
		}
		rowIndex++
	}

	if err := sw.Flush(); err != nil {
		return nil, fmt.Errorf("flush stream: %w", err)
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, fmt.Errorf("write xlsx: %w", err)
	}

	return &ExportResult{
		Data:        buf.Bytes(),
		ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		Filename:    "alumni_export.xlsx",
	}, nil
}

func rowDomainID(row do.AlumniExportRow) uint64 {
	if row.Enrollment == nil {
		return 0
	}
	return row.Enrollment.DataDomainID
}

func buildCSV(rows []do.AlumniExportRow, domainCodes map[uint64]string) (*ExportResult, error) {
	var buf bytes.Buffer

	// UTF-8 BOM
	buf.Write([]byte{0xEF, 0xBB, 0xBF})

	w := csv.NewWriter(&buf)
	if err := w.Write(alumniExportColumnHeaders); err != nil {
		return nil, fmt.Errorf("write csv header: %w", err)
	}
	for _, item := range rows {
		row := exportRow(item, domainCodes[rowDomainID(item)])
		if row == nil {
			continue
		}
		if err := w.Write(row); err != nil {
			return nil, fmt.Errorf("write csv row: %w", err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("flush csv: %w", err)
	}

	return &ExportResult{
		Data:        buf.Bytes(),
		ContentType: "text/csv; charset=utf-8",
		Filename:    "alumni_export.csv",
	}, nil
}
