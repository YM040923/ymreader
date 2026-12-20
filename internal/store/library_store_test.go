package store

import (
	"testing"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/model"
)

func TestGetLibraryWorkCountsFallsBackToDistinctRootsBeforeLogicalWorksPersist(t *testing.T) {
	setupTestDB(t)
	if err := RunMigrations(); err != nil {
		t.Fatal(err)
	}
	lib := &model.Library{
		ID: "work-count-fallback", Name: "Work count fallback", Type: "comic",
		RootPath: "/test/work-count-fallback", Enabled: true,
	}
	if err := CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, row := range []struct {
		id, path string
	}{
		{"fallback-a-1", "作品A/第001话.cbz"},
		{"fallback-a-2", "作品A/第002话.cbz"},
		{"fallback-b", "作品B.zip"},
	} {
		if _, err := DB().Exec(`
			INSERT INTO "Comic" (
				"id", "filename", "title", "type", "contentType", "libraryId",
				"relativePath", "addedAt", "updatedAt"
			) VALUES (?, ?, ?, 'comic', 'comic', ?, ?, ?, ?)
		`, row.id, row.path, row.path, lib.ID, row.path, now, now); err != nil {
			t.Fatal(err)
		}
	}
	workCount, unitCount, fileCount, err := GetLibraryWorkCounts(lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	if workCount != 2 || unitCount != 3 || fileCount != 3 {
		t.Fatalf("counts=(%d,%d,%d), want (2,3,3)", workCount, unitCount, fileCount)
	}
}

func TestLibraryOrderIsAtomic(t *testing.T) {
	setupTestDB(t)
	if err := RunMigrations(); err != nil {
		t.Fatal(err)
	}
	local := &model.Library{Name: "Local", RootPath: "/local", Enabled: true, Type: "comic", ScanEnabled: true}
	if err := CreateLibrary(local); err != nil {
		t.Fatal(err)
	}
	remote, err := CreateDrive115Library("1", "123", "Folder", "Cloud")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := ReorderLibraries([]string{local.ID, remote, "default"}); !ok || err != nil {
		t.Fatalf("order: %v, %v", ok, err)
	}
	for _, ids := range [][]string{{local.ID, remote}, {remote, remote, "default"}, {remote, "missing", local.ID}} {
		if ok, err := ReorderLibraries(ids); ok || err != nil {
			t.Fatalf("invalid list %v: %v, %v", ids, ok, err)
		}
	}
	libs, err := GetAllLibraries()
	if err != nil || len(libs) != 3 || libs[0].ID != local.ID || libs[1].ID != remote || libs[1].SortOrder != 1 || libs[2].ID != "default" || !libs[0].ScanEnabled || !IsDrive115Root(libs[1].RootPath) {
		t.Fatalf("partial change: %+v, %v", libs, err)
	}
}

func TestLibraryCRUD(t *testing.T) {
	setupTestDB(t)

	// Run migrations to create tables
	if err := RunMigrations(); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}

	// Test Create Library
	lib := &model.Library{
		Name:     "Test Library",
		Type:     "comic",
		RootPath: "/test/path",
		Enabled:  true,
	}

	err := CreateLibrary(lib)
	if err != nil {
		t.Fatalf("Failed to create library: %v", err)
	}

	if lib.ID == "" {
		t.Fatal("Library ID should not be empty after creation")
	}

	// Test Get Library by ID
	fetched, err := GetLibraryByID(lib.ID)
	if err != nil {
		t.Fatalf("Failed to get library: %v", err)
	}
	if fetched == nil {
		t.Fatal("Library should exist")
	}
	if fetched.Name != "Test Library" {
		t.Errorf("Expected name 'Test Library', got '%s'", fetched.Name)
	}

	// Test Update Library
	fetched.Name = "Updated Library"
	err = UpdateLibrary(fetched)
	if err != nil {
		t.Fatalf("Failed to update library: %v", err)
	}

	updated, err := GetLibraryByID(lib.ID)
	if err != nil {
		t.Fatalf("Failed to get updated library: %v", err)
	}
	if updated.Name != "Updated Library" {
		t.Errorf("Expected name 'Updated Library', got '%s'", updated.Name)
	}

	// Test Get All Libraries
	libraries, err := GetAllLibraries()
	if err != nil {
		t.Fatalf("Failed to get all libraries: %v", err)
	}
	if len(libraries) == 0 {
		t.Fatal("Should have at least one library")
	}

	// Test Delete Library
	err = DeleteLibrary(lib.ID)
	if err != nil {
		t.Fatalf("Failed to delete library: %v", err)
	}

	deleted, err := GetLibraryByID(lib.ID)
	if err != nil {
		t.Fatalf("Failed to check deleted library: %v", err)
	}
	if deleted != nil {
		t.Fatal("Library should be deleted")
	}
}

