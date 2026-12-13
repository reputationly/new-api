package arkassetlib

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// fakeArkServer 假方舟素材服务端：按 Action 分发，记录每次请求的 body（供断言
// 转发的 Filter.GroupIds / ProjectName）。
type fakeArkServer struct {
	t  *testing.T
	mu sync.Mutex
	// 上游世界：组与素材。
	groups map[string]map[string]any
	assets map[string]map[string]any
	seq    int
	// 请求记录。
	lastBodies   []map[string]any
	lastProject  []any
	failActions  map[string]int // action → 剩余失败次数（返回 NotFound）
	validateTokn string
	// livenessResult 非 nil 时 GetVisualValidateResult 原样返回（默认 Processing）。
	livenessResult map[string]any
	// dropGroupsFromList 里的组 id 只在 ListAssetGroups 结果里隐藏（GetAssetGroup 仍
	// 能查到）——模拟上游忽略 GroupIds 过滤或分页口径差异。
	dropGroupsFromList map[string]bool
	// ignoreGroupIdsFilter 模拟界云：ListAssetGroups 完全忽略 Filter.GroupIds 返回全量。
	ignoreGroupIdsFilter bool
	// listGroupsCap >0 时 ListAssetGroups 只返回前 N 个（分页口径差异）。
	listGroupsCap int
	// notFoundCode 非空时错误响应用它替代 "NotFound.Xxx"（界云是 ResourceNotFound）。
	notFoundCode string
	// injectErr 按 action 注入任意错误（key 存在即生效，覆盖正常处理）：
	// 用于模拟限流/5xx 等非 NotFound 临时错误。
	injectErr map[string]struct {
		code   string
		status int
		remain int
	}
}

