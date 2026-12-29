package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupUserSessionVersionDB(t *testing.T) {
	t.Helper()
	dsn := "file:userversion-" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&User{}))

	prevDB := DB
	prevRedis := common.RedisEnabled
	DB = db
	common.RedisEnabled = false
	t.Cleanup(func() {
		DB = prevDB
		common.RedisEnabled = prevRedis
	})
}

func createSessionVersionUser(t *testing.T, suffix string) *User {
	t.Helper()
	user := &User{
		Username: "sv-" + suffix,
		Password: "oldpass123",
		Email:    "sv-" + suffix + "@example.com",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "aff-" + suffix,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func TestIncrementUserSessionVersionIsAtomicIncrement(t *testing.T) {
	setupUserSessionVersionDB(t)
	user := createSessionVersionUser(t, "increment")

	require.NoError(t, IncrementUserSessionVersion(user.Id))
	require.NoError(t, IncrementUserSessionVersion(user.Id))

	reloaded, err := GetUserById(user.Id, false)
	require.NoError(t, err)
	require.Equal(t, 2, reloaded.SessionVersion)
}

func TestPasswordUpdatesBumpSessionVersion(t *testing.T) {
	t.Run("Update(true)", func(t *testing.T) {
		setupUserSessionVersionDB(t)
		user := createSessionVersionUser(t, "update-password")
		loaded, err := GetUserById(user.Id, true)
		require.NoError(t, err)
		loaded.Password = "newpass1234"
		require.NoError(t, loaded.Update(true))

		reloaded, err := GetUserById(user.Id, true)
		require.NoError(t, err)
		require.Equal(t, 1, reloaded.SessionVersion)
		require.True(t, common.ValidatePasswordAndHash("newpass1234", reloaded.Password))
	})

	t.Run("Update(false) 不递增", func(t *testing.T) {
		setupUserSessionVersionDB(t)
		user := createSessionVersionUser(t, "update-profile")
		loaded, err := GetUserById(user.Id, true)
		require.NoError(t, err)
		loaded.DisplayName = "New Name"
		require.NoError(t, loaded.Update(false))

		reloaded, err := GetUserById(user.Id, false)
		require.NoError(t, err)
		require.Zero(t, reloaded.SessionVersion)
		require.Equal(t, "New Name", reloaded.DisplayName)
	})

	t.Run("Edit(true)", func(t *testing.T) {
		setupUserSessionVersionDB(t)
		user := createSessionVersionUser(t, "edit-password")
		loaded, err := GetUserById(user.Id, true)
		require.NoError(t, err)
		loaded.Password = "newpass1234"
		require.NoError(t, loaded.Edit(true))

		reloaded, err := GetUserById(user.Id, true)
		require.NoError(t, err)
		require.Equal(t, 1, reloaded.SessionVersion)
		require.True(t, common.ValidatePasswordAndHash("newpass1234", reloaded.Password))
	})

	t.Run("ResetUserPasswordByEmail", func(t *testing.T) {
		setupUserSessionVersionDB(t)
		user := createSessionVersionUser(t, "reset-email")
		require.NoError(t, ResetUserPasswordByEmail(user.Email, "resetpass123"))

		reloaded, err := GetUserById(user.Id, true)
		require.NoError(t, err)
		require.Equal(t, 1, reloaded.SessionVersion)
		require.True(t, common.ValidatePasswordAndHash("resetpass123", reloaded.Password))
	})
}

func TestSubAccountPasswordResetAndDisableBumpSessionVersion(t *testing.T) {
	setupUserSessionVersionDB(t)
	user := createSessionVersionUser(t, "subaccount")
	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Update("parent_user_id", 1).Error)

	require.NoError(t, ResetSubAccountPassword(user.Id, "newpass1234"))
	reloaded, err := GetUserById(user.Id, true)
	require.NoError(t, err)
	require.Equal(t, 1, reloaded.SessionVersion)
	require.True(t, common.ValidatePasswordAndHash("newpass1234", reloaded.Password))

	require.NoError(t, SetSubAccountStatus(user.Id, common.UserStatusDisabled))
	reloaded, err = GetUserById(user.Id, false)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusDisabled, reloaded.Status)
	require.Equal(t, 2, reloaded.SessionVersion)

	require.NoError(t, SetSubAccountStatus(user.Id, common.UserStatusEnabled))
	reloaded, err = GetUserById(user.Id, false)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusEnabled, reloaded.Status)
	require.Equal(t, 2, reloaded.SessionVersion, "重新启用不应再次递增版本")
}
