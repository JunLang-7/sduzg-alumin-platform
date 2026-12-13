package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/do"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/visibility"
	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func openLifecycleTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("TEST_MYSQL_DSN is not configured")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql database: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func lifecycleDomains(t *testing.T, db *gorm.DB) (mpa, academic model.DataDomain) {
	t.Helper()
	if err := db.Where("code = ?", common.DataDomainMPA).First(&mpa).Error; err != nil {
		t.Fatalf("find MPA data domain: %v", err)
	}
	if err := db.Where("code = ?", common.DataDomainAcademicGraduate).First(&academic).Error; err != nil {
		t.Fatalf("find academic graduate data domain: %v", err)
	}
	return mpa, academic
}

func seedLifecycleAlumni(tx *gorm.DB, name string, enrollments ...*model.AlumniEnrollment) *model.AlumniProfile {
	profile := &model.AlumniProfile{Name: name, Status: common.AlumniStatusActive, Version: 1}
	if err := tx.Create(profile).Error; err != nil {
		panic(err)
	}
	for _, enrollment := range enrollments {
		enrollment.AlumniID = profile.ID
		if enrollment.Status == "" {
			enrollment.Status = common.AlumniStatusActive
		}
		if enrollment.Version == 0 {
			enrollment.Version = 1
		}
		if err := tx.Create(enrollment).Error; err != nil {
			panic(err)
		}
	}
	return profile
}