func newFakeArk(t *testing.T) (*fakeArkServer, *httptest.Server) {
	f := &fakeArkServer{
		t:           t,
		groups:      map[string]map[string]any{},
		assets:      map[string]map[string]any{},
		failActions: map[string]int{},
	}
	srv := httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeArkServer) handle(w http.ResponseWriter, r *http.Request) {
	action := r.URL.Query().Get("Action")
	raw, _ := io.ReadAll(r.Body)
	in := map[string]any{}
	_ = common.Unmarshal(raw, &in)
	f.mu.Lock()
	f.lastBodies = append(f.lastBodies, in)
	f.mu.Unlock()

	writeResult := func(result any) {
		b, _ := common.Marshal(result)
		// Result 必须内嵌原始 JSON，而不是 base64——手写信封。
		env := []byte(`{"ResponseMetadata":{"RequestId":"req-1"},"Result":` + string(b) + `}`)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(env)
	}
	writeErr := func(status int, code, msg string) {
		if f.notFoundCode != "" && strings.HasPrefix(code, "NotFound") {
			code = f.notFoundCode
		}
		env := map[string]any{
			"ResponseMetadata": map[string]any{
				"RequestId": "req-1",
				"Error":     map[string]any{"Code": code, "Message": msg},
			},
		}
		writeJSON(w, status, env)
	}

	if n := f.failActions[action]; n > 0 {
		f.failActions[action]--
		writeErr(http.StatusNotFound, "NotFound.Asset", "not found")
		return
	}
	if inj, ok := f.injectErr[action]; ok && inj.remain > 0 {
		inj.remain--
		f.injectErr[action] = inj
		writeErr(inj.status, inj.code, "injected")
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	str := func(k string) string { s, _ := in[k].(string); return s }
	switch action {
	case "CreateAssetGroup":
		f.seq++
		id := "grp-" + str("Name") + "-" + strconv.Itoa(f.seq)
		g := map[string]any{"Id": id, "Name": str("Name"), "GroupType": str("GroupType"), "ProjectName": str("ProjectName")}
		f.groups[id] = g
		writeResult(map[string]any{"Id": id})
	case "ListAssetGroups":
		filter, _ := in["Filter"].(map[string]any)
		want := map[string]bool{}
		for _, id := range anySlice(filter["GroupIds"]) {
			want[id] = true
		}
		items := []any{}
		for id, g := range f.groups {
			if len(want) > 0 && !want[id] && !f.ignoreGroupIdsFilter {
				continue
			}
			if f.dropGroupsFromList[id] {
				continue
			}
			items = append(items, g)
			if f.listGroupsCap > 0 && len(items) >= f.listGroupsCap {
				break
			}
		}
		writeResult(map[string]any{"Items": items, "TotalCount": len(items)})
	case "GetAssetGroup":
		id := str("Id")
		if g, ok := f.groups[id]; ok {
			writeResult(g)
		} else {
			writeErr(http.StatusNotFound, "NotFound.AssetGroup", "group not found")
		}
	case "UpdateAssetGroup":
		if g, ok := f.groups[str("Id")]; ok {
			g["Name"] = str("Name")
			writeResult(map[string]any{"Id": str("Id")})
		} else {
			writeErr(http.StatusNotFound, "NotFound.AssetGroup", "group not found")
		}
	case "DeleteAssetGroup":
		delete(f.groups, str("Id"))
		writeResult(map[string]any{"Id": str("Id")})
	case "CreateAsset":
		f.seq++
		id := "asset-" + strconv.Itoa(f.seq)
		a := map[string]any{
			"Id": id, "GroupId": str("GroupId"), "URL": str("URL"),
			"Name": str("Name"), "AssetType": str("AssetType"), "Status": "Active",
		}
		if s, ok := in["_forceStatus"].(string); ok {
			a["Status"] = s
		}
		f.assets[id] = a
		writeResult(map[string]any{"Id": id})
	case "ListAssets":
		filter, _ := in["Filter"].(map[string]any)
		want := map[string]bool{}
		for _, id := range anySlice(filter["GroupIds"]) {
			want[id] = true
		}
		items := []any{}
		for _, a := range f.assets {
			gid, _ := a["GroupId"].(string)
			if len(want) > 0 && !want[gid] {
				continue
			}
			items = append(items, a)
		}
		writeResult(map[string]any{"Items": items, "TotalCount": len(items)})
	case "GetAsset":
		if a, ok := f.assets[str("Id")]; ok {
			writeResult(a)
		} else {
			writeErr(http.StatusNotFound, "NotFound.Asset", "asset not found")
		}
	case "UpdateAsset":
		if a, ok := f.assets[str("Id")]; ok {
			a["Name"] = str("Name")
			writeResult(map[string]any{"Id": str("Id")})
		} else {
			writeErr(http.StatusNotFound, "NotFound.Asset", "asset not found")
		}
	case "DeleteAsset":
		delete(f.assets, str("Id"))
		writeResult(map[string]any{"Id": str("Id")})
	case "CreateVisualValidateSession":
		writeResult(map[string]any{"BytedToken": "tok-" + strconv.Itoa(f.seq+1000), "H5Link": "https://h5.example.com/x"})
	case "GetVisualValidateResult":
		if f.livenessResult != nil {
			writeResult(f.livenessResult)
		} else {
			writeResult(map[string]any{"Status": "Processing"})
		}
	case "GetVisualValidateResultGroups":
		writeResult(map[string]any{"Items": []any{}, "TotalCount": 0})
	default:
		writeErr(http.StatusBadRequest, "InvalidAction", "unknown action "+action)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, _ := common.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func anySlice(v any) []string {
	out := []string{}
	arr, ok := v.([]any)
	if !ok {
		return out
	}
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeArkServer) upstreamBodies() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]map[string]any, len(f.lastBodies))
	copy(out, f.lastBodies)
	return out
}

// setupActionTestEnv sqlite + 托管渠道 + fake upstream，返回建好的用户 id。
type actionTestFixture struct {
	db       *gorm.DB
	fake     *fakeArkServer
	userA    int
	userB    int
	userNoKy int
	frozenU  int
	subUser  int
	parent   int
}

