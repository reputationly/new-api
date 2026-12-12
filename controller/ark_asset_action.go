package controller

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/arkassetlib"

	"github.com/gin-gonic/gin"
)

// 火山兼容 Action 接口（规格 §11）。信封与官方一致：ResponseMetadata + Result/Error。

const (
	volcAPIVersion = "2024-01-01"
	volcService    = "ark"
	volcRegion     = "cn-beijing"

	maxActionBodyBytes = 1 << 20 // 1MB（upload 除外）
)

func init() {
	middleware.RegisterVolcErrorWriter(writeVolcErrorResponse)
}

func volcRequestID(c *gin.Context) string {
	if id := c.GetString(common.RequestIdKey); id != "" {
		return id
	}
	return common.GetRandomString(32)
}

func writeVolcErrorResponse(c *gin.Context, code, message string, status int) {
	writeVolcEnvelope(c, status, c.GetString("ark_asset_action"), nil, &arkassetlib.ActionError{
		Code: code, Message: message,
	})
}

func writeVolcEnvelope(c *gin.Context, status int, action string, result json.RawMessage, actionErr *arkassetlib.ActionError) {
	meta := gin.H{
		"RequestId": volcRequestID(c),
		"Action":    action,
		"Version":   volcAPIVersion,
		"Service":   volcService,
		"Region":    volcRegion,
	}
	if actionErr != nil {
		meta["Error"] = gin.H{"Code": actionErr.Code, "Message": actionErr.Message}
	}
	out := gin.H{"ResponseMetadata": meta}
	if result != nil {
		out["Result"] = result
	}
	c.JSON(status, out)
}

// ArkAssetActionShapeCheck Action/Version 形状校验中间件（鉴权之前，见路由注册处的注释）。
func ArkAssetActionShapeCheck() gin.HandlerFunc {
	return func(c *gin.Context) {
		action := c.Query("Action")
		if action == "" {
			writeVolcErrorResponse(c, arkassetlib.CodeMissingParameter, "missing query parameter: Action", http.StatusBadRequest)
			c.Abort()
			return
		}
		version := c.Query("Version")
		if version == "" {
			writeVolcErrorResponse(c, arkassetlib.CodeMissingParameter, "missing query parameter: Version", http.StatusBadRequest)
			c.Abort()
			return
		}
		if version != volcAPIVersion {
			writeVolcErrorResponse(c, "InvalidParameter.Version", "Version must be "+volcAPIVersion, http.StatusBadRequest)
			c.Abort()
			return
		}
		c.Next()
	}
}

