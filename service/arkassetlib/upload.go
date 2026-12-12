package arkassetlib

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/mediastore"

	"github.com/gin-gonic/gin"
)

// 上传校验上限（规格 §11.5）。
const (
	maxImageBytes = 30 * 1024 * 1024
	maxVideoBytes = 200 * 1024 * 1024
	maxAudioBytes = 15 * 1024 * 1024
	maxFiles      = 10
)

// UploadFileResult 单个文件的处理结果。
type UploadFileResult struct {
	File      string `json:"File"`
	Id        string `json:"Id,omitempty"`
	Name      string `json:"Name,omitempty"`
	AssetType string `json:"AssetType,omitempty"`
	Status    string `json:"Status,omitempty"`
	Code      string `json:"Code,omitempty"`
	Message   string `json:"Message,omitempty"`
}

// 格式白名单与上游一致，其余直接拒绝。上传与链接入库共用同一张表。
var assetTypeExts = map[string][]string{
	"Image": {"jpg", "jpeg", "png", "webp", "bmp", "tif", "tiff", "gif", "heic", "heif"},
	"Video": {"mp4", "mov"},
	"Audio": {"wav", "mp3"},
}

// SupportedFormatsHint 拒绝文案里列出的支持格式。
const SupportedFormatsHint = "支持格式：图片 jpg/jpeg/png/webp/bmp/tif/tiff/gif/heic/heif，视频 mp4/mov，音频 wav/mp3"

// ValidAssetType AssetType 合法性。
func ValidAssetType(t string) bool {
	_, ok := assetTypeExts[t]
	return ok
}

// assetTypeForExt 扩展名 → AssetType。认不出返回空串。
func assetTypeForExt(ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	for t, exts := range assetTypeExts {
		for _, e := range exts {
			if ext == e {
				return t
			}
		}
	}
	return ""
}

// GuessAssetTypeFromURL 按 URL 路径扩展名推断类型；认不出返回空串（调用方决定
// 是拒绝还是要求显式 asset_type，不许默默当图片）。
func GuessAssetTypeFromURL(u string) string {
	base := strings.ToLower(u)
	if idx := strings.IndexAny(base, "?#"); idx >= 0 {
		base = base[:idx]
	}
	return assetTypeForExt(strings.TrimPrefix(path.Ext(base), "."))
}

func extType(filename, sniffed string) string {
	_ = sniffed // 白名单只认扩展名，与上游一致；MIME 嗅探可能把 avif 之类误判成图片放行。
	return assetTypeForExt(strings.TrimPrefix(path.Ext(filename), "."))
}

// validateUploadBytes 按类型做大小与图片尺寸/宽高比校验。返回错误码消息（空=通过）。
func validateUploadBytes(data []byte, assetType string) string {
	switch assetType {
	case "Image":
		if len(data) >= maxImageBytes {
			return "图片大小不能超过 30MB"
		}
		if cfg, format, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			_ = format
			if cfg.Width < 300 || cfg.Height < 300 || cfg.Width > 6000 || cfg.Height > 6000 {
				return "图片边长需在 300–6000 像素之间"
			}
			ratio := float64(cfg.Width) / float64(cfg.Height)
			if ratio < 0.4 || ratio > 2.5 {
				return "图片宽高比需在 0.4–2.5 之间"
			}
		}
	case "Video":
		if len(data) > maxVideoBytes {
			return "视频大小不能超过 200MB"
		}
	case "Audio":
		if len(data) > maxAudioBytes {
			return "音频大小不能超过 15MB"
		}
	}
	return ""
}

// OBSAvailable 是否配置了任一对接存储（用户素材桶或主媒体桶）。
func OBSAvailable() bool {
	return mediastore.UserAssetEnabled() || mediastore.Enabled()
}

// deleteObsKey 用户素材桶未启用时 UserAssetDelete 直接报 ErrNotEnabled（不回落主媒体桶），
// 所以未启用时改调主媒体桶的 Delete——上传落盘本来就是哪个桶启用用哪个。
func deleteObsKey(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if mediastore.UserAssetEnabled() {
		if err := mediastore.UserAssetDelete(ctx, key); err != nil {
			common.SysLog("ark asset: delete user asset obs key failed: " + err.Error())
		}
		return
	}
	if err := mediastore.Delete(ctx, key); err != nil {
		common.SysLog("ark asset: delete obs key failed: " + err.Error())
	}
}

// ProcessUpload 上传核心：逐个文件持久化到用户素材桶、签名、走 CreateAssetCore（source=upload）。
// 部分失败不影响其他文件。
func ProcessUpload(env *ActionEnv, ctx context.Context, c *gin.Context, groupID, namePrefix string, files []UploadedFile) []UploadFileResult {
	results := make([]UploadFileResult, 0, len(files))
	for _, f := range files {
		results = append(results, env.processOneUpload(ctx, c, groupID, namePrefix, f))
	}
	return results
}

// UploadedFile 一个待处理的上传文件。
type UploadedFile struct {
	Filename string
	Data     []byte
}

// NewUploadedFile 构造一个待处理文件。
func NewUploadedFile(filename string, data []byte) UploadedFile {
	return UploadedFile{Filename: filename, Data: data}
}

func (env *ActionEnv) processOneUpload(ctx context.Context, c *gin.Context, groupID, namePrefix string, f UploadedFile) UploadFileResult {
	res := UploadFileResult{File: f.Filename}
	fail := func(code, msg string) UploadFileResult {
		res.Code = code
		res.Message = msg
		return res
	}
	if !OBSAvailable() {
		return fail("InvalidParameter.Storage", "未配置对象存储，暂不支持文件上传")
	}
	sniffed := http.DetectContentType(f.Data)
	assetType := extType(f.Filename, sniffed)
	if assetType == "" {
		return fail("InvalidParameter.FileType", "不支持的文件类型，"+SupportedFormatsHint)
	}
	if msg := validateUploadBytes(f.Data, assetType); msg != "" {
		return fail("InvalidParameter.File", msg)
	}

	ext := strings.ToLower(strings.TrimPrefix(path.Ext(f.Filename), "."))
	if ext == "" {
		ext = "bin"
	}
	key := fmt.Sprintf("ark-asset/%d/%s/%s.%s", env.Principal.OwnerId,
		time.Now().Format("20060102"), randomHex(16), ext)

	pctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := mediastore.UserAssetPersist(pctx, key, mediastore.PersistSource{Data: f.Data}, nil); err != nil {
		common.SysLog("ark asset: persist upload failed: " + err.Error())
		return fail(CodeInternalServiceError, "文件落盘失败")
	}
	signedURL, err := mediastore.UserAssetSign(pctx, key)
	if err != nil {
		common.SysLog("ark asset: sign upload failed: " + err.Error())
		return fail(CodeInternalServiceError, "文件签名失败")
	}

	name := strings.TrimSuffix(f.Filename, path.Ext(f.Filename))
	if namePrefix != "" {
		name = namePrefix
	}
	sum := sha256.Sum256(f.Data)
	id, row, ae := env.CreateAssetCore(ctx, c, groupID, signedURL, assetType, name, model.ArkAssetSourceUpload, key, hex.EncodeToString(sum[:]))
	if ae != nil {
		return fail(ae.Code, ae.Message)
	}
	res.Id = id
	res.Name = name
	res.AssetType = assetType
	if row != nil {
		res.Status = row.Status
	}
	return res
}

// randomHex 加密随机 hex 串。
func randomHex(n int) string {
	return common.GetRandomString(n * 2)[:n*2]
}