func setupActionTest(t *testing.T) *actionTestFixture {
	t.Helper()
	service.InitHttpClient() // HostingAPI 走 service.GetHttpClient，未初始化是 nil
	db := setupTestDB(t, "arkaction")
	if err := db.AutoMigrate(&model.Channel{}, &model.Token{}); err != nil {
		t.Fatalf("migrate channel: %v", err)
	}
	fake, srv := newFakeArk(t)
	withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
		s.Enabled = true
		s.RequireCertification = true
		s.CreateAssetPrice = 0
		s.LivenessPrice = 0
		// 全套件在一分钟内创建的素材远超默认限流（滑动窗口是进程内全局的），
		// 测试基建一律放开；个别测试自己再收紧。
		s.PlatformCreateQPM = 0
		s.DefaultQuota.CreatePerMinute = 0
	})

	settingsJSON := `{"ark_asset_enabled":true,"ark_asset_access_key":"AKTEST","ark_asset_secret_key":"SKTEST","ark_asset_endpoint":"` + srv.URL + `"}`
	baseURL := srv.URL
	ch := model.Channel{
		Name:          "hosting",
		Type:          constant.ChannelTypeVolcEngine,
		Key:           "channel-key",
		Group:         "default",
		BaseURL:       &baseURL,
		Status:        common.ChannelStatusEnabled,
		OtherSettings: settingsJSON,
	}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}
	system_setting.GetArkAssetLibrarySettings().HostingChannelId = ch.Id
	resetAllowedGroupsCacheForTest()

	mk := func(name string, mutate func(u *model.User)) int {
		u := &model.User{Username: name}
		if mutate != nil {
			mutate(u)
		}
		createUser(t, db, u)
		return u.Id
	}
	fx := &actionTestFixture{db: db, fake: fake}
	fx.userA = mk("usera", func(u *model.User) { u.KycStatus = model.KYCStatusApproved })
	fx.userB = mk("userb", func(u *model.User) { u.KycStatus = model.KYCStatusApproved })
	fx.userNoKy = mk("usernokyc", nil)
	fx.frozenU = mk("frozenuser", func(u *model.User) { u.KycStatus = model.KYCStatusApproved })
	db.Create(&model.ArkAssetUserOverride{UserId: fx.frozenU, Frozen: true, Remark: "r"})
	fx.parent = mk("parentuser", func(u *model.User) { u.KycStatus = model.KYCStatusApproved })
	fx.subUser = mk("subuserx", func(u *model.User) { u.ParentUserId = fx.parent })
	return fx
}

func (fx *actionTestFixture) env(t *testing.T, userId int) *ActionEnv {
	t.Helper()
	p := Principal{UserId: userId}
	ownerId, readOnly, err := EffectiveOwnerId(userId)
	if err == nil {
		p.OwnerId = ownerId
		p.ReadOnly = readOnly
	}
	gctx, _ := gin.CreateTestContext(nil)
	env, ae := PrepareEnv(gctx, p)
	if ae != nil {
		t.Fatalf("PrepareEnv: %s %s", ae.Code, ae.Message)
	}
	return env
}

func testCtx() (context.Context, *gin.Context) {
	// 带一个真 Request：RecordConsumeLog 会读 c.GetHeader，nil Request 直接 panic。
	w := httptest.NewRecorder()
	gctx, _ := gin.CreateTestContext(w)
	gctx.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	return context.Background(), gctx
}

