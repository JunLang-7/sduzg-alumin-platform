package service

import (
	"strings"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
)

// 导入/导出表只由本文件的列定义驱动：表头、导出取值、导入读取都在列上声明。
// 历史模板不再各维护一套表头数组，而是“列定义 + 布局”的组合。

const (
	// domainSheetHeader 是当前与 16 列历史模板里的所属领域列。
	domainSheetHeader = "所属领域"
	// trainingLevelSheetHeader 是当前模板独有的培养层次列。
	trainingLevelSheetHeader = "培养层次"
)

// alumniSheetColumn 是导入/导出表的一列。
// value 负责导出行取值，read 负责把单元格写回导入行；
// read 为 nil 表示该列不直接对应字段（如所属领域由行级数据域规则处理）。
type alumniSheetColumn struct {
	header string
	value  func(row do.AlumniExportRow, domainCode string) string
	read   func(target *parsedImportRow, cell string)
}

// alumniSheetColumns 是当前导出/模板列的唯一定义：一行一段学籍，个人信息重复填充。
var alumniSheetColumns = []alumniSheetColumn{
	{
		header: "姓名",
		value:  func(row do.AlumniExportRow, _ string) string { return row.Profile.Name },
		read:   func(target *parsedImportRow, cell string) { target.personal.Name = cell },
	},
	{
		header: trainingLevelSheetHeader,
		value: func(row do.AlumniExportRow, _ string) string {
			return TrainingLevelLabel(row.Enrollment.TrainingLevel)
		},
		read: func(target *parsedImportRow, cell string) {
			target.enrollment.TrainingLevel = parseTrainingLevel(cell)
		},
	},
	{
		header: "年级",
		value:  func(row do.AlumniExportRow, _ string) string { return row.Enrollment.Grade },
		read:   func(target *parsedImportRow, cell string) { target.enrollment.Grade = cell },
	},
	{
		header: "班级",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.ClassName) },
		read:   func(target *parsedImportRow, cell string) { target.enrollment.ClassName = optionalImportValue(cell) },
	},
	{
		header: "届数",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.Cohort) },
		read:   func(target *parsedImportRow, cell string) { target.enrollment.Cohort = optionalImportValue(cell) },
	},
	{
		header: "辅导员",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.Counselor) },
		read:   func(target *parsedImportRow, cell string) { target.enrollment.Counselor = optionalImportValue(cell) },
	},
	{
		header: "导师",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.Mentor) },
		read:   func(target *parsedImportRow, cell string) { target.enrollment.Mentor = optionalImportValue(cell) },
	},
	{
		header: "专业",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.Major) },
		read:   func(target *parsedImportRow, cell string) { target.enrollment.Major = optionalImportValue(cell) },
	},
	{
		header: "培养方式",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Enrollment.TrainingMode) },
		read:   func(target *parsedImportRow, cell string) { target.enrollment.TrainingMode = optionalImportValue(cell) },
	},
	{
		header: "行业",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Industry) },
		read:   func(target *parsedImportRow, cell string) { target.personal.Industry = optionalImportValue(cell) },
	},
	{
		header: "工作单位",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.WorkUnit) },
		read:   func(target *parsedImportRow, cell string) { target.personal.WorkUnit = optionalImportValue(cell) },
	},
	{
		header: "职务",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Position) },
		read:   func(target *parsedImportRow, cell string) { target.personal.Position = optionalImportValue(cell) },
	},
	{
		header: "通讯地址",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.MailingAddress) },
		read:   func(target *parsedImportRow, cell string) { target.personal.MailingAddress = optionalImportValue(cell) },
	},
	{
		header: "性别",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Gender) },
		read:   func(target *parsedImportRow, cell string) { target.personal.Gender = optionalImportValue(cell) },
	},
	{
		header: "手机号",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Mobile) },
		read:   func(target *parsedImportRow, cell string) { target.personal.Mobile = optionalImportValue(cell) },
	},
	{
		header: "邮箱",
		value:  func(row do.AlumniExportRow, _ string) string { return stringOrEmpty(row.Profile.Email) },
		read:   func(target *parsedImportRow, cell string) { target.personal.Email = optionalImportValue(cell) },
	},
	{
		header: domainSheetHeader,
		value:  func(_ do.AlumniExportRow, domainCode string) string { return domainCode },
	},
}

