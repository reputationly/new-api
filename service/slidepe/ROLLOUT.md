# 幻灯片聚合上线顺序

只有一步：把三条聚合写进 `AggregateModelConfig`。**目录不动。**

## 为什么目录不动（2026-12-08 的决定）

最初打算给三条聚合各加一条 Hilo 目录项（`setting/hilo_catalog.go`），那样参数表、
展示名更干净。评估后放弃，理由是一条不可控的失败面：

- 官方设计端（MiniMax Design，内部代号 `hilo`）用 **zod 校验** `/api/v1/models/config`
  的响应，**任何一条不合 schema 的目录项会让整份目录被拒**（`invalidSchema()`），
  表现是**模型选择器全空、所有 backend 未注册**——不是一个模型坏了，是一个都不剩。
- 三条目录项要"不进下拉"就得给 `hideInModelPicker: true`，而这个字段在出厂目录里
  **从未被赋值过**，客户端 schema 对它的约束（`z.boolean().optional()` 还是更窄）不在
  本仓库里，无法离线确认。
- 拿"整份目录"去赌一个只服务小助手的参数表，不值。

**不需要目录项也能工作**：`service/ovcaps/ovcaps.go` 里聚合模型有独立的一遍枚举
（`catalogEntryForAggregate` 拿不到自己的条目时，用**生成段模型**的条目补参数）。
`TestSlideAggregatesAppearWithoutCatalogEntries` 钉住了这件事，包括代价：

| 聚合 | 生成段 | 能力目录里的形态 |
|---|---|---|
| `slide-image` | `minimax-h3-image`（有目录项） | 借到 H3 的参数表：画幅、分辨率下拉可用 |
| `slide-cutout` | `qwen-image-pro`（无目录项） | **无参数表**：画幅固定 1:1，由调用方直接传 `size` |
| `slide-layers` | `design-layer-2`（无目录项） | **无参数表**：`layers` 与 `size` 由调用方直接传 |

后两条在工作台侧没有下拉可选，这不是漏配，是当前取舍。要给它们补参数表，得先给那两个
生成段建 Hilo 目录项——而那一步要把"官方设计端按 `backend` POST 到
`/v2/image/qwen/generate`（现在是 501 占位）、`/v2/image/minimax/generate`（连占位都没有）"
重新评估一遍。

## 步骤

1. **聚合**：把 `slide-image` / `slide-cutout` / `slide-layers` 三条追加进
   `AggregateModelConfig`（系统设置里的聚合模型配置；出厂逐字见
   `common/aggregate_model_default.go`）。保存后干跑校验应全绿；`slide-layers` 会显示
   一条「未配置提示词增强段」的 OK，那是刻意的（官方模型卡：提示词只描述整图内容，
   不控制单层语义）。
2. **自测**（用模型名直调，与目录无关）：

   ```bash
   # 整页设计稿：应返回 2720x1536
   curl -sS -X POST "$MAAS/v1/images/generations" -H "Authorization: Bearer $KEY" \
     -H 'Content-Type: application/json' \
     -d '{"model":"slide-image","prompt":"做一页封面：标题「季度复盘」，深墨蓝底","size":"2720x1536"}'

   # 透明素材：应返回 RGBA（产物与判据见 cutout_evidence.md）
   curl -sS -X POST "$MAAS/v1/images/generations" -H "Authorization: Bearer $KEY" \
     -H 'Content-Type: application/json' \
     -d '{"model":"slide-cutout","prompt":"一只水彩猫，居中","size":"2048x2048"}'

   # 分层分解：应返回 layers+1 张（data[0] 是合成图）
   curl -sS -X POST "$MAAS/v1/images/edits" -H "Authorization: Bearer $KEY" \
     -H 'Content-Type: application/json' \
     -d '{"model":"slide-layers","prompt":"这张图画了什么","layers":3,"size":"2048x1152","image":"data:image/jpeg;base64,…"}'
   ```

3. **验证**：`GET /v1/ov/capabilities` 应出现三条 `generate_image:slide-*`；
   其中 `slide-image` 带参数表，另两条不带（见上表）。**同时确认官方设计端不受影响**：
   这次没有动目录，模型选择器应与此前完全一致。
4. **客户端**：小助手侧把 `image.model` / `cutoutModel` / `layersModel` 改成三个聚合名，
   并把 `appendModePrompts` 置 `false`（提示词纪律已经沉到网关）。

## 回滚

删聚合三条即可，目录无需改动。删掉后 `/v1/ov/capabilities` 里这三条消失，其余不受影响。

## 以后若要进目录

前提是先拿到客户端 schema（`gateway/dist/main.js` 的 `catalogSchema`）或在一台真机上
验证过 `hideInModelPicker: true` 不触发整份拒绝。验证方式：加三条后打开官方设计端，
**原有模型（H3 视频、H3 图像）仍在模型下拉里**；全空即整份被拒，立刻撤回。
