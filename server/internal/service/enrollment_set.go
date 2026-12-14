package service

import (
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
)

// EnrollmentSet 是一次保存涉及的“操作者当前可访问学籍 + 本次提交”快照。
//
// 版本冲突、删除标记、最后一段、层次与类别、跨域转出、文件变更约束都在这里
// 判断；它不访问数据库、不写日志、不控制事务，因此可以由编辑与后续导入路径
// 共用。仓储 Save 仍然是唯一执行行锁、版本条件更新和真实“至少一段有效学籍”
// 统计的地方：受限视野看不到隐藏学籍，最终裁决必须留在事务内。
type EnrollmentSet struct {
	scope         visibility.Scope
	existing      map[uint64]*model.AlumniEnrollment
	categoryCodes map[uint64]string
}

// NewEnrollmentSet 用操作者当前可访问的学籍和可见范围构造规则集合。
func NewEnrollmentSet(existing []*model.AlumniEnrollment, scope visibility.Scope) EnrollmentSet {
	byID := make(map[uint64]*model.AlumniEnrollment, len(existing))
	for _, enrollment := range existing {
		if enrollment == nil || enrollment.ID == 0 {
			continue
		}
		byID[enrollment.ID] = enrollment
	}
	return EnrollmentSet{scope: scope, existing: byID}
}

// WithCategoryCodes 注入数据域 ID 到培养类别编码的映射。
// 未注入（nil）或缺少编码时跳过层次与类别组合校验，保持历史档案可保存。
func (s EnrollmentSet) WithCategoryCodes(codes map[uint64]string) EnrollmentSet {
	s.categoryCodes = codes
	return s
}

// Validate 校验提交的学籍并返回归一后的提交内容。
//
// 返回的顺序与提交一致，可直接交给仓储保存；新学籍会补齐目标数据域，
// 省略数据域的既有学籍会保留原数据域。任何一项不合法都返回业务错误，
// 调用方不得写入。
func (s EnrollmentSet) Validate(submitted []do.AlumniEnrollmentInput) ([]do.AlumniEnrollmentInput, error) {
	validated := make([]do.AlumniEnrollmentInput, 0, len(submitted))
	seen := make(map[uint64]struct{}, len(submitted))
	deletedExisting := 0
	added := 0

	for _, input := range submitted {
		item := input
		if item.ID != 0 {
			// 同一段学籍不能被提交两次：无法判断删除与修改哪一个优先。
			if _, duplicate := seen[item.ID]; duplicate {
				return nil, common.ErrInvalidRequest
			}
			seen[item.ID] = struct{}{}
		}

		existing, accessible := s.existing[item.ID]
		if item.Deleted {
			// 删除已保存学籍必须显式标记，并携带已加载的版本用于并发冲突检查。
			if item.ID == 0 || item.Version == 0 {
				return nil, common.ErrInvalidRequest
			}
			if !accessible {
				// 不可见或不存在统一按不存在处理，避免借删除探测隐藏学籍。
				return nil, common.ErrEnrollmentNotFound
			}
			if len(item.ActivateFileIDs) > 0 || len(item.RemoveFileIDs) > 0 {
				// 删除学籍时不再处理文件变更，避免误删附件或激活草稿。
				return nil, common.ErrInvalidRequest
			}
			deletedExisting++
			validated = append(validated, item)
			continue
		}

		if item.Grade == "" {
			return nil, common.ErrInvalidRequest
		}
		if item.ID == 0 {
			if err := s.validateNewEnrollment(&item); err != nil {
				return nil, err
			}
			added++
			validated = append(validated, item)
			continue
		}

		if !accessible {
			return nil, common.ErrEnrollmentNotFound
		}
		if !validStoredTrainingLevel(item.TrainingLevel) {
			return nil, common.ErrInvalidTrainingLevel
		}
		if item.Version == 0 {
			return nil, common.ErrVersionConflict
		}
		if item.DataDomainID == 0 {
			item.DataDomainID = existing.DataDomainID
		}
		if item.DataDomainID != existing.DataDomainID && !s.scope.Allows(item.DataDomainID) {
			// 培养类别更正：普通管理员必须同时拥有原域和目标域权限。
			// 原域已由可访问集合保证；隐藏学籍不会进入集合，因此不能借
			// “先看到隐藏学籍再转入本人域”绕过数据域边界。
			return nil, common.ErrPermissionDenied
		}
		validated = append(validated, item)
	}

	if err := s.ValidateCategories(validated); err != nil {
		return nil, err
	}
	// 版本不匹配放在类别校验之后，与原有分层顺序保持一致：层次与类别组合
	// 不合法优先返回 400，并发冲突随后由这里预检、并由仓储在行锁内最终确认。
	if err := s.validateVersions(validated); err != nil {
		return nil, err
	}

	// 只有全量视野能确认“这真的是最后一段”：受限视野看不到隐藏学籍，
	// 删除唯一可见段后可能仍留有隐藏段，仓储会按全部有效学籍统计。
	// 全量视野下提前返回与仓储相同的业务错误，仓储的条件更新仍是最终裁决。
	if s.scope.IsAll() && added == 0 && len(s.existing) > 0 && deletedExisting == len(s.existing) {
		return nil, common.ErrLastEnrollment
	}
	return validated, nil
}

