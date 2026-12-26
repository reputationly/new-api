// Package nfsinput 是 gpustackplus 渠道两条链路(图片同步 relay、视频异步 task)
// 共享的 NFS 输入物化工具。见:
//   - gpustack 仓 docs/lightx2v-nfs-input-design.md(§3 路径约定 / §4 门面契约 / §5 new-api 物化)
//   - new-api 仓 docs/gpustackplus-sync-image-backpressure.md
//
// 三种到达形态统一收敛成"写字节到 NFS + 生成相对 input_ref":
//   - base64 / data-uri(JSON)      → 解码 → 写盘
//   - multipart 上传文件(form-data) → 读字节 → 写盘
//   - URL(http/https,JSON)         → new-api 下载(带 SSRF 校验)→ 写盘;下不到 → 400 skip-retry
//
// 两个 adaptor(不同 package,同名 gpustackplus)都 import 本包,唯一物化点,不重复实现。
//
// 路径约定(必须与门面 routes/videos.py 校验完全一致):
//
//	inputs/<task_type>-<sanitizedModel>/YYYY/MM/DD/<user_id>/<gid>-<field>[-<i>].<ext>
//
// 其中 <root> = MediaStorageSettings.NFSRoot()(默认 /nfs-output),
// **必须等于** gpustack lightx2v_output_root(同一块 SFS、同一绝对挂载路径)——硬不变量,
// 见 ProbeNFSInputs 启动探测。new-api 先把全部输入字节写到 <root>/<相对ref>,再 POST 提交。
package nfsinput

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/mediastore"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// Field 输入字段名(与门面 _INPUT_FIELDS 键对齐)。
type Field string

const (
	FieldImage        Field = "image"         // 条件图 / 底图(i2i 支持多图,≤MaxEditImageRefs)
	FieldLastFrame    Field = "last_frame"    // 尾帧(flf2v),单值
	FieldImageMask    Field = "image_mask"    // 蒙版(带 mask 的 edit),单值
	FieldAudio        Field = "audio"         // 音频(s2v 数字人驱动音频),单值
	FieldVoice        Field = "voice"         // TTS 参考音色(zero-shot 克隆),单值
	FieldEmotionAudio Field = "emotion_audio" // TTS 情感参考音(可选),单值
	// 以下为视频输入(SeedVR2 超分 / VACE 编辑),门面映射见 routes/videos.py _INPUT_FIELDS。
	FieldVideo        Field = "video"          // SeedVR2 源视频(sr),单值
	FieldSrcVideo     Field = "src_video"      // VACE 源视频(vace),单值
	FieldSrcMask      Field = "src_mask"       // VACE 蒙版视频(vace),单值
	FieldSrcRefImages Field = "src_ref_images" // VACE 参考图(vace R2V),支持多图 ≤MaxImageRefs
	// 以下为音乐输入(ACE-Step),门面映射见 routes/videos.py _INPUT_FIELDS。
	FieldReferenceAudio Field = "reference_audio" // ACE-Step 参考音频(cover),单值
	FieldSrcAudio       Field = "src_audio"       // ACE-Step 源音频(repaint),单值
	// 以下为 vLLM-Omni TTS 参考音输入,门面映射 ref_audio→ref_audio_path、
	// ref_audio_2→ref_audio_2_path(引擎侧再转 file:// URI 交给 speech handler)。
	FieldRefAudio  Field = "ref_audio"   // vLLM-Omni 克隆参考音(VoxCPM2/CosyVoice3/MOSS-TTSD),单值
	FieldRefAudio2 Field = "ref_audio_2" // vLLM-Omni 双人对话第二说话人参考音(MOSS-TTSD),单值
	// 以下为 vLLM-Omni SoulX-Singer SVS(歌声合成)集成 preprocess 输入,门面原样映射
	// prompt_audio/target_audio(引擎 extra_args 同名键)。AudioX 视频复用上面的 FieldVideo。
	FieldPromptAudio Field = "prompt_audio" // SoulX 音色参考人声,单值
	FieldTargetAudio Field = "target_audio" // SoulX 目标曲/伴奏,单值
)

const (
	// MaxImageRefs 非 i2i 的多图字段最多张数(与门面 _MAX_INPUT_IMAGES 对齐)。
	// 现在只剩 src_ref_images(VACE R2V 参考图)用它:引擎侧 WanVACEPipeline 在
	// vllm-omni 的 diffusion/model_metadata.py 里**没有**声明 max_multimodal_image_inputs,
	// 这条线没有可依据的能力数字,所以 i2i 放宽时它刻意留在 5。
	MaxImageRefs = 5
	// MaxEditImageRefs 图生图(i2i)底图最多张数,与门面 _TASK_INPUT_CAPS["i2i"]["image"] 对齐。
	//
	// 9 = 各 i2i 引擎里声明得最高的那个(SenseNova-U1 9;Qwen-Image-Edit-Plus 4、
	// HunyuanImage-3 3、Boogu-Image 1,见 model_metadata.py)。门面与这里都只做
	// 防显存爆的兜底,**具体哪个模型开几张是产品决策**,由运营在体验区管理里按模型配置,
	// 走 common.ImageMaxEditImagesForModel 那道护栏 —— 所以这里取的是最宽的那个值,
	// 而不是某个模型的能力。
	MaxEditImageRefs = 9
	// downloadTimeout URL 下载超时(new-api 侧,独立于 relay 长超时)。
	downloadTimeout = 30 * time.Second
)

