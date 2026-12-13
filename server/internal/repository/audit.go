package repository

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	querypkg "github.com/JunLang-7/sduzg-alumin-platform/server/internal/query"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/hints"
)

const (
	auditTargetAlumni = "alumni_profile"
	auditTargetBatch  = "alumni_batch"

	// auditSortIndex 是操作历史列表排序用的复合索引 (created_at, id)，
	// 由迁移 011_add_audit_log_sort_index.sql 创建。
	auditSortIndex = "idx_logs_created_id"
)

// AuditEntry 是操作日志及其当前关联展示信息的查询结果。
type AuditEntry struct {
	ID           uint64  `gorm:"column:id"`
	OperatorID   uint64  `gorm:"column:operator_id"`
	OperatorRole string  `gorm:"column:operator_role"`
	Action       string  `gorm:"column:action"`
	TargetType   string  `gorm:"column:target_type"`
	TargetID     *uint64 `gorm:"column:target_id"`
	Detail       *string `gorm:"column:detail"`
	// 以下标量列只在列表查询中由 detail JSON 提取，避免把整块 detail 纳入排序行宽。
	DetailOperatorName      *string   `gorm:"column:detail_operator_name"`
	DetailOperatorRoleLabel *string   `gorm:"column:detail_operator_role_label"`
	DetailTargetID          *uint64   `gorm:"column:detail_target_id"`
	DetailTargetName        *string   `gorm:"column:detail_target_name"`
	DetailTargetMeta        *string   `gorm:"column:detail_target_meta"`
	DetailManagementScope   *string   `gorm:"column:detail_management_scope"`
	DetailSource            *string   `gorm:"column:detail_source"`
	DetailReason            *string   `gorm:"column:detail_reason"`
	DetailStatus            *string   `gorm:"column:detail_status"`
	CreatedAt               time.Time `gorm:"column:created_at"`
	OperatorName            *string   `gorm:"column:operator_name"`
	OperatorAccount         *string   `gorm:"column:operator_account"`
	TargetName              *string   `gorm:"column:target_name"`
}

// AuditStore 提供操作历史的只读查询能力。
//
// scope 是本次请求可见的数据域范围：All 不加数据域条件，None 返回空结果，
// Domains 只返回声明范围与请求范围相交的事件。范围三态由 visibility.Scope 统一表达，
// 查询结构不再单独携带数据域切片。
type AuditStore interface {
	List(ctx context.Context, query do.AuditQuery, scope visibility.Scope) ([]AuditEntry, int64, error)
	GetByID(ctx context.Context, id uint64, query do.AuditQuery, scope visibility.Scope) (*AuditEntry, error)
}

type AuditRepository struct {
	db *gorm.DB
}

func NewAuditRepository(db *gorm.DB) *AuditRepository {
	return &AuditRepository{db: db}
}

func (r *AuditRepository) List(ctx context.Context, listQuery do.AuditQuery, scope visibility.Scope) ([]AuditEntry, int64, error) {
	if r.db == nil {
		return nil, 0, common.ErrDatabaseUnavailable
	}
	if scope.IsNone() {
		// 没有可见数据域时直接返回空结果，连计数查询也不必发出。
		return nil, 0, nil
	}

	listQuery = listQuery.Normalize()
	countDB := r.scopeQuery(ctx)
	countDB = applyAuditFilters(countDB, listQuery, scope)
	var total int64
	if err := countDB.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	query := applyAuditSortIndex(r.listQuery(ctx))
	query = applyAuditFilters(query, listQuery, scope)
	var items []AuditEntry
	if err := query.
		Order(clause.OrderBy{
			Expression: clause.CommaExpression{
				Exprs: []clause.Expression{
					querypkg.Use(r.db).OperationLog.As("logs").CreatedAt.Desc(),
					querypkg.Use(r.db).OperationLog.As("logs").ID.Desc(),
				},
			},
		}).
		Offset(listQuery.Page.Offset()).
		Limit(listQuery.Page.PageSize).
		Scan(&items).Error; err != nil {
		return nil, 0, err
	}

	return items, total, nil
}

func (r *AuditRepository) GetByID(ctx context.Context, id uint64, listQuery do.AuditQuery, scope visibility.Scope) (*AuditEntry, error) {
	if r.db == nil {
		return nil, common.ErrDatabaseUnavailable
	}
	if id == 0 || scope.IsNone() {
		// 无可见数据域与记录不存在对外表现一致，避免泄露记录是否存在。
		return nil, common.ErrAuditNotFound
	}

	var item AuditEntry
	listQuery = listQuery.Normalize()
	operationLogQuery := querypkg.Use(r.db).OperationLog.As("logs")
	result := r.detailQuery(ctx).
		Where(operationLogQuery.ID.Eq(id)).
		Where(operationLogQuery.TargetType.In(auditTargetAlumni, auditTargetBatch)).
		Scopes(func(db *gorm.DB) *gorm.DB { return applyAuditFilters(db, listQuery, scope) }).
		Limit(1).
		Scan(&item)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, common.ErrAuditNotFound
	}

	return &item, nil
}