// §15-3 主体：A 建组后，B 对 A 的资源全部 404；列表不交叉；转发 Filter 只含本人组。
func TestActionOwnershipIsolation(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()

	envA := fx.env(t, fx.userA)
	// A 建组。
	raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{
		"Name": "group-a", "GroupType": model.ArkAssetGroupTypeAIGC, "Description": "d",
	})
	if ae != nil {
		t.Fatalf("A create group: %s %s", ae.Code, ae.Message)
	}
	var createRes struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &createRes)
	if createRes.ID == "" {
		t.Fatal("no group id returned")
	}
	// 本地行归属 A。
	var grow model.ArkAssetGroup
	if err := fx.db.Where("upstream_group_id = ?", createRes.ID).First(&grow).Error; err != nil {
		t.Fatalf("local group row: %v", err)
	}
	if grow.UserId != fx.userA {
		t.Fatalf("group owner = %d, want %d", grow.UserId, fx.userA)
	}

	// A 入库一张素材。
	idA, _, ae := envA.CreateAssetCore(ctx, gctx, createRes.ID, "https://example.com/a.png", "Image", "a", model.ArkAssetSourceApi, "", "")
	if ae != nil {
		t.Fatalf("A create asset: %s %s", ae.Code, ae.Message)
	}
	// A 的真人认证 token（直接落库一行，模拟已创建会话）。
	tokenA := "tok-user-a-secret"
	fx.db.Create(&model.ArkLivenessSession{
		UserId: fx.userA, TokenDigest: LivenessDigest(tokenA),
		Status: model.ArkLivenessStatusPending, ExpiresAt: common.GetTimestamp() + 1800,
	})

	envB := fx.env(t, fx.userB)
	notFound := func(name string, ae *ActionError) {
		t.Helper()
		if ae == nil {
			t.Errorf("%s: expected error, got nil", name)
			return
		}
		if ae.Status != http.StatusNotFound {
			t.Errorf("%s: status = %d (%s), want 404", name, ae.Status, ae.Code)
		}
	}

	_, ae = envB.GetAssetGroup(ctx, map[string]any{"Id": createRes.ID})
	notFound("B GetAssetGroup", ae)
	_, ae = envB.UpdateAssetGroup(ctx, map[string]any{"Id": createRes.ID, "Name": "evil"})
	notFound("B UpdateAssetGroup", ae)
	_, ae = envB.DeleteAssetGroup(ctx, map[string]any{"Id": createRes.ID})
	notFound("B DeleteAssetGroup", ae)
	_, ae = envB.CreateAsset(ctx, gctx, map[string]any{
		"GroupId": createRes.ID, "URL": "https://example.com/b.png", "AssetType": "Image", "Name": "b",
	})
	notFound("B CreateAsset into A group", ae)
	_, ae = envB.GetAsset(ctx, map[string]any{"Id": idA})
	notFound("B GetAsset", ae)
	_, ae = envB.UpdateAsset(ctx, map[string]any{"Id": idA, "Name": "evil"})
	notFound("B UpdateAsset", ae)
	_, ae = envB.DeleteAsset(ctx, map[string]any{"Id": idA})
	notFound("B DeleteAsset", ae)
	_, ae = envB.GetVisualValidateResult(ctx, gctx, map[string]any{"BytedToken": tokenA})
	notFound("B GetVisualValidateResult with A token", ae)

	// B 自己建组后，ListAssetGroups 不含 A 的组。
	rawB, ae := envB.CreateAssetGroup(ctx, gctx, map[string]any{
		"Name": "group-b", "GroupType": model.ArkAssetGroupTypeAIGC,
	})
	if ae != nil {
		t.Fatalf("B create group: %s", ae.Code)
	}
	var createResB struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(rawB, &createResB)

	listRaw, ae := envB.ListAssetGroups(ctx, map[string]any{
		"Filter": map[string]any{"GroupType": model.ArkAssetGroupTypeAIGC}, "PageNumber": 1, "PageSize": 20,
	})
	if ae != nil {
		t.Fatalf("B list groups: %s", ae.Code)
	}
	var listRes struct {
		Items []map[string]any `json:"Items"`
	}
	_ = common.Unmarshal(listRaw, &listRes)
	for _, it := range listRes.Items {
		if it["Id"] == createRes.ID {
			t.Fatal("B ListAssetGroups contains A's group")
		}
	}
	found := false
	for _, it := range listRes.Items {
		if it["Id"] == createResB.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("B ListAssetGroups missing B's own group")
	}

	// 断言转发给上游的 Filter.GroupIds 只含 B 的组（不含 A 的）。
	bodies := fx.fake.upstreamBodies()
	var lastList map[string]any
	for _, b := range bodies {
		if filter, ok := b["Filter"].(map[string]any); ok {
			if _, hasIDs := filter["GroupIds"]; hasIDs {
				lastList = b
			}
		}
	}
	if lastList == nil {
		t.Fatal("upstream never received filtered list")
	} else {
		filter := lastList["Filter"].(map[string]any)
		for _, id := range anySlice(filter["GroupIds"]) {
			if id == createRes.ID {
				t.Fatal("forwarded Filter.GroupIds contains A's group")
			}
		}
	}

	// B 的 ListAssets 不含 A 的素材。
	assetsRaw, ae := envB.ListAssets(ctx, map[string]any{"PageNumber": 1, "PageSize": 20})
	if ae != nil {
		t.Fatalf("B list assets: %s", ae.Code)
	}
	var assetsRes struct {
		Items []map[string]any `json:"Items"`
	}
	_ = common.Unmarshal(assetsRaw, &assetsRes)
	for _, it := range assetsRes.Items {
		if it["Id"] == idA {
			t.Fatal("B ListAssets contains A's asset")
		}
	}
}

