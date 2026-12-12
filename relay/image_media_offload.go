package relay

// 同步生图（Seedream）的 data-url 入站卸载：与素材库无关，目的是绕开第三方兼容网关的
// 请求体上限（实测界云 1 MiB，见 docs/inbound-media-offload-design.md §1）与火山官方的
// 单图/请求体限制。复用任务路径的 dataURLResolver，不另写落盘签名逻辑。

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service/mediastore"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
)

// imageOffloadEnabled 同步生图卸载的门控：仅 VolcEngine（45）的生图请求。
// 任务路径的 offloadChannelTypes 白名单（Ali 等）对同步生图不成立，不复用。
func imageOffloadEnabled(info *relaycommon.RelayInfo) bool {
	if info == nil || info.ChannelMeta == nil {
		return false
	}
	if info.ChannelType != constant.ChannelTypeVolcEngine {
		return false
	}
	if info.RelayMode != relayconstant.RelayModeImagesGenerations && info.RelayMode != relayconstant.RelayModeImagesEdits {
		return false
	}
	if !mediastore.Enabled() {
		return false
	}
	return system_setting.GetMediaStorageSettings().IngestClientUpload
}

// imageFieldShape 解出 image/images 字段的形状：单值字符串或字符串数组。
func imageFieldShape(raw json.RawMessage) (values []string, isArray bool, ok bool) {
	if len(raw) == 0 {
		return nil, false, false
	}
	var single string
	if err := common.Unmarshal(raw, &single); err == nil {
		return []string{single}, false, true
	}
	var arr []string
	if err := common.Unmarshal(raw, &arr); err == nil {
		return arr, true, true
	}
	return nil, false, false
}

func marshalImageField(values []string, isArray bool) json.RawMessage {
	if isArray {
		out, _ := common.Marshal(values)
		return out
	}
	if len(values) > 0 {
		out, _ := common.Marshal(values[0])
		return out
	}
	return nil
}

// offloadImageDataURLs 把 request 的 image/images 里的 data: 值逐个落 OBS 换成签名 URL，
// 非 data: 值原样，字段形状（单值/数组）不变。任一张失败保留原 Base64（纯传输优化，
// 不新增拒绝面，与任务路径同语义），汇总走 resolver 的 Report。
func offloadImageDataURLs(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ImageRequest) {
	if !imageOffloadEnabled(info) {
		return
	}
	type field struct {
		name    string
		raw     json.RawMessage
		values  []string
		isArray bool
	}
	var fields []field
	for _, f := range []struct {
		name string
		raw  json.RawMessage
	}{{"image", request.Image}, {"images", request.Images}} {
		values, isArray, ok := imageFieldShape(f.raw)
		if !ok {
			continue
		}
		fields = append(fields, field{name: f.name, raw: f.raw, values: values, isArray: isArray})
	}
	// 收集待解析的 data: 值（去重：同一张图在数组里重复出现只传一次）。
	resolver := newDataURLResolver(c, info)
	todo := map[string]string{}
	for _, f := range fields {
		for _, v := range f.values {
			if resolver.Want(v) {
				todo[v] = v
			}
		}
	}
	if len(todo) == 0 {
		return
	}

	resolved := map[string]string{}
	var mu sync.Mutex
	ctx, cancel := context.WithTimeout(c.Request.Context(), mediaResolveBudget)
	defer cancel()
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(mediaResolveConcurrency)
	for v := range todo {
		v := v
		g.Go(func() error {
			next, err := resolver.Resolve(gCtx, v)
			if err != nil {
				return err
			}
			mu.Lock()
			resolved[v] = next
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return
	}

	writeBack := func(target *json.RawMessage, values []string, isArray bool) {
		out := make([]string, len(values))
		copy(out, values)
		changed := false
		for i, v := range values {
			if next, ok := resolved[v]; ok && next != v {
				out[i] = next
				changed = true
			}
		}
		if changed {
			*target = marshalImageField(out, isArray)
		}
	}
	for _, f := range fields {
		if f.name == "image" {
			writeBack(&request.Image, f.values, f.isArray)
		} else {
			writeBack(&request.Images, f.values, f.isArray)
		}
	}
	if rep, ok := resolver.(mediaResolverReporter); ok {
		rep.Report(c)
	}
}
