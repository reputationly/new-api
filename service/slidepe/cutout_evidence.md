# `qwen-image-pro` 出透明底：复核记录

`slide-cutout` 整条链路压在三个假设上：

1. caption 里写"纯透明背景"，模型会照做；
2. 上游真的返回带 alpha 的 PNG；
3. 我们中继不改写成不透明格式。

本文件给的是**复现脚本、留档产物与结论**。第 ③ 条由代码确认（见最后一节）；
第 ①② 条**已留档（2026-12-08）**，两组产物就在 `evidence/` 下，任何人都能复核：

```
service/slidepe/evidence/out.png      实验组（提示词要求纯透明背景）
service/slidepe/evidence/control.png  对照组（同一提示词，去掉透明那句）
service/slidepe/evidence/*.response.json  两次调用的非产物字段（模型回显、usage、产物主机）
```

## 复现

```bash
# 实验组：提示词里明确要透明底
curl -sS -X POST "$MAAS/v1/images/generations" \
  -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"qwen-image-pro","prompt":"一只奶白色的蒜头猫吉祥物，水彩质感，黑色墨线描边，正面站立，居中，纯透明背景，PNG 带 alpha 通道，只要主体","n":1,"size":"2048x2048"}' \
  > out.json
# 对照组：同一提示词，**去掉"纯透明背景，PNG 带 alpha 通道"这句**
curl -sS -X POST "$MAAS/v1/images/generations" \
  -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"qwen-image-pro","prompt":"一只奶白色的蒜头猫吉祥物，水彩质感，黑色墨线描边，正面站立，居中，只要主体","n":1,"size":"2048x2048"}' \
  > control.json

# 取 data[0].url 下载成 out.png / control.png 之后：
python3 - <<'PY'
import hashlib
from PIL import Image

for path in ("out.png", "control.png"):
    data = open(path, "rb").read()
    im = Image.open(path)
    a = im.getchannel("A") if im.mode in ("RGBA", "LA") else None
    print("==", path, im.size, im.mode, len(data), "bytes",
          "sha256", hashlib.sha256(data).hexdigest())
    if a is None:
        print("  没有 alpha 通道 —— 假设 ② 直接不成立")
        continue
    hist = a.histogram()
    total = im.size[0] * im.size[1]
    print(f"  全透明 {100*hist[0]/total:.1f}%  近透明(alpha<8) {100*sum(hist[:8])/total:.1f}%"
          f"  不透明(alpha>=248) {100*sum(hist[248:])/total:.1f}%")
    w, h = im.size
    print("  四角 alpha:", [a.getpixel(xy) for xy in ((2, 2), (w-3, 2), (2, h-3), (w-3, h-3))])
PY
```

**留档要求（已满足）**：`evidence/out.png`、`evidence/control.png` 与两次响应已入库，
上面的 sha256 可直接核对；换版本重跑时按同样方式覆盖并更新 sha256。

## 记录状态：已留档（2026-12-08）

| 指标 | 实验组 `out.png` | 对照组 `control.png` |
|---|---|---|
| 提示词 | 含「纯透明背景，PNG 带 alpha 通道」 | 同一提示词去掉该句 |
| 请求 | `model=qwen-image-pro`，`size=2048x2048` | 同左 |
| 墙钟耗时 | 13.8 s | 15.0 s |
| 字节数 | 2815377 | 4612558 |
| 尺寸 / 模式 | 2048×2048 / RGBA | 2048×2048 / RGBA |
| PNG colour type | 6（RGBA） | 6（RGBA） |
| 全透明像素（alpha = 0） | **5.2%** | **0.0%** |
| 近透明（alpha < 8） | 72.6% | 0.0% |
| 过渡带（8 ≤ alpha < 248） | 1.04% | 0.0% |
| 不透明（alpha ≥ 248） | 26.3% | 100.0% |
| 四角 alpha | 1 / 1 / 1 / 0 | 255 / 255 / 255 / 255 |
| sha256 | `182413175f6be39efa99816ec257c2a077f3e80626cd230d013386f1ce998322` | `5636a852b519ce949bb0c985c7440748c74e3dab591c244782e010709da3d933` |

