package arkassetlib

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// setupTestDB 把 model.DB 换成 sqlite 内存库并迁移素材库与用户相关表。
func setupTestDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	// t.Name() 防共享缓存串库：cache=shared 下同名词库跨测试是同一份。
	db, err := gorm.Open(sqlite.Open("file:"+name+"-"+strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.User{},
		&model.ArkAssetGroup{},
		&model.ArkAsset{},
		&model.ArkLivenessSession{},
		&model.ArkAssetUserOverride{},
		&model.ArkAssetAuditLog{},
		&model.UserAccessKey{},
	); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	prev := model.DB
	model.DB = db
	prevRedis := common.RedisEnabled
	common.RedisEnabled = false // 否则 GetUserCache 会摸到 nil 的 RDB（库内默认 true）
	t.Cleanup(func() { model.DB = prev; common.RedisEnabled = prevRedis })
	return db
}

// withSettings 临时改素材库全局设置。
func withSettings(t *testing.T, mutate func(s *system_setting.ArkAssetLibrarySettings)) {
	t.Helper()
	settings := system_setting.GetArkAssetLibrarySettings()
	snapshot := *settings
	mutate(settings)
	t.Cleanup(func() { *settings = snapshot })
}

func createUser(t *testing.T, db *gorm.DB, u *model.User) {
	t.Helper()
	if u.Username == "" {
		t.Fatal("username required")
	}
	if u.Password == "" {
		u.Password = "x"
	}
	if u.Status == 0 {
		u.Status = common.UserStatusEnabled
	}
	if u.AffCode == "" {
		u.AffCode = "aff-" + u.Username
	}
	if err := db.Create(u).Error; err != nil {
		t.Fatalf("create user %s: %v", u.Username, err)
	}
}

// §15-2a：资格判定表驱动。
func TestEligibilityTable(t *testing.T) {
	db := setupTestDB(t, "arkelig")
	withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
		s.Enabled = true
		s.RequireCertification = true
	})

	mk := func(name string, mutate func(u *model.User)) int {
		u := &model.User{Username: name}
		if mutate != nil {
			mutate(u)
		}
		createUser(t, db, u)
		return u.Id
	}
	plain := mk("plain", nil)
	kycUser := mk("kycuser", func(u *model.User) { u.KycStatus = model.KYCStatusApproved })
	entUser := mk("entuser", func(u *model.User) { u.EnterpriseStatus = model.EnterpriseStatusApproved })
	adminUser := mk("adminuser", func(u *model.User) { u.Role = common.RoleAdminUser })

	grantUser := mk("grantuser", nil)
	db.Create(&model.ArkAssetUserOverride{UserId: grantUser, Granted: true, Remark: "r"})

	expiredGrant := mk("expiredgrant", nil)
	db.Create(&model.ArkAssetUserOverride{UserId: expiredGrant, Granted: true, GrantExpiresAt: common.GetTimestamp() - 100, Remark: "r"})

	frozenKyc := mk("frozenkyc", func(u *model.User) { u.KycStatus = model.KYCStatusApproved })
	db.Create(&model.ArkAssetUserOverride{UserId: frozenKyc, Frozen: true, Remark: "r"})

	parent := mk("parent", func(u *model.User) { u.KycStatus = model.KYCStatusApproved })
	sub := mk("subuser", func(u *model.User) { u.ParentUserId = parent })

	cases := []struct {
		name         string
		userId       int
		wantEligible bool
		wantSource   string
		wantFrozen   bool
		wantReadOnly bool
	}{
		{"未认证普通用户", plain, false, "none", false, false},
		{"KYC 通过", kycUser, true, "kyc", false, false},
		{"企业认证通过", entUser, true, "enterprise", false, false},
		{"管理员", adminUser, true, "admin_role", false, false},
		{"管理员授予", grantUser, true, "admin_grant", false, false},
		{"授予已过期", expiredGrant, false, "none", false, false},
		{"冻结的认证用户", frozenKyc, true, "kyc", true, false},
		{"子账号归主账号资格且只读", sub, true, "kyc", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Eligibility(tc.userId)
			if res.Eligible != tc.wantEligible {
				t.Errorf("eligible = %v, want %v (source %s)", res.Eligible, tc.wantEligible, res.Source)
			}
			if res.Eligible && res.Source != tc.wantSource {
				t.Errorf("source = %s, want %s", res.Source, tc.wantSource)
			}
			if res.Frozen != tc.wantFrozen {
				t.Errorf("frozen = %v, want %v", res.Frozen, tc.wantFrozen)
			}
			if res.ReadOnly != tc.wantReadOnly {
				t.Errorf("readOnly = %v, want %v", res.ReadOnly, tc.wantReadOnly)
			}
		})
	}

	t.Run("子账号OwnerId是主账号", func(t *testing.T) {
		res := Eligibility(sub)
		if res.OwnerId != parent {
			t.Fatalf("owner = %d, want %d", res.OwnerId, parent)
		}
	})

	t.Run("RequireCertification=false 全员开放", func(t *testing.T) {
		withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
			s.RequireCertification = false
		})
		res := Eligibility(plain)
		if !res.Eligible || res.Source != "open" {
			t.Fatalf("open: eligible=%v source=%s", res.Eligible, res.Source)
		}
	})

	t.Run("Enabled=false 一律无资格", func(t *testing.T) {
		withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
			s.Enabled = false
		})
		res := Eligibility(kycUser)
		if res.Eligible || res.Enabled {
			t.Fatalf("disabled: eligible=%v", res.Eligible)
		}
	})
}