// optionalImportValue 把空单元格读成 nil，保持“未填写”与“填空串”的语义一致。
func optionalImportValue(cell string) *string {
	if cell == "" {
		return nil
	}
	return &cell
}

// sheetHeaders 返回一组列的表头顺序。
func sheetHeaders(columns []alumniSheetColumn) []string {
	headers := make([]string, len(columns))
	for i, column := range columns {
		headers[i] = column.header
	}
	return headers
}

func sheetColumnIndex(columns []alumniSheetColumn, header string) int {
	for i, column := range columns {
		if column.header == header {
			return i
		}
	}
	return -1
}

// selectSheetColumns 按表头从统一列定义里挑出模板列，避免维护第二套列数据。
// 表头写错属于编码错误，初始化时直接失败，避免导入静默错位。
func selectSheetColumns(headers ...string) []alumniSheetColumn {
	columns := make([]alumniSheetColumn, len(headers))
	for i, header := range headers {
		index := sheetColumnIndex(alumniSheetColumns, header)
		if index < 0 {
			panic("unknown alumni sheet column: " + header)
		}
		columns[i] = alumniSheetColumns[index]
	}
	return columns
}

// alumniExportColumnHeaders 由列定义派生，导出与模板共用同一顺序。
var alumniExportColumnHeaders = sheetHeaders(alumniSheetColumns)

// legacyAlumniSheetColumns 是 15 列历史模板的列顺序：复用当前列定义，只是没有培养层次与所属领域。
var legacyAlumniSheetColumns = selectSheetColumns(
	"姓名", "年级", "班级", "届数", "辅导员", "导师", "专业", "培养方式",
	"行业", "工作单位", "职务", "通讯地址", "性别", "手机号", "邮箱",
)

// legacyDomainAlumniSheetColumns 是 16 列历史模板：15 列 + 所属领域。
var legacyDomainAlumniSheetColumns = append(append([]alumniSheetColumn{}, legacyAlumniSheetColumns...),
	selectSheetColumns(domainSheetHeader)[0])

// alumniSheetLayout 描述一份模板：列顺序决定读取位置，缺列时导入回退到历史规则。
type alumniSheetLayout struct {
	columns        []alumniSheetColumn
	domainColumn   int
	trainingColumn int
}

func newAlumniSheetLayout(columns []alumniSheetColumn) alumniSheetLayout {
	return alumniSheetLayout{
		columns:        columns,
		domainColumn:   sheetColumnIndex(columns, domainSheetHeader),
		trainingColumn: sheetColumnIndex(columns, trainingLevelSheetHeader),
	}
}

// headers 返回该模板的表头顺序，供表头检测与测试使用。
func (l alumniSheetLayout) headers() []string {
	return sheetHeaders(l.columns)
}

// hasDomainColumn 报告模板是否带所属领域列。
func (l alumniSheetLayout) hasDomainColumn() bool {
	return l.domainColumn >= 0
}

// inferTrainingLevel 报告模板是否缺少培养层次列；历史模板需要按数据域推断。
func (l alumniSheetLayout) inferTrainingLevel() bool {
	return l.trainingColumn < 0
}

// domainValue 读取该行所属领域原文；模板没有该列时返回空串。
func (l alumniSheetLayout) domainValue(row []string) string {
	return strings.TrimSpace(cellValue(row, l.domainColumn))
}

var (
	// currentAlumniSheetLayout 与导出模板共用列定义，导出文件可直接回灌。
	currentAlumniSheetLayout      = newAlumniSheetLayout(alumniSheetColumns)
	legacyDomainAlumniSheetLayout = newAlumniSheetLayout(legacyDomainAlumniSheetColumns)
	legacyAlumniSheetLayout       = newAlumniSheetLayout(legacyAlumniSheetColumns)
)

// alumniSheetLayouts 是按优先级排列的可识别模板：当前模板优先，其次 16 列、15 列历史模板。
var alumniSheetLayouts = []alumniSheetLayout{
	currentAlumniSheetLayout,
	legacyDomainAlumniSheetLayout,
	legacyAlumniSheetLayout,
}