// sanitizeModelRe 除 [A-Za-z0-9._-] 外的字符替换为 '_'(与门面 sanitize 规则一致)。
var sanitizeModelRe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// SanitizeModel 把上游模型名里非 [A-Za-z0-9._-] 的字符替换为 '_'。
func SanitizeModel(model string) string {
	s := sanitizeModelRe.ReplaceAllString(model, "_")
	if s == "" {
		return "_"
	}
	return s
}

// Materializer 一次请求内的物化上下文;所有输入落到同一 <task_type>/日期/<user_id>/<gid> 前缀下。
type Materializer struct {
	root      string // NFSRoot(去尾斜杠)
	taskType  string // t2i|i2i|t2v|i2v|flf2v|s2v
	model     string // sanitized model
	userID    string // new-api 终端用户 id(= 提交体 user_id;门面校验 parent_dir_name == user_id)
	gid       string // 唯一 input-group id(PublicTaskID 或新 uuid)
	dateParts string // YYYY/MM/DD(UTC)

	refs        map[Field][]string // 已生成的相对 ref,按 field 归组
	written     []string           // 已写盘的绝对路径,供失败时回滚(§N2 复审)
	maxBytes    int64              // 单文件字节上限(0=不限;用于参考音大小兜底,防直连绕过前端限制)
	maxAudioSec float64            // 音频字段时长上限(秒;0=不限),与 maxBytes 正交,见 addBytesExt
	// truncateAudioOverMax 为 true 时,音频超过 maxAudioSec 不再拒绝,而是截成 maxAudioSec
	// 秒的 WAV(当前只给 Realita s2v 开启;其他音频上限维持原有拒绝语义)。
	truncateAudioOverMax bool
}

// SetMaxBytes 设置单文件字节上限(0=不限)。返回自身便于链式。
func (m *Materializer) SetMaxBytes(n int64) *Materializer {
	m.maxBytes = n
	return m
}

// SetMaxAudioSeconds 设置音频字段的时长上限(秒;0=不限)。返回自身便于链式。
// 与 SetMaxBytes 是两个正交的轴:体积上限管不住时长(1 MB 的 mp3 可能有 60 秒)。
func (m *Materializer) SetMaxAudioSeconds(n float64) *Materializer {
	m.maxAudioSec = n
	return m
}

// SetTruncateAudioOverMax 开启"超出 maxAudioSec 就截断"的语义。
func (m *Materializer) SetTruncateAudioOverMax(truncate bool) *Materializer {
	m.truncateAudioOverMax = truncate
	return m
}

// NewMaterializer 构造物化上下文。userID / gid 不得为空;gid 传 info.PublicTaskID,空则由调用方传新 uuid。
// taskType 也过一次 sanitize:它可能来自 metadata,含 '/'、'..' 时会让写盘路径逃出
// <root>/inputs(门面校验在 new-api 写盘之后,救不了写盘侧),故与 model 同规则收敛。
func NewMaterializer(taskType, model, userID, gid string) *Materializer {
	now := time.Now().UTC()
	return &Materializer{
		root:      system_setting.GetMediaStorageSettings().NFSRoot(),
		taskType:  SanitizeModel(taskType),
		model:     SanitizeModel(model),
		userID:    userID,
		gid:       gid,
		dateParts: fmt.Sprintf("%04d/%02d/%02d", now.Year(), int(now.Month()), now.Day()),
		refs:      make(map[Field][]string),
	}
}

// relRef 按 §3 约定拼相对路径;多值 image 带 -<i> 后缀,单值字段无后缀。
func (m *Materializer) relRef(field Field, index int, multi bool, ext string) string {
	name := fmt.Sprintf("%s-%s", m.gid, field)
	if multi {
		name = fmt.Sprintf("%s-%s-%d", m.gid, field, index)
	}
	dir := fmt.Sprintf("inputs/%s-%s/%s/%s", m.taskType, m.model, m.dateParts, m.userID)
	return dir + "/" + name + ext
}

// writeBytes 把字节写到 <root>/<ref>,自建父目录;记录已写盘绝对路径供回滚。
func (m *Materializer) writeBytes(ref string, data []byte) error {
	abs := filepath.Join(m.root, filepath.FromSlash(ref))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return fmt.Errorf("创建 NFS 输入目录失败: %w", err)
	}
	if err := os.WriteFile(abs, data, 0o644); err != nil {
		return fmt.Errorf("写 NFS 输入文件失败: %w", err)
	}
	m.written = append(m.written, abs)
	return nil
}

// Cleanup best-effort 删除本次已写盘的输入文件(§N2 复审):多输入请求中某一路
// 物化失败时,调用方在返回 400 前调用它,避免把已写的前几张留成孤儿(janitor 的
// TTL 仍是最终兜底,这里只是即时回滚,更干净)。
func (m *Materializer) Cleanup() {
	for _, p := range m.written {
		_ = os.Remove(p)
	}
	m.written = nil
}

// extForField 默认扩展名:视频类(sr 源视频 / VACE src_video·src_mask).mp4,
// 音频类(s2v audio / TTS voice / 情感音).wav,其余(image / VACE 参考图).png。
func extForField(field Field) string {
	switch {
	case isVideoField(field):
		return ".mp4"
	case isAudioField(field):
		return ".wav"
	default:
		return ".png"
	}
}

// —— 字段媒体类别:extForField / magicOK / extFromMagic 三处都要按类别分流,名单收敛在这里,
// 免得同一组字段在多处各写一份、日后加字段时漏掉某处。

