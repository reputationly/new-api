package controller

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type createPlatformOverviewAPIKeyRequest struct {
	Name          string `json:"name"`
	ExpiresInDays int    `json:"expires_in_days"`
}

// ListPlatformOverviewAPIKeys 返回当前未吊销的平台概览只读 Key（不包含明文与哈希）。
// GET /api/platform/overview/keys
func ListPlatformOverviewAPIKeys(c *gin.Context) {
	keys, err := model.ListPlatformOverviewAPIKeys()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": keys})
}

// CreatePlatformOverviewAPIKey 创建只读 Key，明文只在本次响应返回一次。
// POST /api/platform/overview/keys  {"name":"website","expires_in_days":90}
// expires_in_days 省略或为 0 表示永不过期，最大 3650 天。
func CreatePlatformOverviewAPIKey(c *gin.Context) {
	var req createPlatformOverviewAPIKeyRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil && !errors.Is(err, io.EOF) {
		common.ApiErrorMsg(c, "请求体格式错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "platform-overview"
	}
	if utf8.RuneCountInString(req.Name) > 64 {
		common.ApiErrorMsg(c, "name 不能超过 64 个字符")
		return
	}
	if req.ExpiresInDays < 0 || req.ExpiresInDays > 3650 {
		common.ApiErrorMsg(c, "expires_in_days 必须在 0 到 3650 之间")
		return
	}

	key, rawKey, err := model.CreatePlatformOverviewAPIKey(req.Name, c.GetInt("id"), req.ExpiresInDays)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"id":         key.Id,
		"name":       key.Name,
		"key":        rawKey,
		"key_prefix": key.KeyPrefix,
		"created_at": key.CreatedAt,
		"expires_at": key.ExpiresAt,
	})
}

// RevokePlatformOverviewAPIKey 吊销指定只读 Key。
// DELETE /api/platform/overview/keys/:id
func RevokePlatformOverviewAPIKey(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "无效的 Key ID")
		return
	}
	revoked, err := model.RevokePlatformOverviewAPIKey(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !revoked {
		common.ApiErrorMsg(c, "Key 不存在或已吊销")
		return
	}
	common.ApiSuccess(c, nil)
}