func TestAlumniRepositorySaveRetriesOnlyMySQLDeadlock(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mysqlCode    uint16
		failures     int
		wantAttempts int
		wantCommit   bool
	}{
		{name: "one deadlock", mysqlCode: 1213, failures: 1, wantAttempts: 2, wantCommit: true},
		{name: "repeated deadlock", mysqlCode: 1213, failures: 2, wantAttempts: 2},
		{name: "lock wait timeout", mysqlCode: 1205, failures: 1, wantAttempts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openLifecycleTestDB(t)
			mpa, _ := lifecycleDomains(t, db)
			operatorID := uint64(7)
			kept := &model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2020级"}
			removed := &model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2022级"}
			profile := seedLifecycleAlumni(db, "学籍死锁回归测试", kept, removed)
			t.Cleanup(func() {
				for _, err := range []error{
					db.Unscoped().Where("enrollment_id IN ?", []uint64{kept.ID, removed.ID}).Delete(&model.AlumniFile{}).Error,
					db.Unscoped().Where("alumni_id = ?", profile.ID).Delete(&model.AlumniEnrollment{}).Error,
					db.Unscoped().Delete(profile).Error,
				} {
					if err != nil {
						t.Errorf("clean up deadlock fixture: %v", err)
					}
				}
			})

			files := []*model.AlumniFile{
				{EnrollmentID: &kept.ID, FileType: common.FileTypeDegreeArchive, Status: common.FileStatusActive,
					ObjectKey: fmt.Sprintf("save-deadlock/%d/formal.pdf", profile.ID), OriginalName: "formal.pdf", MimeType: "application/pdf"},
				{EnrollmentID: &removed.ID, FileType: common.FileTypeAcademicRecord, Status: common.FileStatusDraft, UploadedBy: &operatorID,
					ObjectKey: fmt.Sprintf("save-deadlock/%d/draft.pdf", profile.ID), OriginalName: "draft.pdf", MimeType: "application/pdf"},
			}
			if err := db.Create(&files).Error; err != nil {
				t.Fatalf("seed files: %v", err)
			}

			attempts := 0
			// 在前一段学籍的附件更新之后模拟草稿锁查询失败，以验证整笔事务的回滚与重放。
			if err := db.Callback().Query().After("gorm:query").Register("test:save_draft_lock_error", func(tx *gorm.DB) {
				if tx.Statement.Table != model.TableNameAlumniFile || !strings.Contains(tx.Statement.SQL.String(), "uploaded_by = ?") {
					return
				}
				attempts++
				if attempts <= tc.failures && tx.Error == nil {
					_ = tx.AddError(&mysqldriver.MySQLError{Number: tc.mysqlCode, Message: "simulated draft lock error"})
				}
			}); err != nil {
				t.Fatalf("register test query callback: %v", err)
			}

			result, err := NewAlumniRepository(db).Save(context.Background(), profile.ID, do.AlumniSaveInput{
				Version: profile.Version, Personal: do.AlumniPersonalInput{Name: profile.Name},
				Enrollments: []do.AlumniEnrollmentInput{
					{ID: kept.ID, Version: kept.Version, TrainingLevel: kept.TrainingLevel, Grade: kept.Grade, RemoveFileIDs: []uint64{files[0].ID}},
					{ID: removed.ID, Version: removed.Version, Deleted: true},
				},
			}, operatorID, visibility.All())
			if attempts != tc.wantAttempts {
				t.Errorf("draft lock attempts = %d, want %d (save error: %v)", attempts, tc.wantAttempts, err)
			}
			wantVersion, wantStatus := profile.Version, common.AlumniStatusActive
			if tc.wantCommit {
				if err != nil {
					t.Fatalf("save after deadlock: %v", err)
				}
				wantVersion++
				wantStatus = common.AlumniStatusDeleted
				if !slices.Equal(result.RemovedObjectKeys, []string{files[0].ObjectKey, files[1].ObjectKey}) ||
					len(result.FileChanges) != 1 || result.FileChanges[0].FileID != files[0].ID || !result.FileChanges[0].Removed {
					t.Fatalf("save returned file changes outside the committed attempt: %+v", result)
				}
			} else {
				var mysqlErr *mysqldriver.MySQLError
				if result != nil || !errors.As(err, &mysqlErr) || mysqlErr.Number != tc.mysqlCode {
					t.Fatalf("save = (%+v, %v), want MySQL error %d", result, err, tc.mysqlCode)
				}
			}

			var storedProfile model.AlumniProfile
			if err := db.First(&storedProfile, profile.ID).Error; err != nil || storedProfile.Version != wantVersion {
				t.Fatalf("profile version = %d, want %d (read error: %v)", storedProfile.Version, wantVersion, err)
			}
			var storedEnrollment model.AlumniEnrollment
			if err := db.Unscoped().First(&storedEnrollment, removed.ID).Error; err != nil || storedEnrollment.Status != wantStatus {
				t.Fatalf("enrollment state = %s, want %s (read error: %v)", storedEnrollment.Status, wantStatus, err)
			}
			for _, file := range files {
				var stored model.AlumniFile
				want := file.Status
				if tc.wantCommit {
					want = common.FileStatusDeleted
				}
				if err := db.Unscoped().First(&stored, file.ID).Error; err != nil || stored.Status != want {
					t.Fatalf("file state = %s, want %s (read error: %v)", stored.Status, want, err)
				}
			}
		})
	}
}