func isImageField(field Field) bool {
	switch field {
	case FieldImage, FieldLastFrame, FieldImageMask, FieldSrcRefImages:
		return true
	}
	return false
}

func isVideoField(field Field) bool {
	switch field {
	case FieldVideo, FieldSrcVideo, FieldSrcMask:
		return true
	}
	return false
}

// audioExtFromMagic 按文件头识别音频容器,返回 GetAudioDuration 认得的扩展名;认不出返回 ""。
// 与 isAudioBytes 用同一组签名(顺序一致),两者必须同步维护。
//
// 两个调用方,取舍不同,见各自注释:checkAudioDuration 一律以它为准(安全闸,声明可伪造),
// extFromMagic 只拿它兜底(文件命名,已知声明更准)。
//
// 这里刻意不收口到 allowedRefExts:.aac 不在那份白名单里,但 GetAudioDuration 认它,
// 少了这一支,合法的 ADTS AAC 会解不出时长、进而被 checkAudioDuration 判成内容不符而拒。
// 收口只发生在 extFromMagic(文件命名)那一侧,别把它挪到这里来。
//
// 本函数的签名集合必须与 isAudioBytes 逐条对齐,且每个返回值都要是 GetAudioDuration
// 支持的扩展名 —— checkAudioDuration「解析失败即拒」正是建立在这条不变量上:magicOK
// 放行的音频,这里一定认得容器、一定有对应解析器,于是解析失败只可能是内容不符。
// 两边漂移会让某个合法格式变成「认不出→解析失败→被拒」。见 TestAudioMagicListsAligned。
func audioExtFromMagic(b []byte) string {
	switch {
	case magicHasAt(b, 0, "RIFF") && magicHasAt(b, 8, "WAVE"):
		return ".wav"
	case magicHasAt(b, 0, "ID3"):
		return ".mp3"
	case len(b) >= 2 && b[0] == 0xFF && (b[1]&0xE0) == 0xE0:
		// MPEG 帧同步。layer 位(byte1 的 bit2-1)为 00 是 ADTS AAC,01 才是 Layer III(mp3);
		// isAudioBytes 把这两种混在一条判断里,这里要分开——它们走不同的解析器。
		if b[1]&0x06 == 0 {
			return ".aac"
		}
		return ".mp3"
	case magicHasAt(b, 0, "OggS"):
		return ".ogg"
	case magicHasAt(b, 0, "fLaC"):
		return ".flac"
	case magicHasAt(b, 4, "ftyp"):
		return ".m4a"
	}
	return ""
}

// AudioExtFromMagic 导出 audioExtFromMagic 给「回写响应头」这类场景用(见
// gpustackplus/speech.go 的 speechContentType)。
//
// 为什么需要它:产物容器以前是拿 NFS 文件的扩展名反推的,而扩展名由门面按 task_type
// 硬编码(音频固定 .wav)。一旦引擎按 response_format 出了 mp3,扩展名和字节就不一致,
// 客户端会拿到「mp3 字节 + audio/wav 头」。以字节为准可以整类消灭这个错误 ——
// 扩展名退化成兜底,而不是权威。
func AudioExtFromMagic(b []byte) string { return audioExtFromMagic(b) }

// isAudioField 判断字段是否属于音频类。与 extForField 共用同一份名单,避免两处漂移。
func isAudioField(field Field) bool {
	switch field {
	case FieldAudio, FieldVoice, FieldEmotionAudio, FieldReferenceAudio, FieldSrcAudio,
		FieldRefAudio, FieldRefAudio2, FieldPromptAudio, FieldTargetAudio:
		return true
	}
	return false
}

// extForData 从 data-uri 的 MIME 推导真实扩展名(保留上传的实际格式,如 .mp3/.mov/.jpg)。
// 无法识别或非 data-uri 时返回 "",由调用方回退到字段默认扩展名(extForField)。白名单
// 输出,不引入任意后缀。
//
// —— 关于 NFS 输入文件扩展名的作用,一次性说清,本包其余几处都引用这里 ——
//
// 本包早前的注释声称「后缀错了会误导下游按扩展名识别容器的引擎」。**这个说法不成立**,
// 2026-08 逐仓核对过:
//
//   - 引擎全部按内容解码,没有任何按后缀分发的逻辑:
//     音频 LightX2V/lightx2v/utils/audio_io.py load_audio_file → torchaudio.load()
//     (torchcodec/FFmpeg),退化到 soundfile.read()(libsndfile);
//     图片 Bernini/bernini/data_utils.py → PIL.Image.open();
//     视频 LightX2V → cv2.VideoCapture() / PyAV av.open()。
//   - 门面也不看:gpustack/routes/videos.py 的 _validate_input_ref 只校验相对路径、越界、
//     租户绑定与文件存在,无扩展名校验;_resolve_input_refs 更是把 _INPUT_FIELDS 里声明的
//     ext 直接丢弃(`for field, (engine_field, _ext) := range ...`)。
//   - 反证:门面自己的管理端上传路径 _persist_upload_files 按字段写死后缀(audio 一律
//     .wav),完全不看上传内容。若引擎真按后缀认容器,那条路早就坏了。
//
// 所以扩展名对功能没有影响。保留真实后缀的价值只剩一条:运维在 NFS 上翻输入文件时,
// 名字不骗人、便于排查。这条价值不大但也不为零,故保留现有推导;但**不要再基于「引擎需要
// 正确后缀」去扩大改动范围**——那是一个已被证伪的前提,它曾经导致过一次不必要的行为变更。
func extForData(raw string) string {
	if !strings.HasPrefix(raw, "data:") {
		return ""
	}
	end := strings.IndexAny(raw, ";,")
	if end <= len("data:") {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(raw[len("data:"):end])) {
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/mp4", "audio/x-m4a", "audio/aac":
		return ".m4a"
	case "audio/ogg", "audio/opus":
		return ".ogg"
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "video/webm":
		return ".webm"
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	}
	return ""
}

