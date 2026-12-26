package nfsinput

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// truncateAudio 按 maxAudioSec 截断驱动音频,返回转码后的 WAV 字节。
//
// 当前只有 Realita s2v 会开启该路径(见 gpustackplus.TaskAdaptor 的
// newVideoMaterializer)。ffmpeg 已在 new-api 镜像中(同样用于视频审核抽帧);
// 选择的容器是 PCM WAV,Realita 的 load_audio 会自行重采样到 32kHz。
func (m *Materializer) truncateAudio(field Field, data []byte, ext string) ([]byte, string, error) {
	probeExt := audioExtFromMagic(data)
	if probeExt == "" {
		// 与 checkAudioDuration 相同:magicOK 已放行却认不出容器,记日志放行,不把
		// 自身的签名名单漂移让用户买单。
		common.SysLog(fmt.Sprintf("nfsinput: magicOK 放行但 audioExtFromMagic 认不出容器,跳过截断 field=%s", field))
		return data, ext, nil
	}
	sec, err := common.GetAudioDuration(context.Background(), bytes.NewReader(data), probeExt)
	if err != nil {
		return nil, "", fmt.Errorf("输入 %s 的文件头声称是 %s,但内容无法按该容器解析(文件残缺或与文件头不符): %w", field, probeExt, err)
	}
	if sec <= m.maxAudioSec {
		return data, ext, nil
	}
	out, err := trimAudioToWAV(data, probeExt, m.maxAudioSec)
	if err != nil {
		return nil, "", fmt.Errorf("输入 %s 音频 %.2f 秒超过上限 %.0f 秒,自动截断失败: %w", field, sec, m.maxAudioSec, err)
	}
	common.SysLog(fmt.Sprintf("nfsinput: 输入 %s 音频 %.2f 秒超过上限 %.0f 秒,已截断到 %.0f 秒", field, sec, m.maxAudioSec, m.maxAudioSec))
	return out, ".wav", nil
}

// trimAudioToWAV 用 ffmpeg 把原容器解出并重编码成不超过 maxSec 秒的 PCM WAV。
// 通过临时目录传文件而不是 pipe:ISO BMFF(m4a)的 moov 可能在末尾,需要可 seek 的输入。
func trimAudioToWAV(data []byte, inExt string, maxSec float64) ([]byte, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, fmt.Errorf("服务端未安装 ffmpeg: %w", err)
	}
	dir, err := os.MkdirTemp("", "new-api-audio-trim-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	inPath := filepath.Join(dir, "input"+inExt)
	outPath := filepath.Join(dir, "output.wav")
	if err := os.WriteFile(inPath, data, 0o600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(
		ctx, "ffmpeg",
		"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-i", inPath, "-map", "0:a:0", "-vn",
		"-t", strconv.FormatFloat(maxSec, 'f', 3, 64),
		"-c:a", "pcm_s16le", outPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w: %s", err, string(out))
	}
	out, err := os.ReadFile(outPath)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("ffmpeg 输出为空")
	}
	return out, nil
}
