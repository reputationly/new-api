package common

import (
	"strings"
	"testing"
)

// 「音乐模型配置」保存前的防呆:声明成 YuE2 的模型不能同时挂「音乐重绘」。
//
// 这条规则守的是一类**静默出错**:引擎会忽略它不认的键、也从不抱怨少收了什么,所以
// 配错的症状不是保存失败,而是体验区照常给出重绘控件、用户填完点提交才吃 400。
// 三种写法都要拒(只看 tab / 只看能力 / 只写一处),因为管理页两边同步写、直连 API 不一定。
func TestValidateMusicModelConfigRejectsYue2Repaint(t *testing.T) {
	cases := map[string]string{
		"repaint tab":        `{"models":{"music2":{"engine":"yue2","tabs":{"t2m":{},"repaint":{}}}}}`,
		"repaint capability": `{"models":{"music2":{"engine":"yue2","capabilities":["文生音乐","音乐重绘"],"tabs":{"t2m":{}}}}}`,
		"engine casing":      `{"models":{"music2":{"engine":" YuE2 ","tabs":{"repaint":{}}}}}`,
		"engine separator":   `{"models":{"music2":{"engine":"yu-e2","tabs":{"repaint":{}}}}}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			err := ValidateMusicModelConfig(raw)
			if err == nil {
				t.Fatal("声明成 YuE2 却挂了音乐重绘,应当拒绝保存")
			}
			// 报错必须点名模型与原因 —— 运营看到的是这句原文,含糊等于没拦
			for _, want := range []string{"music2", "YuE2", "音乐重绘"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("报错缺 %q：%v", want, err)
				}
			}
		})
	}
}

// 反过来:YuE2 真有的两个玩法、以及别的引擎族的重绘,都不许被这条闸误伤。
func TestValidateMusicModelConfigAllowsSupported(t *testing.T) {
	cases := map[string]string{
		"yue2 t2m+cover": `{"models":{"music2":{"engine":"yue2","capabilities":["文生音乐","音乐改编"],` +
			`"tabs":{"t2m":{"maxChars":600},"cover":{"maxChars":600,"refAudioMaxMB":30}}}}}`,
		// ACE-Step 有局部重绘,同一个 tab 下它必须照旧能存
		"acestep repaint": `{"models":{"ace-step":{"capabilities":["文生音乐","音乐改编","音乐重绘"],` +
			`"tabs":{"t2m":{},"cover":{},"repaint":{}}}}}`,
		// 没声明引擎族的模型沿用 tab 默认(ACE-Step),不受这条规则约束
		"no engine": `{"models":{"legacy":{"tabs":{"repaint":{}}}}}`,
		"empty":     "",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateMusicModelConfig(raw); err != nil {
				t.Fatalf("不应拒绝:%v", err)
			}
		})
	}
}

// 非法 JSON 也要拦:这份配置解析失败时各处读取一律回落默认值(模型从体验区消失、
// 引擎族判定失效),而保存这一刻是唯一能把它变成一句人话报错的时候。
func TestValidateMusicModelConfigRejectsBrokenJSON(t *testing.T) {
	err := ValidateMusicModelConfig(`{"models":`)
	if err == nil {
		t.Fatal("非法 JSON 应当拒绝保存")
	}
	if !strings.Contains(err.Error(), "JSON") {
		t.Fatalf("报错没说清是 JSON 问题：%v", err)
	}
}