// detailQuery 返回包含整块 detail 的查询，供详情接口使用。
func (r *AuditRepository) detailQuery(ctx context.Context) *gorm.DB {
	return r.scopeQuery(ctx).
		Select(`
			logs.id,
			logs.operator_id,
			logs.operator_role,
			logs.action,
			logs.target_type,
			logs.target_id,
			logs.detail,
			logs.created_at,
			COALESCE(NULLIF(users.real_name, ''), users.account) AS operator_name,
			users.account AS operator_account,
			alumni_profiles.name AS target_name`)
}

// listQuery 只提取列表展示所需的 detail 标量字段，不 SELECT 整块 detail。
//
// 注意：即使只取标量，SELECT 中引用 detail 仍会让 filesort 物化整块 JSON，
// 因此必须配合 applyAuditSortIndex 的索引提示彻底避免 filesort。
func (r *AuditRepository) listQuery(ctx context.Context) *gorm.DB {
	return r.scopeQuery(ctx).
		Select(`
			logs.id,
			logs.operator_id,
			logs.operator_role,
			logs.action,
			logs.target_type,
			logs.target_id,
			logs.created_at,
			JSON_UNQUOTE(JSON_EXTRACT(logs.detail, '$.operator_name')) AS detail_operator_name,
			JSON_UNQUOTE(JSON_EXTRACT(logs.detail, '$.operator_role_label')) AS detail_operator_role_label,
			CAST(NULLIF(JSON_UNQUOTE(JSON_EXTRACT(logs.detail, '$.target_id')), 'null') AS UNSIGNED) AS detail_target_id,
			JSON_UNQUOTE(JSON_EXTRACT(logs.detail, '$.target_name')) AS detail_target_name,
			JSON_UNQUOTE(JSON_EXTRACT(logs.detail, '$.target_meta')) AS detail_target_meta,
			JSON_UNQUOTE(JSON_EXTRACT(logs.detail, '$.management_scope')) AS detail_management_scope,
			JSON_UNQUOTE(JSON_EXTRACT(logs.detail, '$.source')) AS detail_source,
			JSON_UNQUOTE(JSON_EXTRACT(logs.detail, '$.reason')) AS detail_reason,
			JSON_UNQUOTE(JSON_EXTRACT(logs.detail, '$.status')) AS detail_status,
			COALESCE(NULLIF(users.real_name, ''), users.account) AS operator_name,
			users.account AS operator_account,
			alumni_profiles.name AS target_name`)
}

func (r *AuditRepository) scopeQuery(ctx context.Context) *gorm.DB {
	return r.db.WithContext(ctx).
		Table("operation_logs AS logs").
		Joins("LEFT JOIN users ON users.id = logs.operator_id").
		Joins("LEFT JOIN alumni_profiles ON logs.target_type = ? AND alumni_profiles.id = logs.target_id", auditTargetAlumni)
}

// applyAuditSortIndex 给列表查询加上索引提示，引导 MySQL 走 (created_at, id)
// 复合索引的反向扫描。
//
// 不能依赖优化器自行选择：优化器只按统计信息估算行数，不知道 detail 列可能极大，
// 因此会选 idx_logs_target 并对结果做 filesort。而 MySQL 的 filesort 会在排序前
// 物化包含被引用列的整行——只要 SELECT 里出现 detail（哪怕只是 JSON_EXTRACT
// 取一个标量），整块数百 KB 的 JSON 就会进入排序缓冲区，超出 sort_buffer_size
// 即报 1038 (Out of sort memory)。
//
// 提示生效时排序由索引提供，filesort 根本不发生，detail 的体积不再影响列表查询。
// 这里用优化器提示而不是 FORCE INDEX：提示在索引缺失时只会降级为普通执行计划
// 并产生告警，而 FORCE INDEX 会直接报 1176 (Key doesn't exist) 让整个列表不可用。
func applyAuditSortIndex(db *gorm.DB) *gorm.DB {
	return db.Clauses(hints.New("INDEX(logs " + auditSortIndex + ")"))
}

