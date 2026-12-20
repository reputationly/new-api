package middleware

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/service/arkassetlib"

	"github.com/gin-gonic/gin"
)

// 素材库 Action 接口的鉴权（规格 §11.2）：火山 HMAC-SHA256 签名或本站令牌 Bearer。
// 结果以 *arkassetlib.Principal 写入 context（key 见 ContextKeyArkAssetPrincipal）。

const ContextKeyArkAssetPrincipal = "ark_asset_principal"

// VolcAuthError 鉴权失败，由 handler 按火山信封输出。
type VolcAuthError struct {
	Code    string
	Message string
	Status  int
}

func volcAuthFail(c *gin.Context, code, message string, status int) {
	writeVolcError(c, code, message, status)
	c.Abort()
}

// writeVolcError 由 router 层实现注册——避免 middleware 反向依赖 router/controller。
var writeVolcError = func(c *gin.Context, code, message string, status int) {
	c.JSON(status, gin.H{
		"ResponseMetadata": gin.H{
			"RequestId": c.GetString(common.RequestIdKey),
			"Error":     gin.H{"Code": code, "Message": message},
		},
	})
}

// RegisterVolcErrorWriter controller 初始化时注入统一的信封写出。
func RegisterVolcErrorWriter(fn func(c *gin.Context, code, message string, status int)) {
	writeVolcError = fn
}

// ── 防重放 ─────────────────────────────────────────────────────────────────

type replayStore struct {
	mu   sync.Mutex
	hits map[string]int64
}

var localReplay = &replayStore{hits: make(map[string]int64)}

// checkReplay 签名 300s 内只允许出现一次。Redis 开启用 SET NX EX，否则进程内 TTL map。
func checkReplay(ctx context.Context, signature string) (replay bool) {
	key := "ark_asset:sig:" + signature
	now := time.Now().Unix()
	if common.RedisEnabled && common.RDB != nil {
		ok, err := common.RDB.SetNX(ctx, key, 1, 300*time.Second).Result()
		if err == nil {
			return !ok
		}
		common.SysLog("ark asset: redis replay check failed, fallback to local: " + err.Error())
	}
	localReplay.mu.Lock()
	defer localReplay.mu.Unlock()
	// 顺带懒清理：map 只增不减会在长跑节点上慢慢胀大。
	if len(localReplay.hits) > 100000 {
		for k, t := range localReplay.hits {
			if now-t > 300 {
				delete(localReplay.hits, k)
			}
		}
	}
	if t, ok := localReplay.hits[key]; ok && now-t <= 300 {
		return true
	}
	localReplay.hits[key] = now
	return false
}

// ── AK 最后使用（1min 节流） ────────────────────────────────────────────────

var (
	akHitMu   sync.Mutex
	akLastHit = map[int]int64{}
)

func touchAccessKey(id int) {
	now := time.Now().Unix()
	akHitMu.Lock()
	if last, ok := akLastHit[id]; ok && now-last < 60 {
		akHitMu.Unlock()
		return
	}
	akLastHit[id] = now
	akHitMu.Unlock()
	model.DB.Model(&model.UserAccessKey{}).Where("id = ?", id).Update("last_used_at", now)
}

// buildPrincipal 认证通过后组装主体：有效属主 + 只读标记。
func buildPrincipal(userId int) (*arkassetlib.Principal, error) {
	ownerId, readOnly, err := arkassetlib.EffectiveOwnerId(userId)
	if err != nil {
		ownerId = userId
	}
	p := &arkassetlib.Principal{UserId: userId, OwnerId: ownerId, ReadOnly: readOnly}
	if uc, err := model.GetUserCache(ownerId); err == nil {
		p.Group = uc.Group
		p.UsingGroup = uc.Group
	}
	return p, nil
}

// ArkAssetAuth Action 接口鉴权中间件。
func ArkAssetAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		auth := strings.TrimSpace(c.Request.Header.Get("Authorization"))
		if auth == "" {
			volcAuthFail(c, arkassetlib.CodeMissingAuthentication, "missing Authorization header", http.StatusUnauthorized)
			return
		}

		var principal *arkassetlib.Principal
		if strings.HasPrefix(auth, "HMAC-SHA256 ") {
			principal = authenticateHMAC(c, auth)
		} else if strings.HasPrefix(auth, "Bearer ") || strings.HasPrefix(auth, "bearer ") {
			principal = authenticateBearer(c, strings.TrimSpace(auth[7:]))
		} else {
			volcAuthFail(c, arkassetlib.CodeMissingAuthentication, "unsupported authorization scheme", http.StatusUnauthorized)
			return
		}
		if principal == nil {
			return // 已按信封 aborted
		}
		c.Set(ContextKeyArkAssetPrincipal, principal)
		c.Next()
	}
}