// §15-2b：配额回落（override > group > default，逐项独立）。
func TestQuotaFallback(t *testing.T) {
	db := setupTestDB(t, "arkquota")
	withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
		s.Enabled = true
		s.DefaultQuota = system_setting.ArkAssetQuota{MaxGroups: 20, MaxAssets: 200, CreatePerMinute: 10, LivenessPerDay: 5}
		s.GroupQuotas = map[string]system_setting.ArkAssetQuota{
			"vip": {MaxGroups: 50, MaxAssets: 500},
		}
	})

	user := &model.User{Username: "quotauser", Group: "vip"}
	createUser(t, db, user)

	// 无 override：vip 分组覆盖 MaxGroups/MaxAssets，其余落默认。
	q := ResolveQuota(user.Id, "vip")
	if q.MaxGroups != 50 || q.MaxAssets != 500 {
		t.Fatalf("group override failed: %+v", q)
	}
	if q.CreatePerMinute != 10 || q.LivenessPerDay != 5 {
		t.Fatalf("default fallback failed: %+v", q)
	}

	// override 逐项生效：只覆盖 MaxAssets 与 LivenessPerDay（0 也要能压下去——指针字段）。
	maxAssets := 5
	liveness := 1
	db.Create(&model.ArkAssetUserOverride{UserId: user.Id, MaxAssets: &maxAssets, LivenessPerDay: &liveness, Remark: "r"})
	q = ResolveQuota(user.Id, "vip")
	if q.MaxAssets != 5 {
		t.Fatalf("user override max_assets = %d, want 5", q.MaxAssets)
	}
	if q.MaxGroups != 50 {
		t.Fatalf("group override lost after user override: %+v", q)
	}
	if q.LivenessPerDay != 1 || q.CreatePerMinute != 10 {
		t.Fatalf("mixed fallback wrong: %+v", q)
	}

	// 无分组配置的用户：全默认。
	q = ResolveQuota(user.Id, "nosuchgroup")
	if q.MaxGroups != 20 || q.MaxAssets != 5 {
		// MaxAssets 仍被 user override 压住——override 与分组无关。
		t.Fatalf("no-group fallback wrong: %+v", q)
	}
}