func TestUserLibraryAccess(t *testing.T) {
	setupTestDB(t)

	// Run migrations to create tables
	if err := RunMigrations(); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}

	// First create a test user
	testUser := &model.User{
		ID:       "test-user-123",
		Username: "testuser",
		Password: "hashedpassword",
		Role:     "user",
	}

	err := CreateUser(testUser)
	if err != nil {
		t.Fatalf("Failed to create test user: %v", err)
	}

	// Create a test library
	lib := &model.Library{
		Name:     "Access Test Library",
		Type:     "comic",
		RootPath: "/test/access",
		Enabled:  true,
	}

	err = CreateLibrary(lib)
	if err != nil {
		t.Fatalf("Failed to create library: %v", err)
	}
	defer DeleteLibrary(lib.ID)

	// Test Set User Library Access
	err = SetUserLibraryAccess(testUser.ID, []LibraryAccessReq{{LibraryID: lib.ID, CanView: true}})
	if err != nil {
		t.Fatalf("Failed to set user library access: %v", err)
	}

	// Test Get User Library Access
	accesses, err := GetUserLibraryAccess(testUser.ID)
	if err != nil {
		t.Fatalf("Failed to get user library access: %v", err)
	}

	if len(accesses) != 1 {
		t.Errorf("Expected 1 access record, got %d", len(accesses))
	}

	if accesses[0].LibraryID != lib.ID {
		t.Errorf("Expected library ID '%s', got '%s'", lib.ID, accesses[0].LibraryID)
	}

	// Test User Can View Library
	canView, err := UserCanViewLibrary(testUser.ID, lib.ID)
	if err != nil {
		t.Fatalf("Failed to check user can view library: %v", err)
	}
	if !canView {
		t.Error("User should be able to view the library")
	}

	// Test User Cannot View Other Library
	canViewOther, err := UserCanViewLibrary(testUser.ID, "non-existent-library")
	if err != nil {
		t.Fatalf("Failed to check user can view other library: %v", err)
	}
	if canViewOther {
		t.Error("User should not be able to view non-existent library")
	}
}

func TestAdminLibraryAccess(t *testing.T) {
	setupTestDB(t)

	// Run migrations to create tables
	if err := RunMigrations(); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}

	// Create admin user
	adminUser := &model.User{
		ID:       "admin-user-123",
		Username: "adminuser",
		Password: "hashedpassword",
		Role:     "admin",
	}

	err := CreateUser(adminUser)
	if err != nil {
		t.Fatalf("Failed to create admin user: %v", err)
	}

	// Create a test library
	lib := &model.Library{
		Name:     "Admin Test Library",
		Type:     "comic",
		RootPath: "/test/admin",
		Enabled:  true,
	}

	err = CreateLibrary(lib)
	if err != nil {
		t.Fatalf("Failed to create library: %v", err)
	}
	defer DeleteLibrary(lib.ID)

	// Admin should be able to view any library without explicit access
	canView, err := UserCanViewLibrary(adminUser.ID, lib.ID)
	if err != nil {
		t.Fatalf("Failed to check admin can view library: %v", err)
	}
	if !canView {
		t.Error("Admin should be able to view any library")
	}

	// Admin should get all enabled libraries
	libraryIDs, err := GetUserAccessibleLibraryIDs(adminUser.ID)
	if err != nil {
		t.Fatalf("Failed to get admin accessible libraries: %v", err)
	}

	found := false
	for _, id := range libraryIDs {
		if id == lib.ID {
			found = true
			break
		}
	}
	if !found {
		t.Error("Admin should have access to all enabled libraries")
	}
}