// ValidateNewEnrollment 应用新增学籍的结构与写入目标规则：年级、文件变更、
// 明确培养层次与目标数据域。层次与类别组合由 ValidateCategories 单独判断，
// 便于导入在确认数据域可用后给出对应的行级文案。只接受尚未落库的新增学籍。
func (s EnrollmentSet) ValidateNewEnrollment(item do.AlumniEnrollmentInput) (do.AlumniEnrollmentInput, error) {
	if item.ID != 0 || item.Deleted {
		return item, common.ErrInvalidRequest
	}
	if item.Grade == "" {
		return item, common.ErrInvalidRequest
	}
	if err := s.validateNewEnrollment(&item); err != nil {
		return item, err
	}
	return item, nil
}

// ValidateCategories 应用层次与培养类别组合校验；缺少类别编码时跳过。
func (s EnrollmentSet) ValidateCategories(items []do.AlumniEnrollmentInput) error {
	return validateEnrollmentTrainingCategories(items, s.categoryCodes)
}

// validateNewEnrollment 是新增学籍在编辑保存与导入之间共用的结构校验。
func (s EnrollmentSet) validateNewEnrollment(item *do.AlumniEnrollmentInput) error {
	if len(item.ActivateFileIDs) > 0 || len(item.RemoveFileIDs) > 0 {
		// 新增学籍尚未落库，不能提前绑定文件草稿。
		return common.ErrInvalidRequest
	}
	if !validExplicitTrainingLevel(item.TrainingLevel) {
		return common.ErrInvalidTrainingLevel
	}
	return assignEnrollmentDomainInScope(item, s.scope)
}

// validateVersions 预检已保存学籍的版本，避免把明显过期的提交送进事务。
// 仓储在行锁内仍按提交版本做条件更新，真正防止并发覆盖的仍是仓储。
func (s EnrollmentSet) validateVersions(items []do.AlumniEnrollmentInput) error {
	for _, item := range items {
		if item.ID == 0 {
			continue
		}
		existing, ok := s.existing[item.ID]
		if !ok {
			// 不存在或不可见的学籍已在结构校验中返回 ErrEnrollmentNotFound。
			continue
		}
		if item.Version != existing.Version {
			return common.ErrVersionConflict
		}
	}
	return nil
}

// validateEnrollmentTrainingCategories 判断培养层次与培养类别的组合是否合法。
// 无法解析类别编码时跳过组合校验，避免历史档案在配置缺失时无法保存。
func validateEnrollmentTrainingCategories(enrollments []do.AlumniEnrollmentInput, codes map[uint64]string) error {
	for _, item := range enrollments {
		if item.Deleted {
			continue
		}
		code := codes[item.DataDomainID]
		if code == "" {
			continue
		}
		if !common.TrainingLevelAllowsDataDomainCode(item.TrainingLevel, code) {
			return common.ErrEnrollmentCategoryMismatch
		}
	}
	return nil
}