// —— 文件头(magic-bytes)嗅探:按 field 的媒体类别校验上传内容,挡住"改后缀"(如把
// .txt/.jpg 改成 .mp4 上传)。只看头几个字节,识别常见容器即可;通不过即拒。内容按容器
// 解码是引擎的事,这里只做廉价前置过滤,省掉一次白派发。

func magicHasPrefix(b []byte, sig ...byte) bool {
	if len(b) < len(sig) {
		return false
	}
	for i, c := range sig {
		if b[i] != c {
			return false
		}
	}
	return true
}

func magicHasAt(b []byte, off int, s string) bool {
	return len(b) >= off+len(s) && string(b[off:off+len(s)]) == s
}

func isImageBytes(b []byte) bool {
	return magicHasPrefix(b, 0x89, 0x50, 0x4E, 0x47) || // png
		magicHasPrefix(b, 0xFF, 0xD8, 0xFF) || // jpg
		(magicHasAt(b, 0, "RIFF") && magicHasAt(b, 8, "WEBP")) || // webp
		magicHasAt(b, 0, "GIF8") // gif
}

func isVideoBytes(b []byte) bool {
	return magicHasAt(b, 4, "ftyp") || // mp4/mov/m4v(ISO BMFF)
		magicHasPrefix(b, 0x1A, 0x45, 0xDF, 0xA3) || // webm/mkv(EBML)
		(magicHasAt(b, 0, "RIFF") && magicHasAt(b, 8, "AVI ")) || // avi
		magicHasAt(b, 0, "FLV") || // flv
		magicHasPrefix(b, 0x00, 0x00, 0x01, 0xBA) || // mpeg-ps
		magicHasPrefix(b, 0x00, 0x00, 0x01, 0xB3) // mpeg-es
}

func isAudioBytes(b []byte) bool {
	return (magicHasAt(b, 0, "RIFF") && magicHasAt(b, 8, "WAVE")) || // wav
		magicHasAt(b, 0, "ID3") || // mp3(带 ID3 标签)
		(len(b) >= 2 && b[0] == 0xFF && (b[1]&0xE0) == 0xE0) || // mp3/aac 帧同步
		magicHasAt(b, 0, "OggS") || // ogg/opus
		magicHasAt(b, 0, "fLaC") || // flac
		magicHasAt(b, 4, "ftyp") // m4a/aac(ISO 容器)
}

// magicOK 校验 data 的文件头是否匹配 field 的媒体类别。未知 field 放行。
func magicOK(field Field, data []byte) bool {
	switch {
	case isImageField(field):
		return isImageBytes(data)
	case isAudioField(field):
		return isAudioBytes(data)
	case isVideoField(field):
		return isVideoBytes(data)
	}
	return true
}

// extFromMagic 按文件头推导真实扩展名;认不出返回 ""(交由 extForField 落类别默认值)。
//
// 只在调用方没给出 ext 时用:URL 下载 / multipart 上传 / 裸 base64 三条路都不带 ext,
// 此前一律落到 extForField 的类别默认值,于是 URL 传进来的 mp3 被存成 .wav、webm 被存成
// .mp4。**这纯粹是可读性问题,不影响功能**——扩展名对下游解码没有作用,依据见 extForData
// 注释里那段核对记录。别再给这个函数安上「引擎需要正确后缀」的理由。
//
// 反过来,data-uri 的 MIME 与任务引用给出的 ext 不覆盖:它们能表达 magic 分不出的差异
// (最典型是 mov 与 mp4 同为 ISO BMFF),拿 magic 去盖只会让文件名更不准。
//
// 注意这与 checkAudioDuration 的取舍不同:那里是安全闸,声明由客户端控制、可伪造,所以
// 一律以文件头为准;这里是文件命名,已知的声明更准,magic 只做兜底。
//
// 出口收口到 allowedRefExts,与 refMediaExt 共用同一份名单(见 taskref.go「白名单输出,
// 不把任意后缀带进 NFS 输入文件名」)。magic 认得的容器比白名单宽——ADTS AAC / avi / flv /
// mpg / gif 都能识别——收口的理由不是「后缀错了下游会拒」(已证伪),而是:本函数只是给
// 文件名补个可读性,没必要为此把 NFS 上出现的后缀集合扩大到别的路径从未产出过的值。
// 收口后它的产出必定落在 extForData / taskref 本就会产出的集合里,新增变量为零。
func extFromMagic(field Field, data []byte) string {
	var ext string
	switch {
	case isImageField(field):
		ext = imageExtFromMagic(data)
	case isAudioField(field):
		ext = audioExtFromMagic(data)
	case isVideoField(field):
		ext = videoExtFromMagic(data)
	}
	if !allowedRefExts[ext] {
		return ""
	}
	return ext
}

func imageExtFromMagic(b []byte) string {
	switch {
	case magicHasPrefix(b, 0x89, 0x50, 0x4E, 0x47):
		return ".png"
	case magicHasPrefix(b, 0xFF, 0xD8, 0xFF):
		return ".jpg"
	case magicHasAt(b, 0, "RIFF") && magicHasAt(b, 8, "WEBP"):
		return ".webp"
	case magicHasAt(b, 0, "GIF8"):
		return ".gif"
	}
	return ""
}

