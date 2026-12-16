package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/locale"
	db "baton/server/pkg/db/generated"
)

func memberInterfaceLanguage(ctx context.Context, q *db.Queries, wsID, userID uuid.UUID) (string, error) {
	preference, err := q.GetMemberInterfaceLanguage(ctx, db.GetMemberInterfaceLanguageParams{WorkspaceID: wsID, UserID: userID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("get recipient interface language: %w", err)
	}
	return preference, nil
}

func workspaceInterfaceLanguage(ctx context.Context, q *db.Queries, wsID uuid.UUID) (string, error) {
	preference, err := q.GetWorkspaceInterfaceLanguage(ctx, wsID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("get workspace notification language: %w", err)
	}
	return preference, nil
}

func inboxIssueTitle(preference, kind, identifier, title string) string {
	var summary string
	switch kind {
	case "issue_assigned":
		summary = locale.Text(preference, "已指派", "Assigned")
	case "issue_blocked":
		summary = locale.Text(preference, "需要你处理", "Needs you on")
	case "comment_mention":
		summary = locale.Text(preference, "新评论", "New comment on")
	case "review_requested":
		summary = locale.Text(preference, "待你验收", "Review requested on")
	case "run_failed":
		summary = locale.Text(preference, "运行失败", "Run failed on")
	case "squad_report":
		summary = locale.Text(preference, "小队结果", "Squad result on")
	case "issue_reminder":
		summary = locale.Text(preference, "到期提醒", "Reminder for")
	case ProjectInboxIssueAdded:
		summary = locale.Text(preference, "项目新任务", "New in project")
	case ProjectInboxIssueStatusChanged:
		summary = locale.Text(preference, "状态已更新", "Status changed on")
	case ProjectInboxIssueAssigneeChanged:
		summary = locale.Text(preference, "负责人已更新", "Assignee changed on")
	default:
		return title
	}
	return fmt.Sprintf("%s %s: %s", summary, identifier, title)
}

var chineseRunFailures = map[string]string{
	runInvalidPath:                 "本地目录超出运行时的可访问范围、已变更或不可用。",
	runMachineMismatch:             "本地目录在另一台机器上。",
	runRepositoryLFSFailed:         "无法检出 Git LFS 文件。",
	runRepositoryAuthRequired:      "需要令牌才能访问仓库。",
	runInvalidRepository:           "不允许使用此仓库地址或引用。",
	runIncompatibleWorktree:        "任务现有的工作树与所选仓库不匹配。",
	runInvalidRef:                  "仓库引用未指向有效提交。",
	runHeartbeatExpired:            "运行时心跳已超时。",
	runGenerationReplaced:          "运行时已重新连接，本次运行已结束。",
	runRuntimeOffline:              "目标运行时离线。",
	runWorktreeUnsupported:         "运行时不支持本地工作树。",
	runDockerSandboxUnsupported:    "运行时不支持 Docker 工作树沙箱。",
	runWorktreeNotGitRepo:          "本地目录不是 Git 仓库。",
	runWorktreeNoCommits:           "Git 仓库没有提交。",
	runWorktreeUntrackedLimit:      "未跟踪文件超出工作树的重放上限。",
	runWorktreeReplayFailed:        "无法重放本地未提交的更改。",
	runWorktreeBranchCheckedOut:    "任务分支已在其他工作树检出。切换该工作树的分支后重试。",
	runWorktreeUnresolvedMerge:     "存在未解决的合并冲突，工作树已保留。",
	runWorktreeDeliveryRefused:     "无法完成工作树交付，改动已保留。",
	runBudgetExceeded:              "超出单次运行预算。",
	runDoomLoopDetected:            "检测到重复的工具调用。",
	runDiffUploadFailed:            "Git 变更差异未交付。",
	runShipFailed:                  "Git 交付未完成。",
	runShipLFSUploadFailed:         "未上传 Git LFS 对象。",
	runShipSecretDetected:          "变更差异中存在疑似密钥，已阻止推送。",
	runAuthFailed:                  "CLI 登录失效或已过期。",
	runRateLimited:                 "达到上游请求速率或并发上限。",
	runQuotaExceeded:               "达到上游模型配额或费用上限。",
	runVerificationFailed:          "未通过验证检查。",
	runVerificationMissing:         "改了代码，但没有检查命令（项目的或任务的）验证这次改动。",
	runVerificationRepeated:        "同样的检查失败连续出现了两次。",
	runModelUnavailable:            "运行时的 CLI 无法使用所配置的模型。",
	runThinkingLevelUnsupported:    "所选模型不支持所配置的思考级别。",
	runModelUnresponsive:           "模型未能及时响应。请检查模型名称和上游服务，然后手动重试。",
	runContextExhausted:            "对话已超出模型的上下文窗口。下一次运行会从新会话开始；如果仍然失败，请开启新对话或缩短请求。",
	runContentFiltered:             "模型服务商拒绝了这些内容。",
	"trigger_member_removed":       "发起成员已离开工作区。",
	"run failed (transient error)": "运行失败（暂时性错误）。",
	"run failed (permanent error)": "运行失败（永久性错误）。",
}

func localizedRunFailure(preference, publicMessage string) string {
	if preference == locale.English {
		return publicMessage
	}
	if translation, ok := chineseRunFailures[publicMessage]; ok {
		return translation
	}
	if m := runModelDetail.FindStringSubmatch(publicMessage); m != nil {
		return fmt.Sprintf("%s（%s）无法使用模型“%s”。", m[2], m[3], m[1])
	}
	if m := runThinkingDetail.FindStringSubmatch(publicMessage); m != nil {
		return fmt.Sprintf("%s（%s）上的模型“%s”不支持思考级别“%s”。", m[3], m[4], m[2], m[1])
	}
	return "运行失败。"
}
