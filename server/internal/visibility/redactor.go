package visibility

import (
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/dto"
)

// Redactor 按观察者裁剪敏感字段。
//
// 规则只有一处：拥有 alumni.sensitive.read，或查看者就是档案本人。
// 列表与导出只对管理员开放，因此只有详情应用“本人例外”。
type Redactor struct {
	canReadSensitive bool
	self             *uint64
}

// NewRedactor 从请求授权上下文构造屏蔽器。
func NewRedactor(access common.AccessContext) Redactor {
	return Redactor{
		canReadSensitive: access.HasPermission(common.PermissionAlumniSensitiveRead),
		self:             access.AlumniID,
	}
}

// CanSeeSensitive 报告观察者能否看到 ownerID 的敏感字段。
func (r Redactor) CanSeeSensitive(ownerID uint64) bool {
	if r.canReadSensitive {
		return true
	}
	return r.self != nil && *r.self == ownerID
}

// MaskList 清空列表项中的敏感字段。列表只对管理员开放，不应用本人例外。
func (r Redactor) MaskList(items []dto.AlumniListItem) {
	if r.canReadSensitive {
		return
	}
	for i := range items {
		items[i].Mobile = nil
		items[i].Email = nil
		items[i].WorkUnit = nil
		items[i].Position = nil
	}
}

// MaskDetail 清空详情中的敏感字段；查看者本人或有敏感字段权限时保留。
func (r Redactor) MaskDetail(detail *dto.AlumniDetail, ownerID uint64) {
	if detail == nil || r.CanSeeSensitive(ownerID) {
		return
	}
	detail.Mobile = nil
	detail.Email = nil
	detail.WorkUnit = nil
	detail.Position = nil
	detail.MailingAddress = nil
}

// MaskExport 返回清空敏感字段后的导出行副本，不修改缓存或仓储返回的对象。
func (r Redactor) MaskExport(rows []do.AlumniExportRow) []do.AlumniExportRow {
	if r.canReadSensitive {
		return rows
	}
	masked := make([]do.AlumniExportRow, 0, len(rows))
	for _, row := range rows {
		if row.Profile == nil {
			continue
		}
		copiedProfile := *row.Profile
		copiedProfile.Mobile = nil
		copiedProfile.Email = nil
		copiedProfile.WorkUnit = nil
		copiedProfile.Position = nil
		copiedProfile.MailingAddress = nil
		copied := row
		copied.Profile = &copiedProfile
		masked = append(masked, copied)
	}
	return masked
}