func videoExtFromMagic(b []byte) string {
	switch {
	case magicHasAt(b, 4, "ftyp"):
		// ISO BMFF:mp4 / mov / m4v 共用 ftyp,只有 brand 分得开。认得 "qt  " 报 .mov,
		// 其余一律 .mp4 —— 与既有默认一致,分不出时不猜。
		if magicHasAt(b, 8, "qt  ") {
			return ".mov"
		}
		return ".mp4"
	case magicHasPrefix(b, 0x1A, 0x45, 0xDF, 0xA3):
		return ".webm"
	case magicHasAt(b, 0, "RIFF") && magicHasAt(b, 8, "AVI "):
		return ".avi"
	case magicHasAt(b, 0, "FLV"):
		return ".flv"
	case magicHasPrefix(b, 0x00, 0x00, 0x01, 0xBA), magicHasPrefix(b, 0x00, 0x00, 0x01, 0xB3):
		return ".mpg"
	}
	return ""
}

// AddBytes 直接写一段字节(multipart 上传文件字节走这里),用字段默认扩展名。
func (m *Materializer) AddBytes(field Field, index int, multi bool, data []byte) error {
	return m.addBytesExt(field, index, multi, data, "")
}

// addBytesExt 写字节,ext 为空时回退字段默认扩展名。
func (m *Materializer) addBytesExt(field Field, index int, multi bool, data []byte, ext string) error {
	if len(data) == 0 {
		return fmt.Errorf("输入 %s 字节为空", field)
	}
	if m.maxBytes > 0 && int64(len(data)) > m.maxBytes {
		return fmt.Errorf("输入 %s 超过大小上限 %d MB", field, m.maxBytes/1024/1024)
	}
	// 文件头校验:挡住改后缀的非媒体文件(如 .txt 改 .mp4)。内容能否被容器解码交给引擎,
	// 这里只做廉价前置过滤,省一次白派发。
	if !magicOK(field, data) {
		return fmt.Errorf("输入 %s 不是有效的媒体文件(文件头校验未通过,请勿改后缀上传)", field)
	}
	// 扩展名优先级:调用方给的已知值(data-uri MIME / 任务引用)> 文件头推导 > 字段默认。
	// 中间这层是给不带 ext 的三条路(URL 下载 / multipart / 裸 base64)补真实容器用的。
	if ext == "" {
		ext = extFromMagic(field, data)
	}
	if ext == "" {
		ext = extForField(field)
	}
	if m.truncateAudioOverMax && m.maxAudioSec > 0 && isAudioField(field) {
		var err error
		data, ext, err = m.truncateAudio(field, data, ext)
		if err != nil {
			return err
		}
	} else if err := m.checkAudioDuration(field, data); err != nil {
		return err
	}
	ref := m.relRef(field, index, multi, ext)
	if err := m.writeBytes(ref, data); err != nil {
		return err
	}
	m.refs[field] = append(m.refs[field], ref)
	return nil
}

// AudioDurationToleranceSec 音频时长闸的容差(秒)。音频文件的真实时长几乎从不是整数
// ——编码器帧对齐、mp3 的 encoder delay/padding 都会让"一分钟"变成 60.024 秒这样的值。
// 配 maxAudioSec=60 时卡死 60.000 会把用户眼里合法的一分钟音频拒掉,而错误信息四舍五入
// 后还长这样:"时长 60.0 秒,超过上限 60 秒",读起来像我们的 bug。
//
// 放宽 1 秒是安全的:本闸门要拦的是"传了三分钟音频"这类会 OOM / 长时间占卡的输入,
// 差零点几秒不会多占资源。
//
// 导出是因为它同时定义了「实际可接受的音频上限」:数字人(s2v)下发给引擎的
// video_duration 必须用同一个阈值(见 gpustackplus/adaptor.go),否则这边放行到 61 秒、
// 那边只许生成 60 秒,被放行的那一截会被引擎截掉——s2v 是嘴型对齐音频,截掉末尾就是
// "最后一个字没说完",比画面早结束显眼得多。
const AudioDurationToleranceSec = 1.0

