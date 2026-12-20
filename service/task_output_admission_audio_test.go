package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

func TestTaskOutputOBSAdmissionBypassesAudioOnGenerateAction(t *testing.T) {
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	orig, had := common.OptionMap["AudioModelConfig"]
	common.OptionMap["AudioModelConfig"] = `{"models":{"indextts-2.5":{}}}`
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		if had {
			common.OptionMap["AudioModelConfig"] = orig
		} else {
			delete(common.OptionMap, "AudioModelConfig")
		}
		common.OptionMapRWMutex.Unlock()
	})

	s := system_setting.GetModerationSettings()
	oldOut, oldEndpoints := s.OutputMode, s.Endpoints
	t.Cleanup(func() {
		s.OutputMode, s.Endpoints = oldOut, oldEndpoints
	})
	s.OutputMode = system_setting.ModerationModeOff
	s.Endpoints = nil

	// gpustackplus 的 TTS/音乐也是 action=generate；只看 action 会把它当视频而
	// 在产物审核关闭时把音频交付一起挡掉。
	audio := &model.Task{Action: constant.TaskActionGenerate}
	audio.Properties.OriginModelName = "indextts-2.5"
	if !common.IsAudioProduct(audio.Properties.OriginModelName, "/nfs/out/voice.mp3") {
		t.Fatal("前置：indextts-2.5 + .mp3 应判为音频")
	}
	if !taskOutputOBSAdmissionActive(audio, "/nfs/out/voice.mp3") {
		t.Fatal("音频任务不应被 OBS 产物审核准入拦住")
	}

	video := &model.Task{Action: constant.TaskActionGenerate}
	video.Properties.OriginModelName = "video-model"
	if taskOutputOBSAdmissionActive(video, "/nfs/out/clip.mp4") {
		t.Fatal("视频任务在产物审核关闭时不应允许写 OBS")
	}
}
