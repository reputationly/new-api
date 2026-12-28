package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupPlaygroundAdminOptionsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		_ = sqlDB.Close()
	})
	return db
}

// 「分类显示」区块靠 GET /api/playground_admin/options 回填开关状态。这个键漏在白名单
// 外时页面不会报错，只会静静回落到前端的 DEFAULT_ADMIN_CONFIG（图像/视频/语音/音乐
// 一律关），下一次保存再把库里的真实配置覆盖成默认值——所以必须钉住它被返回。
func TestGetPlaygroundAdminOptionsIncludesSidebarModules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupPlaygroundAdminOptionsTestDB(t)

	const localStale = `{"chat":{"enabled":true,"image":false}}`
	const dbLatest = `{"chat":{"enabled":true,"image":true}}`
	require.NoError(t, db.Create(&model.Option{Key: "SidebarModulesAdmin", Value: dbLatest}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "SMTPToken", Value: "db-secret"}).Error)
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	prevSidebar, hadSidebar := common.OptionMap["SidebarModulesAdmin"]
	prevSMTP, hadSMTP := common.OptionMap["SMTPToken"]
	common.OptionMap["SidebarModulesAdmin"] = localStale
	common.OptionMap["SMTPToken"] = "local-secret"
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		if hadSidebar {
			common.OptionMap["SidebarModulesAdmin"] = prevSidebar
		} else {
			delete(common.OptionMap, "SidebarModulesAdmin")
		}
		if hadSMTP {
			common.OptionMap["SMTPToken"] = prevSMTP
		} else {
			delete(common.OptionMap, "SMTPToken")
		}
		common.OptionMapRWMutex.Unlock()
	})

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/playground_admin/options", nil)
	GetPlaygroundAdminOptions(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "SidebarModulesAdmin") {
		t.Fatalf("响应里没有 SidebarModulesAdmin，「分类显示」的开关会回落到默认值：%s", body)
	}
	if !strings.Contains(body, `\"image\":true`) {
		t.Errorf("GET 应返回数据库最新值而不是本副本旧 OptionMap：%s", body)
	}
	if strings.Contains(body, "SMTPToken") || strings.Contains(body, "db-secret") {
		t.Errorf("GET 不应返回白名单之外的键或凭据：%s", body)
	}
}

// 保存走的是同一组 RootAuth 接口，键不在白名单里会被 403 挡掉。
// 这里故意送一个非字符串的 value：它先过白名单、再撞上「配置值必须是字符串」的 400，
// 于是不碰 DB 也能区分「白名单放行(400)」与「白名单拒绝(403)」。
func TestUpdatePlaygroundAdminOptionAllowsSidebarModules(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		key  string
		want int
	}{
		{key: "SidebarModulesAdmin", want: http.StatusBadRequest},
		{key: "PlaygroundTabConfig", want: http.StatusBadRequest},
		{key: "SMTPToken", want: http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(
				http.MethodPut,
				"/api/playground_admin/option",
				strings.NewReader(`{"key":"`+tc.key+`","value":123}`),
			)
			c.Request.Header.Set("Content-Type", "application/json")
			UpdatePlaygroundAdminOption(c)

			if w.Code != tc.want {
				t.Errorf("key=%s status = %d, want %d（body=%s）", tc.key, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// 保存「音乐模型配置」时的防呆要真的挂在**这条**写入路径上:声明成 YuE2 却挂了「音乐
// 重绘」的配置必须存不进去,而且报错得点名是哪一行配错了 —— 前端只展示 message,
// 一句通用错误等于让运营自己猜。
//
// 这里只测拒绝路径:它不碰 DB(model.UpdateOption 压根不会被调用),所以不需要起库。
func TestUpdatePlaygroundAdminOptionRejectsYue2Repaint(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := `{"models":{"music2":{"engine":"yue2","tabs":{"t2m":{},"repaint":{}}}}}`
	payload, err := common.Marshal(map[string]any{
		"key":   "MusicModelConfig",
		"value": cfg,
	})
	if err != nil {
		t.Fatalf("构造请求体失败：%v", err)
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/playground_admin/option", strings.NewReader(string(payload)))
	c.Request.Header.Set("Content-Type", "application/json")
	UpdatePlaygroundAdminOption(c)

	// 200 + success:false:前端这条保存路径读的是 res.data.message,4xx 会被拦截器
	// 换成一句通用错误。
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200（body=%s）", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"success":false`) {
		t.Fatalf("应当保存失败：%s", body)
	}
	for _, want := range []string{"music2", "YuE2", "音乐重绘"} {
		if !strings.Contains(body, want) {
			t.Errorf("报错缺 %q：%s", want, body)
		}
	}
}