// §15-3 续：ProjectName 强制与改写。
func TestActionProjectNameForced(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)
	// 客户端传了恶意 ProjectName，转发必须被强制覆盖。
	_, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{
		"Name": "proj", "GroupType": model.ArkAssetGroupTypeAIGC, "ProjectName": "evil-project",
	})
	if ae != nil {
		t.Fatalf("create: %s", ae.Code)
	}
	bodies := fx.fake.upstreamBodies()
	var createBody map[string]any
	for _, b := range bodies {
		if _, ok := b["Name"]; ok {
			createBody = b
		}
	}
	if createBody == nil {
		t.Fatal("upstream never received create")
	}
	if createBody["ProjectName"] == "evil-project" {
		t.Fatal("client ProjectName reached upstream")
	}
	if createBody["ProjectName"] != "default" && createBody["ProjectName"] == "" {
		t.Fatalf("forwarded ProjectName = %v, want hosting project (default)", createBody["ProjectName"])
	}
	// 响应改写：上游 Result 里 ProjectName 被改写为 default。
	fx.fake.mu.Lock()
	fx.fake.groups["grp-x"] = map[string]any{"Id": "grp-x", "Name": "x", "ProjectName": "internal-proj"}
	fx.fake.mu.Unlock()
	// 本地补一行使 GetAssetGroup 通过归属检查。
	fx.db.Create(&model.ArkAssetGroup{
		UserId: fx.userA, ScopeHash: envA.ScopeHash, UpstreamGroupId: "grp-x",
		GroupType: model.ArkAssetGroupTypeAIGC, Source: model.ArkAssetSourceApi, Name: "x",
	})
	raw, ae := envA.GetAssetGroup(ctx, map[string]any{"Id": "grp-x"})
	if ae != nil {
		t.Fatalf("get: %s", ae.Code)
	}
	// 改写在信封层做（controller 调 RewriteProjectName），这里测同一个函数。
	raw = RewriteProjectName(raw)
	var res map[string]any
	_ = common.Unmarshal(raw, &res)
	if pn, _ := res["ProjectName"].(string); pn != "default" {
		t.Fatalf("response ProjectName = %q, want rewritten default", pn)
	}
}

