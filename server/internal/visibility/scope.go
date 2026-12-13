// Package visibility 统一回答“这次请求能看见哪些数据域、哪些字段”。
//
// 数据域可见性只有一种表示：Scope 的三态。调用方不再用空切片表示“全部”，
// 也不再各自判断“没有可见域”。
package visibility

import (
	"slices"
	"strconv"
	"strings"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
)

type scopeKind uint8

const (
	scopeNone scopeKind = iota
	scopeAll
	scopeDomains
)

// Scope 表示一次请求可见的数据域集合。
//
// 三态显式：All 不受限，Of(ids) 只含指定域，None 无可见域。
// 零值即 None；不存在“空切片等于全部”的隐含语义。
type Scope struct {
	kind scopeKind
	ids  []uint64
}

// All 返回不受数据域限制的范围，仅用于超级管理员和按本人限定的校友入口。
func All() Scope {
	return Scope{kind: scopeAll}
}

// None 返回没有可见数据域的范围。
func None() Scope {
	return Scope{}
}

// Of 构造指定数据域的范围。空输入、零 ID 与重复 ID 会被归一；归一后为空时返回 None。
func Of(ids []uint64) Scope {
	unique := make([]uint64, 0, len(ids))
	seen := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return None()
	}
	return Scope{kind: scopeDomains, ids: unique}
}

// From 返回请求观察者的数据域范围。
//
// 只有管理员按已分配的有效数据域受限；超级管理员与校友不受限，
// 校友端由路由和 GetMe 限定为本人。
func From(access common.AccessContext) Scope {
	if access.Role == common.RoleAdmin {
		return Of(access.DomainIDs)
	}
	return All()
}

// IsAll 报告范围是否不受数据域限制。
func (s Scope) IsAll() bool {
	return s.kind == scopeAll
}

// IsNone 报告范围是否没有任何可见数据域。
func (s Scope) IsNone() bool {
	return s.kind == scopeNone
}

// Allows 报告指定数据域是否在范围内。0 不是有效数据域，始终返回 false。
func (s Scope) Allows(id uint64) bool {
	if id == 0 {
		return false
	}
	switch s.kind {
	case scopeAll:
		return true
	case scopeDomains:
		for _, candidate := range s.ids {
			if candidate == id {
				return true
			}
		}
	}
	return false
}

// Narrow 把用户指定的数据域收窄到当前范围；未指定时原样返回。
func (s Scope) Narrow(requested *uint64) (Scope, error) {
	if requested == nil {
		return s, nil
	}
	if !s.Allows(*requested) {
		return None(), common.ErrPermissionDenied
	}
	return Of([]uint64{*requested}), nil
}

// FilterKind 是 Scope 交给仓储构造查询时的三种形态。
type FilterKind uint8

const (
	// FilterAll 不给查询加数据域条件。
	FilterAll FilterKind = iota
	// FilterNone 表示没有任何可见数据域，查询应当返回空结果。
	FilterNone
	// FilterSet 表示只允许 ids 中的数据域。
	FilterSet
)

// Filter 返回仓储构造过滤条件所需的三态。
// FilterSet 时 ids 非空；调用方必须先按 kind 分支，不能只判断 len(ids)。
func (s Scope) Filter() (FilterKind, []uint64) {
	switch s.kind {
	case scopeAll:
		return FilterAll, nil
	case scopeDomains:
		return FilterSet, slices.Clone(s.ids)
	default:
		return FilterNone, nil
	}
}

// Key 返回稳定、可用于缓存键的表示；数据域顺序不影响结果。
func (s Scope) Key() string {
	switch s.kind {
	case scopeAll:
		return "all"
	case scopeDomains:
		ids := slices.Clone(s.ids)
		slices.Sort(ids)
		parts := make([]string, len(ids))
		for i, id := range ids {
			parts[i] = strconv.FormatUint(id, 10)
		}
		return "domains:" + strings.Join(parts, ",")
	default:
		return "none"
	}
}

// Target 决定写入应落到哪个数据域。
//
// 显式指定时必须落在范围内。未指定时，单域管理员自动落到唯一授权域并返回 auto=true；
// 多域管理员与超级管理员返回 auto=false，由调用方要求显式数据域。
func (s Scope) Target(requested *uint64) (id uint64, auto bool, err error) {
	if s.IsNone() {
		return 0, false, common.ErrPermissionDenied
	}
	if requested != nil && *requested != 0 {
		if !s.Allows(*requested) {
			return 0, false, common.ErrPermissionDenied
		}
		return *requested, false, nil
	}
	if s.kind == scopeDomains && len(s.ids) == 1 {
		return s.ids[0], true, nil
	}
	return 0, false, nil
}
