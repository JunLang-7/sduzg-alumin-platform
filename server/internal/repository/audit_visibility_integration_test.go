package repository

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
	"gorm.io/gorm"
)

// TestAuditCrossDomainCorrectionRequiresBothSides 固定跨类别更正事件的可见性合同：
// 事件在目标类别下声明归属，但只有同时拥有原类别与目标类别的管理员才能读取，
// 仅持有单侧权限时不展示，避免泄露另一类别的字段旧值。
func TestAuditCrossDomainCorrectionRequiresBothSides(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, academic := lifecycleDomains(t, db)

	rollback := errRollbackAuditVisibility
	err := db.Transaction(func(tx *gorm.DB) error {
		profile := seedLifecycleAlumni(tx, "跨域更审计可见性测试",
			&model.AlumniEnrollment{DataDomainID: academic.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2020"},
		)
		operator := model.User{Account: "audit-visibility-operator", PasswordHash: "x", Role: common.RoleSuperAdmin, Status: common.UserStatusActive}
		if err := tx.Create(&operator).Error; err != nil {
			return err
		}

		detail := func(payload map[string]any) *string {
			encoded, err := json.Marshal(payload)
			if err != nil {
				return nil
			}
			text := string(encoded)
			return &text
		}
		targetID := profile.ID
		logs := []model.OperationLog{
			{
				OperatorID: operator.ID, OperatorRole: common.RoleSuperAdmin, Action: "update",
				TargetType: auditTargetAlumni, TargetID: &targetID,
				// 同类别内的普通学籍修改：仅声明本类别即可见。
				Detail: detail(map[string]any{
					"data_domain_ids": []uint64{mpa.ID},
					"changes":         []map[string]string{{"field_name": "grade", "old_value": "2019", "new_value": "2020"}},
				}),
			},
			{
				OperatorID: operator.ID, OperatorRole: common.RoleSuperAdmin, Action: "update",
				TargetType: auditTargetAlumni, TargetID: &targetID,
				// 跨类别更正：目标类别声明归属，但要求双侧权限。
				Detail: detail(map[string]any{
					"data_domain_ids":          []uint64{academic.ID},
					"required_data_domain_ids": []uint64{mpa.ID, academic.ID},
					"changes":                  []map[string]string{{"field_name": "data_domain_id", "old_value": "MPA专业学位研究生", "new_value": "学术学位研究生"}},
				}),
			},
			{
				OperatorID: operator.ID, OperatorRole: common.RoleSuperAdmin, Action: "update",
				TargetType: auditTargetAlumni, TargetID: &targetID,
				// 目标类别内部的普通修改，任何时间都应可见于目标类别管理员。
				Detail: detail(map[string]any{
					"data_domain_ids": []uint64{academic.ID},
					"changes":         []map[string]string{{"field_name": "major", "old_value": "公共管理", "new_value": "行政管理"}},
				}),
			},
		}
		if err := tx.Create(&logs).Error; err != nil {
			return err
		}

		repo := NewAuditRepository(tx)
		ctx := context.Background()
		listFor := func(scope visibility.Scope) []uint64 {
			items, total, err := repo.List(ctx, do.AuditQuery{
				// 集成测试与其他包共用一个数据库，可能会有额外日志，取最大页避免漏掉种子事件。
				Page: common.PageQuery{Page: 1, PageSize: common.MaxPageSize},
			}, scope)
			if err != nil {
				t.Fatalf("list audit for scope %+v: %v", scope, err)
			}
			if total < int64(len(items)) {
				t.Fatalf("total %d < items %d", total, len(items))
			}
			ids := make([]uint64, 0, len(items))
			for _, item := range items {
				ids = append(ids, item.ID)
			}
			return ids
		}

		crossID := logs[1].ID
		contains := func(ids []uint64, target uint64) bool {
			for _, id := range ids {
				if id == target {
					return true
				}
			}
			return false
		}
		containsAll := func(ids []uint64, targets ...uint64) bool {
			for _, target := range targets {
				if !contains(ids, target) {
					return false
				}
			}
			return true
		}

		academicScope := visibility.Of([]uint64{academic.ID})
		mpaScope := visibility.Of([]uint64{mpa.ID})
		dualScope := visibility.Of([]uint64{mpa.ID, academic.ID})

		if ids := listFor(academicScope); contains(ids, crossID) {
			t.Errorf("single-sided target domain admin must not read cross-domain correction event: %v", ids)
		}
		if ids := listFor(mpaScope); contains(ids, crossID) {
			t.Errorf("single-sided source domain admin must not read cross-domain correction event: %v", ids)
		}
		if ids := listFor(dualScope); !contains(ids, crossID) {
			t.Errorf("dual-sided admin should read cross-domain correction event: %v", ids)
		}
		if ids := listFor(academicScope); !contains(ids, logs[2].ID) {
			t.Errorf("target domain admin should read same-domain updates: %v", ids)
		}
		if ids := listFor(mpaScope); !contains(ids, logs[0].ID) {
			t.Errorf("scoped admin should read own-domain updates: %v", ids)
		}
		if ids := listFor(visibility.None()); len(ids) != 0 {
			t.Errorf("admin without visible domains must get an empty history: %v", ids)
		}
		// 同库还有其他包写入的日志，只要求超管能看到本用例的三条种子事件。
		if ids := listFor(visibility.All()); !containsAll(ids, logs[0].ID, logs[1].ID, logs[2].ID) {
			t.Errorf("super admin should read every seeded event, got %v", ids)
		}

		// 详情接口复用同一过滤条件，同样不能返回单侧不可见的更正事件。
		if _, err := repo.GetByID(ctx, crossID, do.AuditQuery{}, academicScope); err == nil {
			t.Errorf("detail endpoint leaked cross-domain correction event to a single-sided admin")
		}
		if _, err := repo.GetByID(ctx, crossID, do.AuditQuery{}, dualScope); err != nil {
			t.Errorf("dual-sided admin should read correction detail, got %v", err)
		}
		if _, err := repo.GetByID(ctx, crossID, do.AuditQuery{}, visibility.None()); !errors.Is(err, common.ErrAuditNotFound) {
			t.Errorf("detail without visible domains = %v, want ErrAuditNotFound", err)
		}
		if _, err := repo.GetByID(ctx, crossID, do.AuditQuery{}, visibility.All()); err != nil {
			t.Errorf("super admin should read correction detail, got %v", err)
		}

		return rollback
	})
	if err != rollback {
		t.Fatalf("transaction error = %v, want rollback sentinel", err)
	}
}

var errRollbackAuditVisibility = errAuditVisibilityRollback("rollback audit visibility test")

type errAuditVisibilityRollback string

func (e errAuditVisibilityRollback) Error() string { return string(e) }