// checkAudioDuration 音频时长闸:超过上限(含 AudioDurationToleranceSec 容差)即拒;
// 未配上限或非音频字段直接放行。
// 与 maxBytes 正交——体积挡不住时长,1 MB 的 mp3 可能有 60 秒。
//
// 真正在意这条的是数字人(s2v):它的输出时长 = min(驱动音频时长, video_duration,
// 参考视频时长),引擎不读 target_video_length。音频越长生成越久,过长会 OOM 或长时间
// 占卡。这里在写盘之前拦,调用方 Cleanup 能把同批已写的输入一并回滚,不留孤儿文件、
// 不占卡、不扣费。同一个 maxAudioSec 也会作为 video_duration 下发给引擎(见
// gpustackplus/adaptor.go 的 s2v 分支),两头同源,不会一边放行一边被截断。
//
// 容器一律按文件头现场判定(audioExtFromMagic),不看调用方传进来的 ext —— 那个值在多数
// 路径上要么为空、要么由客户端声明,信它等于给出一条绕过时长闸的路。
//
// 解析失败即拒,不放行。依据是一条不变量:audioExtFromMagic 的签名集合与 isAudioBytes
// 逐条对齐,且它返回的每个扩展名 GetAudioDuration 都支持(见该函数注释)。所以能走到这里
// 的字节——已过 magicOK——容器必定认得、解析器必定存在,此时解析失败只可能是内容不是它
// 自称的那个容器:要么残缺,要么是伪装文件头的 polyglot(前 12 字节写成 RIFF/WAVE、后面
// 塞任意载荷,能过只看头几个字节的 magicOK)。这类输入本就该拒,顺带把 magicOK 挡不住的
// 那部分伪装收掉,等于给内容校验补了一层真解码。
//
// 代价是本闸只在配了 maxAudioSec 时才生效,且只覆盖音频字段——图片/视频没有对应的解码
// 验证。所以这是加固,不是通用防线,别当成全类别的内容校验。
func (m *Materializer) checkAudioDuration(field Field, data []byte) error {
	if m.maxAudioSec <= 0 || !isAudioField(field) {
		return nil
	}
	probeExt := audioExtFromMagic(data)
	if probeExt == "" {
		// magicOK 已放行却认不出容器 = 两份签名名单漂移了,是本方的 bug,不该让用户的
		// 合法音频替它买单。记日志放行,漂移本身由 TestAudioMagicListsAligned 挡在 CI。
		common.SysLog(fmt.Sprintf("nfsinput: magicOK 放行但 audioExtFromMagic 认不出容器,跳过时长校验 field=%s(签名名单可能与 isAudioBytes 漂移)", field))
		return nil
	}
	// ctx 参数在 common.GetAudioDuration 里没有被使用(只出现在签名上),故不把 ctx 一路
	// 透进 AddBytes——那会改动多处公开调用点,换不来任何实际行为。
	sec, err := common.GetAudioDuration(context.Background(), bytes.NewReader(data), probeExt)
	if err != nil {
		return fmt.Errorf("输入 %s 的文件头声称是 %s,但内容无法按该容器解析(文件残缺或与文件头不符): %w", field, probeExt, err)
	}
	if sec > m.maxAudioSec+AudioDurationToleranceSec {
		return fmt.Errorf("输入 %s 时长 %.2f 秒,超过上限 %.0f 秒", field, sec, m.maxAudioSec)
	}
	return nil
}

