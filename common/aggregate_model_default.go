package common

// DefaultAggregateModelConfig 聚合(编排)模型的出厂配置。
//
// 存在的理由:聚合模型是给**直连 API 的集成方**用的,而"2K 视频"这个诉求在每个部署里
// 都一样 —— 让运营从空白 JSON 开始手写流水线,只会写出几种略有差异的错法。
// 出厂给一份能直接跑的,改比写容易。
//
// 首次初始化时写入 OptionMap;管理员在系统设置里保存过之后以库里的为准,
// 这份默认值不会再覆盖回去(与其余 OptionMap 默认值同一套语义)。
//
// ── 为什么出厂就带提示词增强段 ────────────────────────────────────────
//
// 这里原来是**不带**的,理由是「增强段暂时给不出可用的出厂值」:配置结构写着
// 「SystemPrompt 空 = 继承体验区模板(模型级 → tab 级 → 内置默认)」,而那条链的
// 最后一级从来没实现,拿到空模板只能 degrade。出厂若配一个带增强的条目而不写模板,
// 得到的是最坏状态:配置说 enabled、实际每次都用原始提示词,且不报错。
//
// ── 增强模式为什么是 singlecall ───────────────────────────────────
//
// 两份官方材料对"H3 提示词长什么样"给的答案不一样:
//
//	H3 模型仓的 h3-prompt-writing skill  英文,三节
//	                                    (integrated_multimodal_description /
//	                                     overall_soundscape / non_diegetic_music)
//	官方客户端的 vendor 卡                中文,「全局基准 → 【镜头N】」五字段
//
// singlecall 走前者(移植自 XINGSHEN2 v20,见 service/h3v20/);text 模板走
// 后者。选前者的理由:客户端那套是给**交互式 agent** 用的初步优化(整节规则
// 约 20 行),而我们这一段是服务端一次性编译,没有后续轮次可以补救。
//
// 声音是差别最明显的地方:三节格式里 overall_soundscape 是**独立顶层节**、
// 总括全片;五字段格式把声音塞在每个镜头的第 5 小项里,而 non_diegetic_music
// 整节不存在。
//
// 失败会**回落 text 改写**,不是掉回原始提示词 —— 见
// service/aggregate_enhance_singlecall.go 顶部。所以切过来不会比原先更糟:
// 最坏情况等于原先。