func applyAuditFilters(db *gorm.DB, auditQuery do.AuditQuery, scope visibility.Scope) *gorm.DB {
	filterKind, domainIDs := scope.Filter()
	if filterKind == visibility.FilterNone {
		return db.Where("1 = 0")
	}
	operationLogQuery := querypkg.Use(db).OperationLog.As("logs")
	var authorizedDomains string
	if filterKind == visibility.FilterSet {
		domainJSON, _ := json.Marshal(domainIDs)
		authorizedDomains = string(domainJSON)
	}

	db = db.Where(operationLogQuery.TargetType.In(auditTargetAlumni, auditTargetBatch))
	if auditQuery.StartAt != nil {
		db = db.Where(operationLogQuery.CreatedAt.Gte(*auditQuery.StartAt))
	}
	if auditQuery.EndAt != nil {
		db = db.Where(operationLogQuery.CreatedAt.Lt(*auditQuery.EndAt))
	}
	if auditQuery.Action != "" {
		db = db.Where(operationLogQuery.Action.Eq(auditQuery.Action))
	}
	if auditQuery.TargetID != nil {
		db = db.Where(clause.Or(
			clause.And(operationLogQuery.TargetType.Eq(auditTargetAlumni),
				operationLogQuery.TargetID.Eq(*auditQuery.TargetID)),
			auditBatchMemberFilter(*auditQuery.TargetID, filterKind, authorizedDomains, domainIDs),
		))
	}
	if auditQuery.ManagementScope != "" {
		db = db.Where(
			gorm.Expr(
				"JSON_UNQUOTE(JSON_EXTRACT(?, '$.management_scope')) = ?",
				operationLogQuery.Detail,
				auditQuery.ManagementScope,
			),
		)
	}
	if filterKind == visibility.FilterSet {
		// 新日志与迁移后的旧日志都在 detail.data_domain_ids 中声明归属数据域；
		// 缺失该字段的少数历史事件（如校友本人早期自助修改）按该校友当前可访问学籍
		// 保守兜底，仍要求至少一段在授权范围内。
		db = db.Where(clause.Or(
			gorm.Expr(
				"JSON_OVERLAPS(JSON_EXTRACT(?, '$.data_domain_ids'), CAST(? AS JSON))",
				operationLogQuery.Detail,
				authorizedDomains,
			),
			clause.And(
				operationLogQuery.TargetType.Eq(auditTargetAlumni),
				gorm.Expr(
					"JSON_EXTRACT(?, '$.data_domain_ids') IS NULL",
					operationLogQuery.Detail,
				),
				gorm.Expr(
					"EXISTS (SELECT 1 FROM alumni_enrollments AS ae WHERE ae.alumni_id = logs.target_id AND ae.status = ? AND ae.deleted_at IS NULL AND ae.data_domain_id IN ?)",
					common.AlumniStatusActive,
					domainIDs,
				),
			),
		))
		// 跨类别更正事件携带新旧两侧字段值，要求查询者同时拥有声明的全部数据域，
		// 仅持有单侧权限时不展示该事件，避免泄露另一类别资料。
		db = db.Where(gorm.Expr(
			"(JSON_EXTRACT(?, '$.required_data_domain_ids') IS NULL OR JSON_CONTAINS(CAST(? AS JSON), JSON_EXTRACT(?, '$.required_data_domain_ids')))",
			operationLogQuery.Detail,
			authorizedDomains,
			operationLogQuery.Detail,
		))
	}
	return db
}

func auditBatchMemberFilter(alumniID uint64, filterKind visibility.FilterKind, authorizedDomains string, domainIDs []uint64) clause.Expression {
	memberPath := `$.batch_member_domains."` + strconv.FormatUint(alumniID, 10) + `"`
	var member clause.Expression = gorm.Expr("JSON_EXTRACT(logs.detail, ?) IS NOT NULL", memberPath)
	var legacyMember clause.Expression = gorm.Expr(`
		JSON_EXTRACT(logs.detail, '$.batch_member_domains') IS NULL
		AND JSON_CONTAINS(JSON_EXTRACT(logs.detail, '$.batch_created_alumni'),
			JSON_OBJECT('id', CAST(? AS UNSIGNED)))`, alumniID)
	isImport := gorm.Expr("logs.target_type = ? AND logs.action = 'import'", auditTargetBatch)
	if filterKind == visibility.FilterAll {
		// 不受数据域限制时，批次里出现过该成员即可见。
		return clause.And(isImport, clause.Or(member, legacyMember))
	}

	member = gorm.Expr("JSON_CONTAINS(CAST(? AS JSON), JSON_EXTRACT(logs.detail, ?))", authorizedDomains, memberPath)
	// 旧批次未逐人记录导入时的数据域。仅在操作者拥有整批声明的域时显示历史。
	legacyMember = clause.And(legacyMember, gorm.Expr(
		"JSON_CONTAINS(CAST(? AS JSON), JSON_EXTRACT(logs.detail, '$.data_domain_ids'))", authorizedDomains))
	activeProfileInScope := gorm.Expr(`EXISTS (
		SELECT 1 FROM alumni_enrollments AS member_enrollment
		JOIN alumni_profiles AS member_profile ON member_profile.id = member_enrollment.alumni_id
		WHERE member_profile.id = ? AND member_profile.status = ? AND member_profile.deleted_at IS NULL
		  AND member_enrollment.status = ? AND member_enrollment.deleted_at IS NULL
		  AND member_enrollment.data_domain_id IN ?)`,
		alumniID, common.AlumniStatusActive, common.AlumniStatusActive, domainIDs)
	return clause.And(isImport, activeProfileInScope, clause.Or(member, legacyMember))
}

var _ AuditStore = (*AuditRepository)(nil)