// AddString 处理一个字符串输入:data-uri / 裸 base64 → 解码写;http(s) URL → 下载写;
// task:<task_id> → 引用同用户已成功任务的产物(NFS 直读优先,OBS 退化,见 taskref.go)。
func (m *Materializer) AddString(ctx context.Context, field Field, index int, multi bool, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("输入 %s 为空字符串", field)
	}
	if strings.HasPrefix(raw, TaskRefScheme) {
		data, ext, err := m.resolveTaskRef(ctx, raw)
		if err != nil {
			return fmt.Errorf("输入 %s 解析任务引用失败: %w", field, err)
		}
		// 保留产物真实扩展名(如 ACE-Step .mp3),ext 为空回退字段默认。只为 NFS 上文件名不
		// 骗人;扩展名不影响下游解码,见 extForData 注释里的核对记录。
		return m.addBytesExt(field, index, multi, data, ext)
	}
	// —— 自家 NFS 绝对路径(见 ownurl.go resolveOwnNFSPath)——
	//
	// 聚合流水线的超分段自调用走这条:生成段产物此刻只在 NFS 上,既没落 OBS、
	// 任务也还没到 SUCCESS,task: 与 URL 两条路都用不了。
	//
	// 归属不过关时**不回退**,直接报错:与 http(s) 那条不同,那边回退去下载是条
	// 今天就通的路(签名 URL 自带凭证),而这里没有任何别的解释 —— 一个绝对路径
	// 只可能是想读 NFS,悄悄落到 base64 分支只会得到
	// 「illegal base64 data at input byte N」这种与真实原因毫无关系的报错。
	if IsOwnNFSPath(raw, m.root) {
		src, ok := m.resolveOwnNFSPath(raw)
		if !ok {
			return fmt.Errorf("输入 %s 不是当前用户在共享存储上的产物路径", field)
		}
		if limit := effectiveSizeLimit(m.maxBytes); limit > 0 && src.size > limit {
			return fmt.Errorf("输入 %s 超过大小上限 %d MB", field, limit/1024/1024)
		}
		// 与 OBS 快路径同一条规矩:读得到才零拷贝,读不到退回本地直读。
		if m.canZeroCopy(field) {
			if head, pErr := peekHead(src.abs, magicPeekBytes); pErr == nil {
				return m.addOwnSourceRef(field, src, head)
			}
		}
		data, rErr := os.ReadFile(src.abs)
		if rErr != nil {
			return fmt.Errorf("输入 %s 读取失败: %w", field, rErr)
		}
		return m.addBytesExt(field, index, multi, data, refMediaExt(src.key))
	}

	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		// —— 自家产物 URL 快路径(见 ownurl.go)——
		// 客户端把我们上一步返回的产物 URL 原样传回来时,那份字节已经在同一块 NFS 上,
		// 没必要出网再拉一遍。任何一步不成立都会落到下面的下载路径,行为与改造前一致。
		//
		// 代理 URL 转成 task: 后重入本函数:只会落到上面的 TaskRefScheme 分支,不会再回到
		// 这里,故至多递归一层。
		if id := ownProxyTaskID(raw); id != "" {
			return m.AddString(ctx, field, index, multi, TaskRefScheme+id)
		}
		if src, ok := m.resolveOwnOBSURL(raw); ok {
			// 尺寸闸提到两级快路径之前:超限是硬错误,不该回退去下载同一份字节再被拒一次。
			if limit := effectiveSizeLimit(m.maxBytes); limit > 0 && src.size > limit {
				return fmt.Errorf("输入 %s 超过大小上限 %d MB", field, limit/1024/1024)
			}
			// 两级快路径都遵循同一条规矩:**读得到才用,读不到就落回下载**。
			// resolveOwnOBSURL 的 os.Stat 与这里的实际打开之间有窗口(janitor 正好清掉 day
			// dir),NFS 也可能瞬时 ESTALE/抖动;这类失败下 OBS 上的对象通常还在——NFS 的
			// janitor TTL 与 OBS 桶生命周期是两套独立策略,"NFS 没了 OBS 还在"正是 taskref
			// 整条退化链的前提。所以读失败必须回退,不能变成 400。
			//
			// src.abs 已在 resolveOwnOBSURL 里过完 ValidateNFSPath,这里不再重复校验——它
			// 返回的是 symlink 解析后的路径,拿去和未解析的 root 比前缀反而会在 root 自身是
			// symlink 时误判。
			if m.canZeroCopy(field) {
				if head, pErr := peekHead(src.abs, magicPeekBytes); pErr == nil {
					return m.addOwnSourceRef(field, src, head)
				}
			} else if data, rErr := os.ReadFile(src.abs); rErr == nil {
				return m.addBytesExt(field, index, multi, data, refMediaExt(src.key))
			}
		}
		// 自家 OBS host 授信。不放行的话,本网关自己产出、自己落盘的对象反而进不来:
		// 从 VPC 内访问 OBS 时 <bucket>.<endpoint> 解析到的是云厂商内网服务端点,例如华为云
		// 给的是 100.125.x.x —— 落在 100.64.0.0/10 (CGNAT),被 isPrivateIP 判为私网直接拒
		// (见 common/ssrf_protection.go privateIPv4Nets)。注意 Go 标准库的 net.IP.IsPrivate()
		// 不含该段,是本项目按 IANA 特殊用途注册表补全的名单才盖到,别照标准库的直觉判断。
		//
		// 与 taskref.go 那三处传 trusted 有一个关键区别,别当成同一回事:那边的 URL 来自
		// 库里已校验归属+已成功的任务记录、或服务端当场 Sign 出来的,用户控制不了;这里的
		// raw 是请求体里的任意字符串。所以这是一次有意的信任边界扩张,不是补齐对称性。
		// 扩张范围已被 OwnOBSHost() 限死:精确全等匹配单个 <bucket>.<endpoint> host
		// (不含裸 endpoint,避免放行该 endpoint 上的其它桶/列举),媒体存储一关即失效;
		// 且只放松「该 host 解析到私网」这一条,scheme/端口/域名与 IP 黑白名单仍全部强制。
		var trusted []string
		if h := mediastore.OwnOBSHost(); h != "" {
			trusted = append(trusted, h)
		}
		data, err := downloadURL(ctx, raw, m.maxBytes, trusted...)
		if err != nil {
			return err
		}
		return m.AddBytes(field, index, multi, data)
	}
	// data-uri 或裸 base64。data-uri 时保留 MIME 推导的真实扩展名。
	ext := extForData(raw)
	b64 := raw
	if strings.HasPrefix(raw, "data:") {
		if i := strings.Index(raw, ","); i >= 0 {
			b64 = raw[i+1:]
		}
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return fmt.Errorf("输入 %s 既非 http(s) URL 也非合法 base64/data-uri: %w", field, err)
	}
	return m.addBytesExt(field, index, multi, data, ext)
}