// ── 增强模型为什么是 qwen3.8-flash-fp8 ────────────────────────────
//
// 选型的硬门槛是**真看得懂视频**。实测（前绿后蓝的色块视频）:
//
//	qwen3.8-27b   画面颜色由绿色变为蓝色      ← 正确
//	qwen3.8-flash-fp8  同上                   ← 正确
//	GLM-4.5V      颜色由深青渐变至亮绿        ← 编的
//	MiniMax-M3    画面颜色由冷蓝渐变为暖橙红   ← 完全是编的
//
// **四个都不报错**，接口照收 video_url、照样返回一段通顺的描述 —— 差别
// 只在内容对不对。这是最坏的一种失败:改写出的提示词描述的是一段不存在
// 的视频，而没有任何地方会提示。
//
// 颜色变化只需要看两帧就能答对，所以另加了一道**时序**判据:白底黑方块
// 横移，问方向，正反两个方向各 3 次（thinking 关）——
//
//	qwen3.8-flash-fp8  6/6
//	qwen3.8-27b        5/6
//
// flash-fp8 不输 27b，而且更快。默认的 text 模式下各跑 3 次取中位（thinking 关）:
//
//	                   纯文本   带参考视频
//	qwen3.8-flash-fp8   2.1s     1.8s
//	qwen3.8-27b         3.4s     4.9s
//
// 带视频那栏 27b 的输出也更长（169 vs 103 token），差距里有一部分是"写得多"
// 而非纯粹慢;纯文本栏两者输出长度相当（124 vs 122），那一栏是干净的对比。
//
// 增强卡在客户的生成请求前面，省下的每一秒都是所有人少等一次。
//
// **这道判据的素材必须先验过再用。** 头一版用 ffmpeg drawbox 生成，
// 那个写法没生效、整段全白，于是两个模型都在对着空白视频猜方向，
// 猜出来的"恒定答案"差点被当成"都不懂时序"写进这里。改用逐帧生成并在
// 编码前断言方块坐标（首帧 20 → 末帧 300）之后结论才成立。
//
// 图片四个模型都看得对，但增强段要同时吃图和视频（r2va 是默认玩法，
// 参考素材里就可能有视频），所以按视频这条短板选。
//
// 注:这两个模型在**已删除的 ir 模式**下曾有明显差距（flash-fp8 编译通过率
// 3/5、27b 5/5）。那套架构上游已废弃、我们也删了，所以这条不再是约束 ——
// 留着是因为它说明一件事:**同一个模型在不同编译方式下的表现可以差很多**，
// 换编译器之后要重新量，不能沿用旧结论。
//
// 现在那一级补上了(service/aggregate_enhance_template.go),按生成段模型挑内置默认。
// 模板取自三份逐字对齐过的材料:官方 H3 skill、官方客户端真正在用的 vendor 卡、
// 以及 XINGSHEN2/minimax-H3-context-IR。所以这里可以只写 model,模板留空继承。
//
// **不写 system_prompt 是刻意的**:模板知识只留一份(在 service 那边),抄进配置必然
// 漂移,而漂移的症状是"不报错、默默出差档"。运营要定制时再在配置里覆盖。
//
// 增强对 H3 尤其值:H3 吃的是分镜结构的长提示词,而客户端 agent 给的往往是一句话。
//
// 图片这边目前只配 qwen-image-pro(Qwen-Image-2.1):它有官方配套的 PE 改写提示词,
// 改写知识是对齐过的(mode=qwen_pe,见 service/aggregate_enhance_qwenpe.go)。
// 增强模型选 qwen3.8-flash 是 2026-09-25 五方横评的结论(速度、比例字段、保字最均衡)。
// 没有配套改写知识的图片模型仍不配 —— 没有增强的图片聚合等于绕一圈还是裸模型。
// 图生图的 send_input_images
//
//	必须为真(漏写即为真):增强模型看不到底图只能从文字猜,会写出与底图打架的描述。
//
// ── 为什么现在是「一个名字 + task_models」 ────────────────────────────
//
// H3 的帧族(t2v/i2v/l2va/flf2v)与参考族(r2va)是两个不同的 checkpoint、两套部署,
// 而一个聚合模型只能固定一个 `generate.model`。早先的对策是**拆两条聚合**、让集成方
// 自己按玩法挑名字 —— 代价是客户端选错名字就 400，而选错是常态（官方只有一个
// MiniMax-H3）。
//
// 现在用 `generate.task_models` 按门面 task_type 分派:一个名字覆盖五种玩法,
// 选渠道/计费/日志都落在真正执行的那个 checkpoint 上。两个 -2k 名字保留为**等价的
// 别名**,给已经配好的集成方用（它们名下的 task_models 与 MiniMax-H3 完全一致，
// 不再限制"ref 只能出参考片"）。
//
// 别把三条删成一条:现网 MiniMax Design 的配置里写的就是 minimax-h3-2k /
// minimax-h3-ref-2k,下线别名要等迁移完。
//
// ── 画幅上限不在这里配 ──────────────────────────────────────────────
//
// H3 的面积上限(768×1344)由适配器统一钳(h3ApplyCanvas → h3ClampPixels),档位词与
// 像素串两条入口过同一道闸。聚合配置不重复表达它 —— 引擎契约在适配器里只有一份,
// 抄进配置必然漂移。
//
// ── generate.overrides 为什么必须有 ────────────────────────────────
//
// **档位词这条入口不是"钳",是"拒"**:relay/minimaxv2 的 resolveResolution 对 2K
// 直接返回 400(「self-hosted MiniMax-H3 deployment tops out at 768P」),不做钳位。
// 所以客户调 minimax-h3-2k 时传 resolution=2K —— 也就是这个聚合模型名承诺的东西 ——
// 请求会原地失败,而不是"被钳到 768P 再超分"。
//
// overrides 把生成段固定成 768P,最终的 2K 交给超分段产出。这正是
// middleware/aggregate_expand.go 里那段注释说的「客户传的是**最终**尺寸,
// 生成段收到的必须是**中间**尺寸」。
//
// ⚠️ **键名是 `size`,不是 `resolution`。** applyAggregateExpansion 改写的是
// `Distribute()` 里那份**统一任务契约**的 body(prompt/model/images/size/…),
// H3 也是从 `body["size"]` 取档位词(h3ApplyCanvas → h3ShortEdgeFromSizeToken)。
// 写成 `resolution` 的话这条路上没人读它,客户的 size=2K 原样打到引擎上 ——
// 覆盖落空且不报错,正是这个机制要解决的问题本身。
//
// `resolution` 是**另一条路**(官方形状的 /v2/video_generation)上的字段名,
// 但那条路的 MiniMaxV2CreateConvert 跑在 TokenAuth/Distribute **之前**
// (router/video-router.go),它自己就会把 resolution 转成 size 并调
// resolveResolution —— 2K 在那里直接 400,聚合展开根本轮不到。
//
// ── 为什么音乐那一条是 text、且 only Music3 ─────────────────────────
//
// 音乐的改写产物是三节纯文本 caption,既没有画幅(qwen_pe 存在的理由),也没有 H3 那套
// 编译事实(singlecall 存在的理由),所以 text + 内置模板就够。模板由
// DefaultEnhanceTemplate 按**引擎族声明**挑(见 service/aggregate_enhance_music.go)。
//
// 出厂只配 Music3(ACE-Step 现在**也支持**,见 service/aggregate_enhance_music_acestep.go,
// 模板按引擎族分派):同一个「文生音乐」能力标签下两者字段语义相反 —— Music3 的顶层
// prompt 是**歌词**、描述在 metadata.instructions;ACE-Step 的 prompt 是**描述**、歌词在
// metadata.lyrics。增强按引擎族决定改写哪个字段,配错引擎会写到对方不读的字段上,
// 钱花了、描述没动、不报错 —— 所以出厂默认仍只给 Music3,ACE-Step 那条由运营按需添加。

