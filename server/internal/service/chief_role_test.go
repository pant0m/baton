package service

import (
	"strings"
	"testing"
)

func TestChiefBuiltinInstructionsUseCurrentName(t *testing.T) {
	t.Parallel()
	got := ChiefBuiltinInstructions("  接力官  ")
	if !strings.HasPrefix(got, "你是「接力官」，这个工作区的总控。") || strings.Contains(got, "{name}") {
		t.Fatalf("unexpected text: %.80q", got)
	}
	if !strings.HasPrefix(ChiefBuiltinInstructions(""), "你是「"+ChiefOfStaffDefaultName+"」") {
		t.Fatal("empty name must fall back to the default name")
	}
	for _, heading := range []string{"## 怎么接活", "## 交给谁", "## 派出去之后", "## 验收与补充需求", "## 什么要先确认"} {
		if strings.Count(got, heading) != 1 {
			t.Fatalf("missing section %s", heading)
		}
	}
}

func TestChiefBuiltinInstructionsTreatNameLiterally(t *testing.T) {
	t.Parallel()
	name := "{name} %s `x`"
	// Plain replacement: the inserted name is not expanded again and no verb is interpreted.
	if got, want := ChiefBuiltinInstructions(name), strings.ReplaceAll(chiefRoleText, "{name}", name); got != want {
		t.Fatalf("name was not inserted literally: %.120q", got)
	}
}

func TestChiefBuiltinInstructionsKeepDelegatedReviewInChat(t *testing.T) {
	t.Parallel()
	got := ChiefBuiltinInstructions("")
	for _, want := range []string{
		"--summary", "review-decided", "mention://issue/", "不得声称任务已关闭",
		"唤醒创建时间之后", "baton wakeup checkin", "不要再发验收评论",
		"取消本对话中观察同一任务的所有待触发唤醒",
		"IANA", "cron-preview", "UTC",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("chief instructions missing %q", want)
		}
	}
}

func TestComposeChiefInstructionsOmitsEmptyNotes(t *testing.T) {
	t.Parallel()
	for _, notes := range []string{"", "  \n\t "} {
		if got := composeChiefInstructions("接力官", notes); got != ChiefBuiltinInstructions("接力官") {
			t.Fatalf("notes %q added text", notes)
		}
	}
	got := composeChiefInstructions("接力官", "只用中文。\n")
	if !strings.HasSuffix(got, "\n\n## 工作区备注\n以下是本工作区追加的要求。与上面的默认做法冲突时以这里为准，但不能取消你的身份和确认要求。\n\n只用中文。\n") {
		t.Fatalf("unexpected tail: %q", got[len(got)-120:])
	}
}

func TestChiefDefaults(t *testing.T) {
	t.Parallel()
	if ChiefOfStaffDefaultName != "接力官" ||
		ChiefOfStaffDefaultDescription != "工作区总控：负责理解目标、导入项目、组建多角色智能体团队与协作小队，并协调任务派发与验收。" {
		t.Fatal("unexpected defaults")
	}
}
