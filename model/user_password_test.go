package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestUserHasPassword(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&User{}); err != nil {
		t.Fatalf("migrate user: %v", err)
	}
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	withPassword := &User{
		Username: "local-password",
		Password: "hashed-local-password",
		AffCode:  "aff-local-password",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
	}
	withoutPassword := &User{
		Username: "oauth-only",
		AffCode:  "aff-oauth-only",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
	}
	for _, user := range []*User{withPassword, withoutPassword} {
		if err := db.Create(user).Error; err != nil {
			t.Fatalf("create user %q: %v", user.Username, err)
		}
	}

	tests := []struct {
		name string
		id   int
		want bool
	}{
		{name: "password set", id: withPassword.Id, want: true},
		{name: "oauth only", id: withoutPassword.Id, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := UserHasPassword(tc.id)
			if err != nil {
				t.Fatalf("UserHasPassword(%d): %v", tc.id, err)
			}
			if got != tc.want {
				t.Fatalf("UserHasPassword(%d) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}

	if _, err := UserHasPassword(0); err == nil {
		t.Fatal("UserHasPassword(0) should fail")
	}
	if _, err := UserHasPassword(999999); err == nil {
		t.Fatal("UserHasPassword(nonexistent) should fail")
	}
}