### 结论：属于"对照组不透、实验组透"，假设 ①② 成立

- 对照组**背景完全不透明**（全透明 0.0%、不透明 100%、四角 alpha 255），而它的容器同样是
  colour type 6 —— **这正是只看"是不是 RGBA"会误读的地方**：两组都是 RGBA，差别全在
  背景像素的 alpha 上。所以判据必须是背景 alpha。
- 实验组背景确实透（四角 1/1/1/0），且不透明主体占 26.3%：
  **"纯透明背景、PNG 带 alpha 通道"这句进了生成模型**，不是容器默认行为。
- 因此 `slide-cutout` 的"不必再画在纯色背板上抠图"成立；这一条现在有产物可复核。

### 过渡带（`--fade-edge` 要不要加，现在有数了）

实验组里 8 ≤ alpha < 248 的像素占 1.04%，折合 **43 581** 像素。摊开的分母必须写清口径，
否则这个数没法复核：取「不透明主体（alpha ≥ 248）的 4-邻域边界长度」= **12 086 px**
（逐行/逐列比较相邻像素是否一透一不透，再求和），得到**平均过渡带宽度约 3.6 px**
（2048 画幅，折到 1920 宽约 3.4 px）。

> 复核用这段就能得到同样的数（依赖 numpy）：
>
> ```python
> from PIL import Image; import numpy as np
> a = np.asarray(Image.open("out.png").getchannel("A")).astype(np.int16)
> m = a >= 248
> band = int(((a >= 8) & (a < 248)).sum())
> edge = int((m[:, 1:] != m[:, :-1]).sum() + (m[1:, :] != m[:-1, :]).sum())
> print(band, edge, round(band / edge, 2))   # 43581 12086 3.61
> ```

把这类素材贴到深色底上时，这条 3~4 px 的抗锯齿边会显出一圈浅色镶边：

- 大图/整版出血：需要 `crop_asset.py --fade-edge`（或同色外发光）兜一下；
- 缩到 200 px 以内的角标：3~4 px 会一起缩到约 0.4 px，通常看不出来，可以不处理。

## 对照组怎么用：判据是"背景 alpha"，不是"是不是 RGBA 容器"

常见的错读是把"两次都返回 RGBA"当成"指令生效"的证据——那是反的。透明底关心的是
**背景区域的 alpha 值**，跟容器格式无关：

- 对照组背景**不透**、实验组背景**透** → 说明"纯透明背景"这句进了生成模型，假设 ① 成立。
- 两组背景**都透** → 说明这个模型默认就出透明底，指令只影响边缘处理。结论要改成
  "不需要在 caption 里强调透明"，而且此时更该关心描边是否被减淡。
- 两组背景**都不透** → 假设 ①② 不成立，`slide-cutout` 的"不必再抠图"就不成立，
  后处理必须保留抠图这一步。

所以第 ② 条不是"能不能读出 alpha 通道"，而是"背景像素的 alpha 是不是 0"。一次观测里
这两个数必须一起记。

## 第 ③ 条：中继不转码（已可由代码确认）

图片链路里没有重编码：全仓库没有任何 `image/png.Encode`、`jpeg.Encode` 调用，只有
`service/image.go`、`service/file_service.go`、`service/file_decoder.go` 里的
`DecodeConfig`（只读尺寸做校验）。产物按上游返回的 URL / base64 原样透传，
所以 alpha 不会在中继这一层被丢掉。

（`middleware/aggregate_expand.go` 与这条无关：它只改写请求体，不碰产物。）

## 边界

- 若上游换了模型或量化版本，先重跑上面的脚本再相信任何结论。
- alpha 直方图里 8–248 的过渡带代表描边抗锯齿，实测平均宽度约 3.6 px（口径见上节）；
  是否需要 `--fade-edge` 取决于最终展示尺寸，判据已写在上一节。
- `slide-cutout` 的上线自测见 `ROLLOUT.md`。①② 已复核通过（含产物留档），
  "不需要抠图"现在是可引用的结论；换模型或换量化版本时重跑上面的脚本再信。
