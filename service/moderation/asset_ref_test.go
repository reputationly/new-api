package moderation

import (
	"testing"
)

// §15-8 输入审核对 asset:// 一律跳过、不报错：ClassifyMedia 不认它为非 http(s)/data:
// 的媒体（与 task: 引用同语义——不是能下载的 URL，送审只会 fail-close 误拒）。
func TestClassifyMediaSkipsAssetRefs(t *testing.T) {
	cases := []string{
		"asset://abc123",
		"asset://img-with-dots.png", // id 字符集允许点，结尾像扩展名也不能被当成可下载 URL
		"asset://vid_x.mp4",
	}
	for _, v := range cases {
		if ft, ok := ClassifyMedia(v); ok {
			t.Errorf("ClassifyMedia(%q) = %v,true — asset:// 必须跳过送审", v, ft)
		}
	}
	// 对照：http(s) 图片仍然送审（防回归把正常的也漏了）。
	if _, ok := ClassifyMedia("https://x/a.png"); !ok {
		t.Error("http image must still be classified for moderation")
	}
}
