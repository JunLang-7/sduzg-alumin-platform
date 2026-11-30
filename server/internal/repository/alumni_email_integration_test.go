package repository

import (
	"errors"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
)

func TestAlumniRepositoryFindUniqueByEmail(t *testing.T) {
	db := openLifecycleTestDB(t)
	tx := db.Begin()
	t.Cleanup(func() { tx.Rollback() })
	ctx := t.Context()
	repo := NewAlumniRepository(tx)
	const email = "greeting-264@example.com"
	insert := func(name, status string) {
		t.Helper()
		profile := &model.AlumniProfile{Name: name, Status: status, Version: 1, Email: new(email), Gender: new("女")}
		if err := tx.Create(profile).Error; err != nil {
			t.Fatal(err)
		}
	}
	insert("李四", common.AlumniStatusActive)
	insert("已删除校友", common.AlumniStatusDeleted)

	profile, err := repo.FindUniqueByEmail(ctx, "GREETING-264@example.com")
	if err != nil || profile.Name != "李四" || profile.Gender == nil || *profile.Gender != "女" {
		t.Fatalf("unexpected unique match: %+v, %v", profile, err)
	}
	insert("重名邮箱", common.AlumniStatusActive)
	for _, target := range []string{email, "unknown@example.com"} {
		if match, err := repo.FindUniqueByEmail(ctx, target); match != nil || !errors.Is(err, common.ErrAlumniNotFound) {
			t.Fatalf("expected no unique match for %s, got %+v, %v", target, match, err)
		}
	}
}