// H3-Image 用 h3_image_pe:四个 MaaS 模型中 qwen3.8-flash-fp8 的 low 档在 16 个编辑样例
// 上召回率 1.00、p50 约 45 秒,连续三轮稳定;none 档不稳定。
//
// ── H3 视频为什么带 reasoning_effort=low 与 180 秒 ─────────────────────
//
// 8 条用例(实验脚本不入库,见 service/h3v20/NOTES.md)与官方 Context-IR 逐条对照的结论:
//
//	none(关思考)  13-34 秒   首帧只写 "as shown in <Picture 1>",清点不到位,
//	                         non_diegetic_music 3/7 写 N/A
//	low            25-117 秒  逐个元素清点首帧/参考图,读得出图上的小字,
//	                         保留标记判得对(平铺夹克→attribute_transfer)
//
// 慢的那一档才是能和官方对齐的那一档。超时因此从 120 秒提到 180 秒:预算是
// **两轮共用**的,而 low 单轮实测长尾到 117 秒,120 秒会让一次重修必然超时。
// 仍未通过就静默回落 text —— 那比拿一份截断的提示词去生成强。
//
// ⚠️ **这两条只对"首次初始化"的部署生效**(见文件头:管理员保存过之后以库里的为准)。
// 现网已经跑起来的部署要拿到 reasoning_effort=low 与 180 秒,必须在系统设置里手动
// 改这两条聚合配置 —— 升级不会自动改。
const DefaultAggregateModelConfig = `[
  {
    "name": "MiniMax-H3",
    "type": "video",
    "enabled": true,
    "note": "MiniMax H3 统一入口:一个名字覆盖帧族(文生/首帧/尾帧/首尾帧)与参考族(参考图/视频/音频),按 task_type 分派给对应的 checkpoint(task_models),768P 直接交付、2K 走 RelayVSR 超分。overrides.duration 是给增强编译器的时长事实(不传时长就不编译、静默回落 text 模板),客户显式传 duration 时以客户为准。",
    "prompt_enhance": {
      "model": "qwen3.8-flash-fp8",
      "mode": "singlecall",
      "reasoning_effort": "low",
      "timeout_seconds": 180
    },
    "generate": {
      "model": "minimax-h3-fl2va",
      "task_models": {
        "t2v": "minimax-h3-fl2va",
        "i2v": "minimax-h3-fl2va",
        "l2va": "minimax-h3-fl2va",
        "flf2v": "minimax-h3-fl2va",
        "r2va": "minimax-h3-ref2va"
      },
      "overrides": {
        "size": "768P",
        "duration": 5
      }
    },
    "upscale": {
      "model": "relayvsr",
      "target_size": "2k",
      "sr_ratio": 2,
      "delivered_size": "2K"
    }
  },
  {
    "name": "minimax-h3-2k",
    "type": "video",
    "enabled": true,
    "note": "H3 的 2K 别名(等价于 MiniMax-H3,保留给已配好这个名字的集成方):一个名字覆盖帧族与参考族,按 task_type 分派。overrides.duration 同上。",
    "prompt_enhance": {
      "model": "qwen3.8-flash-fp8",
      "mode": "singlecall",
      "reasoning_effort": "low",
      "timeout_seconds": 180
    },
    "generate": {
      "model": "minimax-h3-fl2va",
      "task_models": {
        "t2v": "minimax-h3-fl2va",
        "i2v": "minimax-h3-fl2va",
        "l2va": "minimax-h3-fl2va",
        "flf2v": "minimax-h3-fl2va",
        "r2va": "minimax-h3-ref2va"
      },
      "overrides": {
        "size": "768P",
        "duration": 5
      }
    },
    "upscale": {
      "model": "relayvsr",
      "target_size": "2k",
      "sr_ratio": 2,
      "delivered_size": "2K"
    }
  },
  {
    "name": "minimax-h3-ref-2k",
    "type": "video",
    "enabled": true,
    "note": "H3 的 2K 别名(等价于 MiniMax-H3,保留给已配好这个名字的集成方):一个名字覆盖帧族与参考族,按 task_type 分派(名字里的 ref 不再限制它只出参考片)。overrides.duration 同上。",
    "prompt_enhance": {
      "model": "qwen3.8-flash-fp8",
      "mode": "singlecall",
      "reasoning_effort": "low",
      "timeout_seconds": 180
    },
    "generate": {
      "model": "minimax-h3-ref2va",
      "task_models": {
        "t2v": "minimax-h3-fl2va",
        "i2v": "minimax-h3-fl2va",
        "l2va": "minimax-h3-fl2va",
        "flf2v": "minimax-h3-fl2va",
        "r2va": "minimax-h3-ref2va"
      },
      "overrides": {
        "size": "768P",
        "duration": 5
      }
    },
    "upscale": {
      "model": "relayvsr",
      "target_size": "2k",
      "sr_ratio": 2,
      "delivered_size": "2K"
    }
  },
  {
    "name": "minimax-h3-image-enhanced",
    "type": "image",
    "enabled": true,
    "note": "MiniMax H3-Image + 官方 PE 提示词增强,自动定画幅",
    "prompt_enhance": {
      "model": "qwen3.8-flash-fp8",
      "mode": "h3_image_pe",
      "reasoning_effort": "low"
    },
    "generate": {
      "model": "minimax-h3-image"
    }
  },
  {
    "name": "minimax-music3-enhanced",
    "type": "music",
    "enabled": true,
    "note": "MiniMax-Music3 + 官方 music-caption-rewriter 口径的提示词增强:扩成三节结构化 caption(Global Metadata / Vocal Details / Arrangement)。改写 metadata.instructions,歌词(顶层 prompt)原样不动。思考刻意不开:实测 none 与 low 都是三段齐全,low 只更紧凑但慢约 1.7 倍。",
    "prompt_enhance": {
      "model": "qwen3.8-flash-fp8",
      "mode": "text"
    },
    "generate": {
      "model": "minimax-music3"
    }
  },
  {
    "name": "ace-step-enhanced",
    "type": "music",
    "enabled": true,
    "note": "ACE-Step(V1.5)+ 提示词增强:曲风简述扩成一条 dense caption(英文、单行逗号分隔、不写 BPM/调性)。改顶层 prompt;sample 模式改 metadata.sample_query;歌词原样不动。思考必须 low:none 档会写成散文段落。",
    "prompt_enhance": {
      "model": "qwen3.8-flash-fp8",
      "mode": "text",
      "reasoning_effort": "low"
    },
    "generate": {
      "model": "ace-step"
    }
  },
  {
    "name": "slide-image",
    "type": "image",
    "enabled": true,
    "note": "幻灯片整页设计稿 = MiniMax H3-Image + 官方 PE + 幻灯片附录。官方提示词逐字不动,附录(slide_design)只加三件事:禁编造上屏文案、限版式(网格/单主角/三色/轻字重)、按请求画幅构图(未指定才回落到 16:9)。客户只传内容 brief,不必自己写设计基线。",
    "prompt_enhance": {
      "model": "qwen3.8-flash-fp8",
      "mode": "h3_image_pe",
      "reasoning_effort": "low",
      "appendix": "slide_design"
    },
    "generate": {
      "model": "minimax-h3-image"
    }
  },
  {
    "name": "slide-cutout",
    "type": "image",
    "enabled": true,
    "note": "幻灯片透明素材 = Qwen-Image-2.1(qwen-image-pro)+ 官方 Qwen PE + 抠图附录。附录(slide_cutout)只加:整幅单主体、背景必须全透明、无地面与投影、画幅固定 1:1。透明底依赖上游出真 alpha:2026-12-08 已按「实验组要求透明 / 对照组不要求」两组复核并留档(产物与 sha256 见 service/slidepe/cutout_evidence.md),对照组背景不透、实验组背景透,说明该指令生效;换模型或量化版本时重跑同一脚本。",
    "prompt_enhance": {
      "model": "qwen3.8-flash-fp8",
      "mode": "qwen_pe",
      "reasoning_effort": "low",
      "appendix": "slide_cutout"
    },
    "generate": {
      "model": "qwen-image-pro"
    }
  },
  {
    "name": "slide-layers",
    "type": "image",
    "enabled": true,
    "note": "幻灯片分层分解 = Qwen-Image-Layered(design-layer-2)。**刻意不挂增强**:官方模型卡写明提示词只描述整图内容、不用于控制单层语义,改写反而把它往拆分指令上带偏。层数与画幅走请求参数(layers / size),由客户端给。",
    "generate": {
      "model": "design-layer-2"
    }
  }
]`