func TestAlumniRepositorySoftDeletesSingleEnrollmentAndKeepsFiles(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, academic := lifecycleDomains(t, db)

	rollback := errors.New("rollback lifecycle test")
	err := db.Transaction(func(tx *gorm.DB) error {
		ctx := context.Background()
		repo := NewAlumniRepository(tx)
		profile := seedLifecycleAlumni(tx, "多段学籍删除测试",
			&model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2014"},
			&model.AlumniEnrollment{DataDomainID: academic.ID, TrainingLevel: common.TrainingLevelDoctor, Grade: "2020"},
		)
		var kept []model.AlumniEnrollment
		if err := tx.Where("alumni_id = ?", profile.ID).Order("id ASC").Find(&kept).Error; err != nil {
			return err
		}
		activeFile := &model.AlumniFile{
			EnrollmentID: &kept[1].ID, FileType: common.FileTypeDegreeArchive, ObjectKey: "lifecycle/kept.pdf",
			OriginalName: "博士学位.pdf", FileSize: 128, MimeType: "application/pdf", Status: common.FileStatusActive,
		}
		draftOwner := uint64(7)
		otherOwner := uint64(8)
		drafts := []*model.AlumniFile{
			{
				EnrollmentID: &kept[1].ID, FileType: common.FileTypeAcademicRecord, ObjectKey: "lifecycle/own-draft.pdf",
				OriginalName: "本人草稿.pdf", FileSize: 32, MimeType: "application/pdf",
				Status: common.FileStatusDraft, UploadedBy: &draftOwner,
			},
			{
				EnrollmentID: &kept[1].ID, FileType: common.FileTypeAcademicRecord, ObjectKey: "lifecycle/other-draft.pdf",
				OriginalName: "他人草稿.pdf", FileSize: 32, MimeType: "application/pdf",
				Status: common.FileStatusDraft, UploadedBy: &otherOwner,
			},
		}
		for _, file := range append([]*model.AlumniFile{activeFile}, drafts...) {
			if err := tx.Create(file).Error; err != nil {
				return err
			}
		}

		result, err := repo.Save(ctx, profile.ID, do.AlumniSaveInput{
			Version:  1,
			Personal: do.AlumniPersonalInput{Name: profile.Name},
			Enrollments: []do.AlumniEnrollmentInput{
				{ID: kept[0].ID, Version: kept[0].Version, DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2014级"},
				{ID: kept[1].ID, Version: kept[1].Version, Deleted: true},
			},
		}, 7, visibility.All())
		if err != nil {
			return err
		}
		if !result.Visible || result.Record == nil || len(result.Record.Enrollments) != 1 {
			t.Fatalf("after delete visible=%t enrollments=%+v, want one remaining", result.Visible, result.Record)
		}
		if result.Record.Enrollments[0].ID != kept[0].ID {
			t.Fatalf("remaining enrollment = %d, want %d", result.Record.Enrollments[0].ID, kept[0].ID)
		}
		if len(result.RemovedObjectKeys) != 1 || result.RemovedObjectKeys[0] != "lifecycle/own-draft.pdf" {
			t.Fatalf("removed object keys = %v, want only the operator's own draft", result.RemovedObjectKeys)
		}

		var deleted model.AlumniEnrollment
		if err := tx.Unscoped().First(&deleted, kept[1].ID).Error; err != nil {
			return err
		}
		if deleted.Status != common.AlumniStatusDeleted || !deleted.DeletedAt.Valid {
			t.Fatalf("enrollment not soft deleted: %+v", deleted)
		}
		if deleted.Version != kept[1].Version+1 {
			t.Fatalf("deleted version = %d, want %d", deleted.Version, kept[1].Version+1)
		}

		var files []model.AlumniFile
		if err := tx.Unscoped().Where("enrollment_id = ?", kept[1].ID).Order("id ASC").Find(&files).Error; err != nil {
			return err
		}
		if len(files) != 3 {
			return errors.New("expected all enrollment files to be kept")
		}
		if files[0].Status != common.FileStatusActive || files[0].DeletedAt.Valid {
			t.Fatalf("active attachment must survive enrollment deletion: %+v", files[0])
		}
		if files[1].Status != common.FileStatusDeleted || !files[1].DeletedAt.Valid {
			t.Fatalf("operator draft should be cleaned up: %+v", files[1])
		}
		if files[2].Status != common.FileStatusDraft || files[2].DeletedAt.Valid {
			t.Fatalf("other operator's draft must be untouched: %+v", files[2])
		}

		var profileAfter model.AlumniProfile
		if err := tx.First(&profileAfter, profile.ID).Error; err != nil {
			return err
		}
		if profileAfter.Status != common.AlumniStatusActive || profileAfter.DeletedAt.Valid {
			t.Fatalf("profile must stay active: %+v", profileAfter)
		}

		if _, err := repo.GetDetail(ctx, profile.ID, visibility.All()); err != nil {
			return err
		}
		if _, err := repo.GetEnrollment(ctx, profile.ID, kept[1].ID, visibility.All()); !errors.Is(err, common.ErrEnrollmentNotFound) {
			t.Errorf("deleted enrollment should be unreadable, got %v", err)
		}
		rows, err := repo.ListAll(ctx, do.AlumniListQuery{}, visibility.All())
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Profile != nil && row.Profile.ID == profile.ID && row.Enrollment != nil && row.Enrollment.ID == kept[1].ID {
				t.Errorf("soft-deleted enrollment leaked into export")
			}
		}

		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction error = %v, want rollback sentinel", err)
	}
}

func TestAlumniRepositoryRejectsDeletingLastActiveEnrollment(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, _ := lifecycleDomains(t, db)

	rollback := errors.New("rollback last enrollment test")
	err := db.Transaction(func(tx *gorm.DB) error {
		repo := NewAlumniRepository(tx)
		profile := seedLifecycleAlumni(tx, "最后一段学籍删除测试",
			&model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2016"},
		)
		var only model.AlumniEnrollment
		if err := tx.Where("alumni_id = ?", profile.ID).First(&only).Error; err != nil {
			return err
		}
		_, err := repo.Save(context.Background(), profile.ID, do.AlumniSaveInput{
			Version:  1,
			Personal: do.AlumniPersonalInput{Name: profile.Name},
			Enrollments: []do.AlumniEnrollmentInput{
				{ID: only.ID, Version: only.Version, Deleted: true},
			},
		}, 7, visibility.All())
		if !errors.Is(err, common.ErrLastEnrollment) {
			t.Errorf("deleting the last active enrollment error = %v, want ErrLastEnrollment", err)
		}
		var reloaded model.AlumniEnrollment
		if err := tx.First(&reloaded, only.ID).Error; err != nil {
			return err
		}
		if reloaded.Status != common.AlumniStatusActive {
			t.Errorf("rollback failed, enrollment status = %q", reloaded.Status)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction error = %v, want rollback sentinel", err)
	}
}

func TestAlumniRepositoryRejectsStaleEnrollmentVersionOnDelete(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, academic := lifecycleDomains(t, db)

	rollback := errors.New("rollback stale delete test")
	err := db.Transaction(func(tx *gorm.DB) error {
		repo := NewAlumniRepository(tx)
		profile := seedLifecycleAlumni(tx, "并发删除测试",
			&model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2011"},
			&model.AlumniEnrollment{DataDomainID: academic.ID, TrainingLevel: common.TrainingLevelDoctor, Grade: "2018"},
		)
		var items []model.AlumniEnrollment
		if err := tx.Where("alumni_id = ?", profile.ID).Order("id ASC").Find(&items).Error; err != nil {
			return err
		}
		// 模拟另一名管理员已经保存过该段：数据库版本领先于前端提交的版本。
		if err := tx.Model(&model.AlumniEnrollment{}).Where("id = ?", items[1].ID).
			Update("version", items[1].Version+1).Error; err != nil {
			return err
		}
		_, err := repo.Save(context.Background(), profile.ID, do.AlumniSaveInput{
			Version:  1,
			Personal: do.AlumniPersonalInput{Name: profile.Name},
			Enrollments: []do.AlumniEnrollmentInput{
				{ID: items[1].ID, Version: items[1].Version, Deleted: true},
			},
		}, 7, visibility.All())
		if !errors.Is(err, common.ErrVersionConflict) {
			t.Errorf("stale delete error = %v, want ErrVersionConflict", err)
		}
		var reloaded model.AlumniEnrollment
		if err := tx.First(&reloaded, items[1].ID).Error; err != nil {
			return err
		}
		if reloaded.Status != common.AlumniStatusActive {
			t.Errorf("enrollment deleted despite version conflict")
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction error = %v, want rollback sentinel", err)
	}
}

func TestAlumniRepositoryCorrectsCategoryKeepingEnrollmentAndFiles(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, academic := lifecycleDomains(t, db)

	rollback := errors.New("rollback category correction test")
	err := db.Transaction(func(tx *gorm.DB) error {
		repo := NewAlumniRepository(tx)
		profile := seedLifecycleAlumni(tx, "培养类别更正测试",
			&model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2013"},
		)
		var enrollment model.AlumniEnrollment
		if err := tx.Where("alumni_id = ?", profile.ID).First(&enrollment).Error; err != nil {
			return err
		}
		file := &model.AlumniFile{
			EnrollmentID: &enrollment.ID, FileType: common.FileTypeDegreeArchive, ObjectKey: "lifecycle/corrected.pdf",
			OriginalName: "学位.pdf", FileSize: 64, MimeType: "application/pdf", Status: common.FileStatusActive,
		}
		if err := tx.Create(file).Error; err != nil {
			return err
		}

		result, err := repo.Save(context.Background(), profile.ID, do.AlumniSaveInput{
			Version:  1,
			Personal: do.AlumniPersonalInput{Name: profile.Name},
			Enrollments: []do.AlumniEnrollmentInput{{
				ID: enrollment.ID, Version: enrollment.Version, DataDomainID: academic.ID,
				TrainingLevel: common.TrainingLevelMaster, Grade: "2013级",
			}},
		}, 7, visibility.All())
		if err != nil {
			return err
		}
		if !result.Visible || len(result.Record.Enrollments) != 1 {
			t.Fatalf("unexpected correction result: %+v", result)
		}
		corrected := result.Record.Enrollments[0]
		if corrected.ID != enrollment.ID || corrected.DataDomainID != academic.ID {
			t.Fatalf("correction must keep the same enrollment id, got %+v", corrected)
		}
		if corrected.Version != enrollment.Version+1 {
			t.Fatalf("corrected version = %d, want %d", corrected.Version, enrollment.Version+1)
		}
		var reloadedFile model.AlumniFile
		if err := tx.First(&reloadedFile, file.ID).Error; err != nil {
			return err
		}
		if reloadedFile.Status != common.FileStatusActive || reloadedFile.EnrollmentID == nil || *reloadedFile.EnrollmentID != enrollment.ID {
			t.Fatalf("attachment association lost after category correction: %+v", reloadedFile)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction error = %v, want rollback sentinel", err)
	}
}

func TestAlumniRepositoryHidesAlumniWhenOperatorLosesLastEnrollment(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, academic := lifecycleDomains(t, db)

	rollback := errors.New("rollback hidden after save test")
	err := db.Transaction(func(tx *gorm.DB) error {
		repo := NewAlumniRepository(tx)
		profile := seedLifecycleAlumni(tx, "删除后不可见测试",
			&model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2015"},
			&model.AlumniEnrollment{DataDomainID: academic.ID, TrainingLevel: common.TrainingLevelUnverified, Grade: "2019"},
		)
		var items []model.AlumniEnrollment
		if err := tx.Where("alumni_id = ?", profile.ID).Order("id ASC").Find(&items).Error; err != nil {
			return err
		}
		result, err := repo.Save(context.Background(), profile.ID, do.AlumniSaveInput{
			Version:  1,
			Personal: do.AlumniPersonalInput{Name: profile.Name},
			Enrollments: []do.AlumniEnrollmentInput{
				{ID: items[0].ID, Version: items[0].Version, Deleted: true},
			},
		}, 7, visibility.Of([]uint64{mpa.ID}))
		if err != nil {
			return err
		}
		if result.Visible || result.Record == nil || len(result.Record.Enrollments) != 0 {
			t.Fatalf("expected successful save without accessible enrollments, got %+v", result)
		}
		if result.Record.Profile == nil || result.Record.Profile.ID != profile.ID {
			t.Fatalf("profile snapshot missing from hidden save result")
		}
		if _, err := repo.GetDetail(context.Background(), profile.ID, visibility.Of([]uint64{mpa.ID})); !errors.Is(err, common.ErrAlumniNotFound) {
			t.Errorf("hidden alumni detail error = %v, want ErrAlumniNotFound", err)
		}
		// 隐藏学籍仍然存在，删除可见段不会触发“最后一段”限制。
		var hidden model.AlumniEnrollment
		if err := tx.First(&hidden, items[1].ID).Error; err != nil {
			return err
		}
		if hidden.Status != common.AlumniStatusActive {
			t.Errorf("hidden enrollment should stay active: %+v", hidden)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction error = %v, want rollback sentinel", err)
	}
}

func TestAlumniRepositoryOrdersEnrollmentsAcrossReadPaths(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, academic := lifecycleDomains(t, db)
	undergraduate := model.DataDomain{}
	if err := db.Where("code = ?", common.DataDomainUndergraduate).First(&undergraduate).Error; err != nil {
		t.Fatalf("find undergraduate data domain: %v", err)
	}

	rollback := errors.New("rollback ordering test")
	err := db.Transaction(func(tx *gorm.DB) error {
		repo := NewAlumniRepository(tx)
		profile := seedLifecycleAlumni(tx, "学籍排序测试",
			&model.AlumniEnrollment{DataDomainID: academic.ID, TrainingLevel: common.TrainingLevelDoctor, Grade: "2022"},
			&model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2018"},
			&model.AlumniEnrollment{DataDomainID: undergraduate.ID, TrainingLevel: common.TrainingLevelUndergraduate, Grade: "2014"},
			&model.AlumniEnrollment{DataDomainID: academic.ID, TrainingLevel: common.TrainingLevelUnverified, Grade: "未知"},
			&model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: ""},
		)
		record, err := repo.GetDetail(context.Background(), profile.ID, visibility.All())
		if err != nil {
			return err
		}
		wantGrades := []string{"2014", "2018", "", "2022", "未知"}
		for index, enrollment := range record.Enrollments {
			if enrollment.Grade != wantGrades[index] {
				t.Fatalf("detail order = %v, want %v", gradesOf(record.Enrollments), wantGrades)
			}
		}
		rows, err := repo.ListAll(context.Background(), do.AlumniListQuery{}, visibility.All())
		if err != nil {
			return err
		}
		var exported []string
		for _, row := range rows {
			if row.Profile != nil && row.Profile.ID == profile.ID && row.Enrollment != nil {
				exported = append(exported, row.Enrollment.Grade)
			}
		}
		if len(exported) != len(wantGrades) {
			t.Fatalf("export rows = %v, want %v", exported, wantGrades)
		}
		for index := range wantGrades {
			if exported[index] != wantGrades[index] {
				t.Fatalf("export order = %v, want %v", exported, wantGrades)
			}
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction error = %v, want rollback sentinel", err)
	}
}

func gradesOf(enrollments []*model.AlumniEnrollment) []string {
	grades := make([]string, 0, len(enrollments))
	for _, enrollment := range enrollments {
		grades = append(grades, enrollment.Grade)
	}
	return grades
}

var _ = time.Now

func TestDeleteProfileCleansAttachmentsAndProtectsHiddenDomains(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, academic := lifecycleDomains(t, db)
	tx := db.Begin()
	t.Cleanup(func() { tx.Rollback() })
	ctx := context.Background()
	current := &model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2016"}
	past := &model.AlumniEnrollment{DataDomainID: academic.ID, TrainingLevel: common.TrainingLevelDoctor, Grade: "2020"}
	profile := seedLifecycleAlumni(tx, "整人删除附件回归", current, past)
	repo := NewAlumniRepository(tx)
	fileRepo := NewAlumniFileRepository(tx)
	var keys []string
	for _, segment := range []*model.AlumniEnrollment{current, past} {
		for _, status := range []string{common.FileStatusActive, common.FileStatusPending, common.FileStatusDraft} {
			key := fmt.Sprintf("whole-delete/%d/%s", segment.ID, status)
			_, err := fileRepo.Create(ctx, &model.AlumniFile{EnrollmentID: &segment.ID, Status: status, ObjectKey: key})
			if err != nil {
				t.Fatal(err)
			}
			keys = append(keys, key)
		}
	}
	// 完全不可见的多段档案与不存在的档案返回相同的业务错误。
	if removed, err := repo.Delete(ctx, profile.ID, 1, visibility.Of([]uint64{mpa.ID + academic.ID + 1})); !errors.Is(err, common.ErrAlumniNotFound) || len(removed) != 0 {
		t.Fatalf("hidden delete = %v, %v", removed, err)
	}
	if err := tx.Delete(past).Error; err != nil {
		t.Fatal(err)
	}
	if removed, err := repo.Delete(ctx, profile.ID, 1, visibility.Of([]uint64{mpa.ID})); !errors.Is(err, common.ErrAlumniHiddenEnrollment) || len(removed) != 0 {
		t.Fatalf("hidden archived attachments affected: %v, %v", removed, err)
	}
	removed, err := repo.Delete(ctx, profile.ID, 1, visibility.Of([]uint64{mpa.ID, academic.ID}))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(keys)
	slices.Sort(removed)
	if !slices.Equal(removed, keys) {
		t.Fatalf("cleanup keys = %v, want %v", removed, keys)
	}
	var deleted int64
	if err := tx.Unscoped().Model(&model.AlumniFile{}).Where("enrollment_id IN ? AND status = ? AND deleted_at IS NOT NULL", []uint64{current.ID, past.ID}, common.FileStatusDeleted).Count(&deleted).Error; err != nil || deleted != int64(len(keys)) {
		t.Fatalf("deleted file count = %d, err = %v", deleted, err)
	}
	if _, err := fileRepo.Create(ctx, &model.AlumniFile{EnrollmentID: &current.ID, Status: common.FileStatusPending}); !errors.Is(err, common.ErrEnrollmentNotFound) {
		t.Fatalf("late upload after profile deletion: %v", err)
	}
}

func TestVerifiedContactChangesRejectStaleProfileSave(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, _ := lifecycleDomains(t, db)
	tx := db.Begin()
	t.Cleanup(func() { tx.Rollback() })
	ctx := context.Background()
	repo := NewAlumniRepository(tx)
	profile := seedLifecycleAlumni(tx, "本人联系方式回归", &model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: "2019"})
	for _, change := range []func() error{
		func() error { return repo.UpdateMobile(ctx, profile.ID, "13901230001") },
		func() error { return repo.UpdateEmail(ctx, profile.ID, "alumni@example.org") },
	} {
		before, err := repo.GetPersonalProfile(ctx, profile.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Save(ctx, profile.ID, do.AlumniSaveInput{Version: before.Version, Personal: do.AlumniPersonalInput{Name: "过期修改"}}, 1, visibility.All()); !errors.Is(err, common.ErrVersionConflict) {
			t.Fatalf("stale save = %v", err)
		}
	}
}

func TestImportDedupAtTwentyThousandRows(t *testing.T) {
	db := openLifecycleTestDB(t)
	mpa, _ := lifecycleDomains(t, db)
	tx := db.Begin()
	t.Cleanup(func() { tx.Rollback() })
	keys := make([]do.AlumniDedupKey, 20000)
	for i := range keys {
		keys[i] = do.AlumniDedupKey{Name: fmt.Sprintf("去重回归-%d", i), DataDomainID: mpa.ID, Grade: "2019"}
	}
	for _, key := range []do.AlumniDedupKey{keys[0], keys[len(keys)-1]} {
		seedLifecycleAlumni(tx, key.Name, &model.AlumniEnrollment{DataDomainID: mpa.ID, TrainingLevel: common.TrainingLevelMaster, Grade: key.Grade})
	}
	found, err := NewAlumniRepository(tx).FindExistingByDedupKey(context.Background(), keys)
	if err != nil || len(found) != 2 || !found[keys[0].Key()] || !found[keys[len(keys)-1].Key()] {
		t.Fatalf("dedup result = %v, err = %v", found, err)
	}
}
