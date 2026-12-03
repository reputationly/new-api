package controller

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func arkWebSearchBlocked(channelType int, settings dto.ChannelOtherSettings) bool {
	if settings.ArkWebSearchEnabled {
		return false
	}
	return channelType == constant.ChannelTypeVolcEngine || channelType == constant.ChannelTypeDoubaoVideo
}

func arkWebSearchGateError() *types.NewAPIError {
	return types.NewErrorWithStatusCode(errors.New("该渠道未开通方舟联网搜索，不支持联网搜索（web_search）"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}

func rejectArkWebSearchIfNeeded(c *gin.Context, request any) *types.NewAPIError {
	settings, _ := common.GetContextKeyType[dto.ChannelOtherSettings](c, constant.ContextKeyChannelOtherSetting)
	if !arkWebSearchBlocked(common.GetContextKeyInt(c, constant.ContextKeyChannelType), settings) {
		return nil
	}
	switch req := request.(type) {
	case *dto.GeneralOpenAIRequest:
		if req != nil && req.WebSearchOptions != nil {
			return arkWebSearchGateError()
		}
	case dto.GeneralOpenAIRequest:
		if req.WebSearchOptions != nil {
			return arkWebSearchGateError()
		}
	case *dto.OpenAIResponsesRequest:
		if responsesToolsHaveWebSearch(req.Tools) {
			return arkWebSearchGateError()
		}
	case dto.OpenAIResponsesRequest:
		if responsesToolsHaveWebSearch(req.Tools) {
			return arkWebSearchGateError()
		}
	}
	return nil
}

func responsesToolsHaveWebSearch(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	var tools []map[string]any
	if err := common.Unmarshal(raw, &tools); err != nil {
		return false
	}
	for _, tool := range tools {
		if tool["type"] == "web_search" {
			return true
		}
	}
	return false
}

func taskMetadataHasWebSearch(metadata map[string]any) bool {
	if metadata == nil {
		return false
	}
	switch tools := metadata["tools"].(type) {
	case []any:
		for _, item := range tools {
			if m, ok := item.(map[string]any); ok && m["type"] == "web_search" {
				return true
			}
		}
	case []map[string]any:
		for _, m := range tools {
			if m["type"] == "web_search" {
				return true
			}
		}
	}
	return false
}

func rejectTaskArkWebSearchIfNeeded(channelType int, settings dto.ChannelOtherSettings, metadata map[string]any) *types.NewAPIError {
	if !arkWebSearchBlocked(channelType, settings) {
		return nil
	}
	if taskMetadataHasWebSearch(metadata) {
		return arkWebSearchGateError()
	}
	return nil
}
