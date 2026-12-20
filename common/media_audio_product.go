package common

import "strings"

var audioProductExts = map[string]bool{
	"wav": true, "mp3": true, "m4a": true, "aac": true, "flac": true, "opus": true,
}

var nonAudioProductVideoExts = map[string]bool{
	"mp4": true, "mov": true, "webm": true, "mkv": true, "avi": true,
	"m4v": true, "flv": true, "wmv": true, "ts": true, "mpeg": true, "mpg": true,
}

func audioProductURLPath(source string) string {
	if i := strings.IndexAny(source, "?#"); i >= 0 {
		return source[:i]
	}
	return source
}

func audioProductURLExt(source string) string {
	path := audioProductURLPath(source)
	dot := strings.LastIndex(path, ".")
	if dot < 0 || dot < strings.LastIndex(path, "/") {
		return ""
	}
	return strings.ToLower(path[dot+1:])
}

func audioProductDataMIME(source string) string {
	end := strings.IndexAny(source, ";,")
	if end < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(source[len("data:"):end]))
}

// IsAudioProduct 判断一个任务产物是不是音频（TTS、配音、音乐）。
//
// 任务 action 不能承担这个判断：gpustackplus 把 TTS/音乐/视频都写成 generate，
// 只有结合模型种类和产物 URL/扩展名才能和视频区分。审核和 OBS 准入都必须用
// 这同一个判据，否则会出现“音频不审”但“音频因审核未启用不允许落盘”的矛盾。
func IsAudioProduct(modelName, source string) bool {
	isDataURL := strings.HasPrefix(source, "data:")
	if isDataURL {
		if strings.HasPrefix(audioProductDataMIME(source), "video/") {
			return false
		}
	} else if nonAudioProductVideoExts[audioProductURLExt(source)] {
		return false
	}

	audio, visual := false, false
	for _, kind := range MediaModelKinds(modelName) {
		switch kind {
		case "audio", "music":
			audio = true
		case "image", "video":
			visual = true
		}
	}
	// 既配了视频又配了音频的模型按产物类型判断（.mp4 已在上面返回）。
	if audio && !visual {
		return true
	}
	if isDataURL {
		return strings.HasPrefix(audioProductDataMIME(source), "audio/")
	}
	return audioProductExts[audioProductURLExt(source)]
}