// §15-3 续：配额 / 平台总量 / 余额不足 / 未认证 / 冻结 / 子账号各一例。
func TestActionGates(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()

	mkGroup := func(t *testing.T, userId int, name string) string {
		env := fx.env(t, userId)
		raw, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": name, "GroupType": model.ArkAssetGroupTypeAIGC})
		if ae != nil {
			t.Fatalf("create group %s: %s", name, ae.Code)
		}
		var res struct {
			ID string `json:"Id"`
		}
		_ = common.Unmarshal(raw, &res)
		return res.ID
	}

	t.Run("未认证用户写操作 CertificationRequired", func(t *testing.T) {
		env := fx.env(t, fx.userNoKy)
		_, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "x", "GroupType": model.ArkAssetGroupTypeAIGC})
		if ae == nil || ae.Code != CodeCertificationRequired {
			t.Fatalf("got %v", ae)
		}
	})

	t.Run("冻结用户写操作 Frozen", func(t *testing.T) {
		env := fx.env(t, fx.frozenU)
		_, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "x", "GroupType": model.ArkAssetGroupTypeAIGC})
		if ae == nil || ae.Code != CodeAccessDeniedFrozen {
			t.Fatalf("got %v", ae)
		}
	})

	t.Run("子账号写操作 ReadOnly", func(t *testing.T) {
		env := fx.env(t, fx.subUser)
		_, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "x", "GroupType": model.ArkAssetGroupTypeAIGC})
		if ae == nil || ae.Code != CodeAccessDeniedReadOnly {
			t.Fatalf("got %v", ae)
		}
	})

	t.Run("组数配额上限", func(t *testing.T) {
		settings := system_setting.GetArkAssetLibrarySettings()
		snap := *settings
		defer func() { *settings = snap }()
		settings.DefaultQuota.MaxGroups = 1
		settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}
		mkGroup(t, fx.userA, "g1")
		_, ae := fx.env(t, fx.userA).CreateAssetGroup(ctx, gctx, map[string]any{"Name": "g2", "GroupType": model.ArkAssetGroupTypeAIGC})
		if ae == nil || ae.Code != CodeQuotaExceededAssetGroup {
			t.Fatalf("got %v", ae)
		}
	})

	t.Run("素材数配额上限", func(t *testing.T) {
		settings := system_setting.GetArkAssetLibrarySettings()
		snap := *settings
		defer func() { *settings = snap }()
		settings.DefaultQuota.MaxGroups = 100
		settings.DefaultQuota.MaxAssets = 1
		settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}
		gid := mkGroup(t, fx.userB, "bq")
		env := fx.env(t, fx.userB)
		_, _, ae := env.CreateAssetCore(ctx, gctx, gid, "https://example.com/1.png", "Image", "1", model.ArkAssetSourceApi, "", "")
		if ae != nil {
			t.Fatalf("first asset: %s", ae.Code)
		}
		_, _, ae = env.CreateAssetCore(ctx, gctx, gid, "https://example.com/2.png", "Image", "2", model.ArkAssetSourceApi, "", "")
		if ae == nil || ae.Code != CodeQuotaExceededAsset {
			t.Fatalf("got %v", ae)
		}
	})

	t.Run("余额不足", func(t *testing.T) {
		settings := system_setting.GetArkAssetLibrarySettings()
		snap := *settings
		defer func() { *settings = snap }()
		settings.DefaultQuota.MaxGroups = 100
		settings.DefaultQuota.MaxAssets = 100
		settings.CreateAssetPrice = 1.0 // 1 元/个，用户 quota = 0 → 不足
		gid := mkGroup(t, fx.userA, "bal")
		env := fx.env(t, fx.userA)
		_, _, ae := env.CreateAssetCore(ctx, gctx, gid, "https://example.com/x.png", "Image", "x", model.ArkAssetSourceApi, "", "")
		if ae == nil || ae.Code != CodeInsufficientBalance {
			t.Fatalf("got %v", ae)
		}
	})
}

// §15-3 续：限流与平台总量各一例（独立函数避免互相污染 settings 快照）。
func TestActionRateLimitAndPlatformFull(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()

	t.Run("用户每分钟限流", func(t *testing.T) {
		settings := system_setting.GetArkAssetLibrarySettings()
		snap := *settings
		defer func() { *settings = snap }()
		settings.DefaultQuota.CreatePerMinute = 1
		settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}
		env := fx.env(t, fx.parent)
		raw, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "rl", "GroupType": model.ArkAssetGroupTypeAIGC})
		if ae != nil {
			t.Fatalf("create group: %s", ae.Code)
		}
		var res struct {
			ID string `json:"Id"`
		}
		_ = common.Unmarshal(raw, &res)
		_, _, ae = env.CreateAssetCore(ctx, gctx, res.ID, "https://example.com/r1.png", "Image", "r1", model.ArkAssetSourceApi, "", "")
		if ae != nil {
			t.Fatalf("first create: %s %s", ae.Code, ae.Message)
		}
		_, _, ae = env.CreateAssetCore(ctx, gctx, res.ID, "https://example.com/r2.png", "Image", "r2", model.ArkAssetSourceApi, "", "")
		if ae == nil || ae.Code != CodeRequestLimitExceeded {
			t.Fatalf("got %v", ae)
		}
	})

	t.Run("平台总量满", func(t *testing.T) {
		settings := system_setting.GetArkAssetLibrarySettings()
		snap := *settings
		defer func() { *settings = snap }()
		settings.PlatformMaxAssets = 100
		settings.AutoReservePercent = 0
		platformTotals.Lock()
		platformTotals.reconciled = true
		platformTotals.assets = 100
		platformTotals.localCreatesBase = 0
		platformTotals.Unlock()
		defer func() {
			platformTotals.Lock()
			platformTotals.reconciled = false
			platformTotals.assets = 0
			platformTotals.localCreatesBase = 0
			platformTotals.Unlock()
		}()
		env := fx.env(t, fx.userA)
		_, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "pf", "GroupType": model.ArkAssetGroupTypeAIGC})
		if ae == nil || ae.Code != CodeQuotaExceededPlatform {
			t.Fatalf("got %v", ae)
		}
	})
}