// ArkAssetAction POST / 与 /ark-asset/ 的 Action 分发入口。
func ArkAssetAction(c *gin.Context) {
	action := c.Query("Action")
	c.Set("ark_asset_action", action)
	if c.Request.ContentLength > maxActionBodyBytes {
		writeVolcErrorResponse(c, "InvalidParameter.Body", "request body too large", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		writeVolcErrorResponse(c, arkassetlib.CodeInternalServiceError, "read body failed", http.StatusBadGateway)
		return
	}
	in := map[string]any{}
	if len(body) > 0 {
		if err := common.Unmarshal(body, &in); err != nil {
			writeVolcErrorResponse(c, "InvalidParameter.Body", "request body must be a JSON object", http.StatusBadRequest)
			return
		}
	}

	principalVal, ok := c.Get(middleware.ContextKeyArkAssetPrincipal)
	if !ok {
		writeVolcErrorResponse(c, arkassetlib.CodeMissingAuthentication, "missing authentication", http.StatusUnauthorized)
		return
	}
	principal := principalVal.(*arkassetlib.Principal)

	env, ae := arkassetlib.PrepareEnv(c, *principal)
	if ae != nil {
		writeVolcEnvelope(c, ae.Status, action, nil, ae)
		return
	}
	result, ae := arkassetlib.DispatchAction(env, c.Request.Context(), c, action, in)
	if ae != nil {
		writeVolcEnvelope(c, ae.Status, action, nil, ae)
		return
	}
	writeVolcEnvelope(c, http.StatusOK, action, arkassetlib.RewriteProjectName(result), nil)
}

// ArkAssetUpload POST /ark-asset/upload：multipart 文件上传，与网页上传共用核心。
func ArkAssetUpload(c *gin.Context) {
	c.Set("ark_asset_action", "UploadAsset")
	principalVal, ok := c.Get(middleware.ContextKeyArkAssetPrincipal)
	if !ok {
		writeVolcErrorResponse(c, arkassetlib.CodeMissingAuthentication, "missing authentication", http.StatusUnauthorized)
		return
	}
	principal := principalVal.(*arkassetlib.Principal)
	env, ae := arkassetlib.PrepareEnv(c, *principal)
	if ae != nil {
		writeVolcEnvelope(c, ae.Status, "UploadAsset", nil, ae)
		return
	}
	if ae := uploadGate(env); ae != nil {
		writeVolcEnvelope(c, ae.Status, "UploadAsset", nil, ae)
		return
	}

	// 内存阈值 32MB，其余落临时文件；处理完 RemoveAll。
	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		writeVolcErrorResponse(c, "InvalidParameter.Multipart", "multipart parse failed", http.StatusBadRequest)
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	groupID := c.PostForm("group_id")
	if groupID == "" {
		writeVolcErrorResponse(c, arkassetlib.CodeMissingParameter, "group_id 必填", http.StatusBadRequest)
		return
	}
	name := c.PostForm("name")
	form := c.Request.MultipartForm
	if form == nil || len(form.File["file"]) == 0 {
		writeVolcErrorResponse(c, arkassetlib.CodeMissingParameter, "file 必填", http.StatusBadRequest)
		return
	}
	headers := form.File["file"]
	if len(headers) > 10 {
		writeVolcErrorResponse(c, "InvalidParameter.File", "一次最多上传 10 个文件", http.StatusBadRequest)
		return
	}
	files := make([]arkassetlib.UploadedFile, 0, len(headers))
	for _, fh := range headers {
		f, err := fh.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, 201*1024*1024))
		f.Close()
		if err != nil {
			continue
		}
		files = append(files, arkassetlib.NewUploadedFile(fh.Filename, data))
	}
	results := arkassetlib.ProcessUpload(env, c.Request.Context(), c, groupID, name, files)
	items := make([]any, 0, len(results))
	errs := make([]any, 0)
	for _, r := range results {
		if r.Code != "" {
			errs = append(errs, gin.H{"File": r.File, "Code": r.Code, "Message": r.Message})
		} else {
			items = append(items, gin.H{"Id": r.Id, "Name": r.Name, "AssetType": r.AssetType, "Status": r.Status})
		}
	}
	result, _ := common.Marshal(map[string]any{"Items": items, "Errors": errs})
	writeVolcEnvelope(c, http.StatusOK, "UploadAsset", result, nil)
}

func uploadGate(env *arkassetlib.ActionEnv) *arkassetlib.ActionError {
	if !env.Eligibility.Eligible {
		return arkassetlib.NewActionError(arkassetlib.CodeCertificationRequired, "素材库需完成实名认证或企业认证；如需开通请联系管理员", http.StatusForbidden)
	}
	if env.Eligibility.Frozen {
		return arkassetlib.NewActionError(arkassetlib.CodeAccessDeniedFrozen, "素材库已被冻结", http.StatusForbidden)
	}
	if env.Eligibility.ReadOnly {
		return arkassetlib.NewActionError(arkassetlib.CodeAccessDeniedReadOnly, "子账号仅可查看主账号素材库", http.StatusForbidden)
	}
	if !arkassetlib.OBSAvailable() {
		return arkassetlib.NewActionError("InvalidParameter.Storage", "未配置对象存储，暂不支持文件上传", http.StatusBadRequest)
	}
	return nil
}