// AddMultipartFile 读 multipart 上传文件字节并写盘。
func (m *Materializer) AddMultipartFile(field Field, index int, multi bool, fh *multipart.FileHeader) error {
	f, err := fh.Open()
	if err != nil {
		return fmt.Errorf("打开上传文件失败: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return fmt.Errorf("读取上传文件失败: %w", err)
	}
	return m.AddBytes(field, index, multi, data)
}

// Refs 返回 input_refs(field → 相对路径数组)。用于放进提交体的 "input_refs" 字段。
// 空则返回 nil(t2i/t2v 无输入,整机制不触发)。
func (m *Materializer) Refs() map[string][]string {
	if len(m.refs) == 0 {
		return nil
	}
	out := make(map[string][]string, len(m.refs))
	for k, v := range m.refs {
		out[string(k)] = v
	}
	return out
}

// downloadURL 带 SSRF 校验地下载一个远程 URL 到字节(复用项目统一 fetch 设置 + OBS host 白名单)。
// new-api 够不到(SSRF 拒绝 / 网络失败 / 非 2xx)→ 返回错误,调用方转 400 skip-retry,不提交任务。
// capBytes 为调用方的 per-file 上限(0=不限);实际下载上限取它与全局 MaxObjectSizeMB 的较小正值,
// 用 io.LimitReader 边下边限,避免超限 URL 被整块拉进内存后才拒(§per-model 护栏对 URL 生效)。
// trustedHosts 为额外授信的私网 host(如自家 OBS,task: 引用退化下载时传入,与
// controller/video_proxy.go 的 OwnOBSHost 放行同精神);仅放松私网解析这一条,scheme/端口仍强制。
func downloadURL(ctx context.Context, rawURL string, capBytes int64, trustedHosts ...string) ([]byte, error) {
	return downloadURLWithHeader(ctx, rawURL, capBytes, nil, "", trustedHosts...)
}

// downloadURLWithHeader 同 downloadURL,附加请求头(如取上游渠道产物需要的
// Authorization: Bearer <channel-key>,见 ResolveTaskRefBytes 的代理 URL 分支)与可选
// 渠道代理(proxy 为空则直连;非空复用渠道配置的代理 transport,与 VideoProxy 一致)。
func downloadURLWithHeader(ctx context.Context, rawURL string, capBytes int64, header http.Header, proxy string, trustedHosts ...string) ([]byte, error) {
	s := system_setting.GetMediaStorageSettings()
	fs := system_setting.GetFetchSetting()
	if err := common.ValidateURLWithFetchSetting(rawURL,
		fs.EnableSSRFProtection, fs.AllowPrivateIp, fs.DomainFilterMode, fs.IpFilterMode,
		fs.DomainList, fs.IpList, fs.AllowedPorts, fs.ApplyIPFilterForDomain, trustedHosts...); err != nil {
		return nil, fmt.Errorf("输入 URL 被安全策略拒绝: %w", err)
	}
	// 可选 host 白名单(与 OBS 上游下载共用配置);留空即不额外限制。授信 host 一并放行。
	if hosts := s.AllowedUpstreamHosts(); len(hosts) > 0 {
		if err := hostAllowed(rawURL, append(append([]string{}, hosts...), trustedHosts...)); err != nil {
			return nil, err
		}
	}

	// 禁止自动跟随重定向:SSRF/白名单只校验了原始 URL,若跟随 3xx 跳到内网地址
	// (如 169.254.169.254 云元数据)就绕过了校验。返回 ErrUseLastResponse 让 client
	// 不跟随,3xx 会被下面的状态码检查当作下载失败 → 400 skip-retry。
	client := &http.Client{
		Timeout: downloadTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	// 复用渠道配置的代理 transport(如 OpenAI/Sora 需科学上网),但保留自己的
	// CheckRedirect(防 SSRF 重定向)与 Timeout,不改动 service 缓存的共享 client。
	if proxy != "" {
		pc, perr := service.GetHttpClientWithProxy(proxy)
		if perr != nil {
			return nil, fmt.Errorf("构造代理下载客户端失败: %w", perr)
		}
		client.Transport = pc.Transport
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("构造下载请求失败: %w", err)
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载输入 URL 失败(new-api 够不到): %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载输入 URL 失败: 上游返回 %d", resp.StatusCode)
	}
	// 实际上限 = 全局 MaxObjectSizeMB 与 per-file capBytes 的较小正值(0=不限)。
	limit := int64(s.MaxObjectSizeMB) * 1024 * 1024
	if capBytes > 0 && (limit <= 0 || capBytes < limit) {
		limit = capBytes
	}
	var reader io.Reader = resp.Body
	if limit > 0 {
		reader = io.LimitReader(resp.Body, limit+1)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("读取下载内容失败: %w", err)
	}
	if limit > 0 && int64(len(data)) > limit {
		return nil, fmt.Errorf("输入 URL 内容超过大小上限 %d MB", limit/1024/1024)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("下载输入 URL 得到空内容")
	}
	return data, nil
}

// hostAllowed 简单 host 白名单(精确或 .suffix 子域匹配)。
func hostAllowed(rawURL string, hosts []string) error {
	i := strings.Index(rawURL, "://")
	rest := rawURL
	if i >= 0 {
		rest = rawURL[i+3:]
	}
	if j := strings.IndexAny(rest, "/?#"); j >= 0 {
		rest = rest[:j]
	}
	host := rest
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	if c := strings.LastIndex(host, ":"); c >= 0 {
		host = host[:c]
	}
	host = strings.ToLower(strings.TrimSpace(host))
	for _, h := range hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" {
			continue
		}
		if host == h || strings.HasSuffix(host, "."+h) {
			return nil
		}
	}
	return fmt.Errorf("输入 URL host %q 不在允许列表内", host)
}

// ProbeNFSInputs 启动探测:<root>/inputs/ 可创建 + 可写 + 可读(写临时探针 → 读回 → 删)。
// 失败返回错误,调用方应 fatal + 打清日志:NFS 未挂载 / 不可写 / root 与 gpustack output_root 不一致。
// 成功时把解析出的 root 打进日志,便于人工核对两侧一致(硬不变量:new-api NFSRoot == gpustack lightx2v_output_root)。
func ProbeNFSInputs() error {
	root := system_setting.GetMediaStorageSettings().NFSRoot()
	inputsDir := filepath.Join(root, "inputs")
	if err := os.MkdirAll(inputsDir, 0o755); err != nil {
		return fmt.Errorf("NFS 输入目录不可创建(NFS 未挂载/不可写?root=%s): %w", root, err)
	}
	probe := filepath.Join(inputsDir, fmt.Sprintf(".nfs_probe_%d_%s", time.Now().UnixNano(), common.GetUUID()))
	want := []byte("nfs-probe")
	if err := os.WriteFile(probe, want, 0o644); err != nil {
		return fmt.Errorf("NFS 输入目录不可写(root=%s): %w", root, err)
	}
	defer os.Remove(probe)
	got, err := os.ReadFile(probe)
	if err != nil {
		return fmt.Errorf("NFS 输入探针不可读(root=%s): %w", root, err)
	}
	if string(got) != string(want) {
		return fmt.Errorf("NFS 输入探针读回内容不一致(root=%s):可能挂载异常", root)
	}
	return nil
}