func authenticateHMAC(c *gin.Context, authHeader string) *arkassetlib.Principal {
	parsed, err := arkasset.ParseHmacAuthorization(authHeader)
	if err != nil {
		volcAuthFail(c, arkassetlib.CodeSignatureDoesNotMatch, "malformed HMAC-SHA256 authorization", http.StatusUnauthorized)
		return nil
	}
	var ak model.UserAccessKey
	if err := model.DB.Where("access_key = ? AND status = ?", parsed.AccessKey, model.UserAccessKeyStatusEnabled).First(&ak).Error; err != nil {
		volcAuthFail(c, arkassetlib.CodeInvalidAccessKey, "access key not found or disabled", http.StatusUnauthorized)
		return nil
	}
	sk, err := common.DecryptArkAssetSecret(ak.SecretEnc)
	if err != nil {
		common.SysLog("ark asset: decrypt user sk failed: " + err.Error())
		volcAuthFail(c, arkassetlib.CodeInvalidAccessKey, "access key secret unavailable", http.StatusUnauthorized)
		return nil
	}
	body, err := readActionBody(c)
	if err != nil {
		// MaxBytesReader 超限是「文件过大」而不是签名失败——映射成 401 会误导客户端换 key。
		if isMaxBytesError(err) {
			volcAuthFail(c, "RequestEntityTooLarge", fmt.Sprintf("文件过大，当前上限 %dMB", constant.MaxRequestBodyMB), http.StatusRequestEntityTooLarge)
			return nil
		}
		volcAuthFail(c, arkassetlib.CodeSignatureDoesNotMatch, "read body failed", http.StatusUnauthorized)
		return nil
	}
	err = arkasset.VerifyRequest(c.Request, body, parsed, sk, time.Now(), 5*time.Minute)
	if err != nil {
		code := arkassetlib.CodeSignatureDoesNotMatch
		if err == arkasset.ErrTimestampSkew {
			code = arkassetlib.CodeInvalidTimestamp
		}
		volcAuthFail(c, code, "signature verification failed: "+err.Error(), http.StatusUnauthorized)
		return nil
	}
	if checkReplay(c.Request.Context(), parsed.Signature) {
		volcAuthFail(c, arkassetlib.CodeInvalidSignatureReplay, "signature replayed", http.StatusUnauthorized)
		return nil
	}
	// 用户状态必须启用。
	uc, err := model.GetUserCache(ak.UserId)
	if err != nil || uc.Status != common.UserStatusEnabled {
		volcAuthFail(c, arkassetlib.CodeInvalidAccessKey, "user not available", http.StatusUnauthorized)
		return nil
	}
	touchAccessKey(ak.Id)
	p, err := buildPrincipal(ak.UserId)
	if err != nil {
		volcAuthFail(c, arkassetlib.CodeInvalidAccessKey, "user not available", http.StatusUnauthorized)
		return nil
	}
	return p
}

func authenticateBearer(c *gin.Context, rawKey string) *arkassetlib.Principal {
	key, parts := NormalizeTokenKey(rawKey)
	_ = parts
	token, _, kind := ValidateTokenForRequest(c, key)
	if kind != "" {
		volcAuthFail(c, arkassetlib.CodeInvalidToken, "token invalid or expired", http.StatusUnauthorized)
		return nil
	}
	p, err := buildPrincipal(token.UserId)
	if err != nil {
		volcAuthFail(c, arkassetlib.CodeInvalidToken, "user not available", http.StatusUnauthorized)
		return nil
	}
	p.ViaToken = true
	p.TokenId = token.Id
	p.TokenKey = token.Key
	p.TokenName = token.Name
	p.TokenUnlimited = token.UnlimitedQuota
	if group := strings.TrimSpace(token.Group); group != "" && group != "auto" {
		p.UsingGroup = group
	}
	return p
}

// isMaxBytesError 判定错误是否来自 http.MaxBytesReader 的超限。
func isMaxBytesError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "http: request body too large")
}

// readActionBody 取请求体原始字节（验签的哈希输入）。上传接口单文件可到 200MB，
// 超过 body storage 的全局上限，所以这里直接读原始 body 并复位——
// Action 处理器随后解析的是同一份字节。
func readActionBody(c *gin.Context) ([]byte, error) {
	if c.Request.Body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(c.Request.Body)
	_ = c.Request.Body.Close()
	c.Request.Body = io.NopCloser(bytes.NewReader(data))
	return data, err
}
