package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// B9：子账号的权限写操作 400 并指向主账号；配额负数 400。
func TestArkAssetAdminUpdateUserPermissionSubAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupArkSelfTestDB(t)

	parent := &model.User{Username: "perm-parent", AffCode: "perm-aff-p"}
	if err := db.Create(parent).Error; err != nil {
		t.Fatalf("parent: %v", err)
	}
	sub := &model.User{Username: "perm-sub", ParentUserId: parent.Id, AffCode: "perm-aff-s"}
	if err := db.Create(sub).Error; err != nil {
		t.Fatalf("sub: %v", err)
	}
	plain := &model.User{Username: "perm-plain", AffCode: "perm-aff-x"}
	if err := db.Create(plain).Error; err != nil {
		t.Fatalf("plain: %v", err)
	}

	call := func(userId string, body string) (int, map[string]any) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("id", 1)
		c.Params = gin.Params{{Key: "id", Value: userId}}
		c.Request = httptest.NewRequest(http.MethodPut, "/api/ark-asset/admin/users/"+userId+"/permission",
			bytes.NewReader([]byte(body)))
		c.Request.Header.Set("Content-Type", "application/json")
		ArkAssetAdminUpdateUserPermission(c)
		var out map[string]any
		_ = common.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	// 子账号 → 拒绝（arkFail 信封统一 200+success:false，HTTP 语义由 success 表达），
	// 消息指向主账号 id。
	_, out := call(strconv.Itoa(sub.Id), `{"granted":true,"remark":"r"}`)
	if ok, _ := out["success"].(bool); ok {
		t.Fatalf("sub write must be rejected: %v", out)
	}
	msg, _ := out["message"].(string)
	if !strings.Contains(msg, "子账号跟随主账号") || !strings.Contains(msg, "#"+strconv.Itoa(parent.Id)) {
		t.Fatalf("sub message: %q", msg)
	}

	// 配额负数 → 拒绝。
	_, out = call(strconv.Itoa(plain.Id), `{"granted":true,"max_assets":-1,"remark":"r"}`)
	if ok, _ := out["success"].(bool); ok {
		t.Fatalf("negative quota must be rejected: %v", out)
	}

	// 普通用户正常保存。
	code, out := call(strconv.Itoa(plain.Id), `{"granted":true,"max_assets":50,"remark":"r"}`)
	if code != http.StatusOK {
		t.Fatalf("plain write: code=%d", code)
	}
	if ok, _ := out["success"].(bool); !ok {
		t.Fatalf("plain write failed: %v", out)
	}
	// 覆盖行落库。
	var cnt int64
	db.Model(&model.ArkAssetUserOverride{}).Where("user_id = ?", plain.Id).Count(&cnt)
	if cnt != 1 {
		t.Fatalf("override row not persisted, cnt=%d", cnt)
	}
}
