package service

import (
	"testing"

	"baton/server/internal/locale"
)

// Messages that leave Baton through chat channels use the reader's language.
func TestNamedRunFailuresInBothLanguages(t *testing.T) {
	t.Parallel()
	for public, chinese := range map[string]string{
		runModelUnavailable:         "运行时的 CLI 无法使用所配置的模型。",
		runThinkingLevelUnsupported: "所选模型不支持所配置的思考级别。",
		runModelUnresponsive:        "模型未能及时响应。请检查模型名称和上游服务，然后手动重试。",
		runContextExhausted:         "对话已超出模型的上下文窗口。下一次运行会从新会话开始；如果仍然失败，请开启新对话或缩短请求。",
		runContentFiltered:          "模型服务商拒绝了这些内容。",
		`run failed (model "grok-9" is not available in Grok on build-mac)`:                         "Grok（build-mac）无法使用模型“grok-9”。",
		`run failed (thinking level "max" is not available for model "opus" in Claude Code on mac)`: "Claude Code（mac）上的模型“opus”不支持思考级别“max”。",
	} {
		if got := localizedRunFailure(locale.Chinese, public); got != chinese {
			t.Errorf("Chinese(%q) = %q, want %q", public, got, chinese)
		}
		if got := localizedRunFailure(locale.English, public); got != public {
			t.Errorf("English(%q) = %q", public, got)
		}
	}
}
