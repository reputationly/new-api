package gpustackplus

import (
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// SoulX-Singer 歌声任务:svs=歌声合成、svc=歌声转换。
//
// svc 的模型名(soulx-singer-svc)同时含 soulx/singer,必须先判 svc 后缀;
// 判错不会报错，只是静默走成 svs（载错 pipeline）。
func TestInferTaskTypeSinging(t *testing.T) {
	cases := map[string]string{
		"soulx-singer":               "svs",
		"soulx-singer-svs":           "svs",
		"soulx-singer-svc":           "svc",
		"SoulX-Singer-SVC":           "svc",
		"my-soulx-singer-svc-deploy": "svc",
	}
	for model, want := range cases {
		if got := inferTaskType(model); got != want {
			t.Errorf("inferTaskType(%q) = %q, want %q", model, got, want)
		}
	}
}

// 两个输入音频都要物化，缺任一个就地报错（不要写出半个 NFS 文件）。
func TestMaterializeSingingInputsRequiresBothAudios(t *testing.T) {
	info := &relaycommon.RelayInfo{UserId: 1, OriginModelName: "soulx-singer-svc"}
	cases := []struct {
		name     string
		metadata map[string]any
	}{
		{"两个都缺", nil},
		{"缺 prompt_audio", map[string]any{"target_audio": "https://x/target.wav"}},
		{"缺 target_audio", map[string]any{"prompt_audio": "https://x/prompt.wav"}},
		{"两者都是空白", map[string]any{"prompt_audio": "  ", "target_audio": "  "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := relaycommon.TaskSubmitReq{Metadata: tc.metadata}
			_, err := materializeSingingInputs(nil, info, "svc", "soulx-singer-svc", req)
			if err == nil {
				t.Fatal("缺音频时应当报错")
			}
			if !strings.Contains(err.Error(), "prompt_audio") || !strings.Contains(err.Error(), "target_audio") {
				t.Fatalf("报错要说清缺的是哪两个字段: %v", err)
			}
		})
	}
}
