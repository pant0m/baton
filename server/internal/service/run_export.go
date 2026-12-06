package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/locale"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

type RunExport struct {
	RunID       uuid.UUID
	ShortID     string
	Format      string
	ContentType string
	Filename    string
	Body        []byte
}

type exportTimelineItem struct {
	Seq       int64
	Title     string
	Body      string
	Timestamp string
	IsError   bool
}

type exportUsageItem struct {
	Provider    string
	Model       string
	Input       int64
	Output      int64
	CacheRead   int64
	CacheWrite  int64
	TotalTokens int64
	Cost        string
}

type replayLanguage string

func (lang replayLanguage) Text(chinese, english string) string {
	return locale.Text(string(lang), chinese, english)
}

func (lang replayLanguage) value(key string) string {
	switch key {
	case "queued":
		return lang.Text("排队中", "Queued")
	case "claimed":
		return lang.Text("已认领", "Claimed")
	case "running":
		return lang.Text("运行中", "Running")
	case "completed":
		return lang.Text("已完成", "Done")
	case "failed":
		return lang.Text("失败", "Failed")
	case "cancelled":
		return lang.Text("已取消", "Canceled")
	case "assign":
		return lang.Text("任务分配", "Issue assignment")
	case "dependency":
		return lang.Text("前置完成", "Prerequisites completed")
	case "workflow":
		return lang.Text("工作流交接", "Workflow handoff")
	case "mention":
		return lang.Text("评论提及", "Mentioned in a comment")
	case "reply":
		return lang.Text("评论回复", "Comment reply")
	case "squad_dispatch":
		return lang.Text("小队派发", "Squad dispatch")
	case "squad_handoff":
		return lang.Text("小队交接", "Squad handoff")
	case "squad_escalation":
		return lang.Text("小队升级", "Squad escalation")
	case "squad_parallel":
		return lang.Text("小队并行执行", "Parallel squad run")
	case "squad_synthesis":
		return lang.Text("小队结果汇总", "Squad synthesis")
	case "squad_review":
		return lang.Text("小队交叉审查", "Squad peer review")
	case "ci_fix":
		return lang.Text("CI 自动修复", "Automatic CI fix")
	case "chat":
		return lang.Text("智能体对话", "Agent chat")
	case "retry":
		return lang.Text("重试", "Retry")
	case "failover":
		return lang.Text("自动降级接力", "Automatic failover")
	case "restart":
		return lang.Text("重新开始", "Restart")
	case "followup":
		return lang.Text("后续跟进", "Follow-up")
	case "children_completed":
		return lang.Text("子任务全部完成汇总", "Subtasks completed")
	case "wakeup":
		return lang.Text("预约唤醒", "Schedule wakeup")
	case "peer_ask":
		return lang.Text("对等提问", "Peer question")
	case "peer_reply":
		return lang.Text("收到同伴回复续跑", "Resume after peer reply")
	case "checkpoint_continue":
		return lang.Text("阶段存盘续跑", "Resume from checkpoint")
	case "autopilot":
		return lang.Text("自动化触发", "Autopilot")
	case "turn_end":
		return lang.Text("本轮结束", "Turn ended")
	case "settled":
		return lang.Text("运行结束", "Settled")
	case "success":
		return lang.Text("成功", "Success")
	case "error":
		return lang.Text("出错", "Error")
	default:
		return key
	}
}

type exportHTMLData struct {
	RunID              string
	ShortID            string
	Status             string
	IssueLabel         string
	AgentName          string
	TriggerKind        string
	Attempt            int32
	BranchName         string
	PRURL              string
	FailureMessage     string
	TranscriptPurgedAt string
	CreatedAt          string
	StartedAt          string
	FinishedAt         string
	Usage              []exportUsageItem
	Timeline           []exportTimelineItem
	Language           replayLanguage
	Tools              []exportToolStep
	GeneratedAtUTC     string
}

func (s *RunService) ExportRun(ctx context.Context, wsID, runID uuid.UUID, format, language string) (RunExport, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "html"
	}
	if format != "html" && format != "mermaid" {
		return RunExport{}, ErrValidation{Field: "format", Message: "format must be html or mermaid"}
	}

	if language == "" {
		language = locale.English
	}
	if language != locale.English && language != locale.Chinese {
		return RunExport{}, ErrValidation{Field: "language", Message: "language must be en or zh-CN"}
	}
	run, err := s.Get(ctx, wsID, runID)
	if err != nil {
		return RunExport{}, err
	}

	var agentName string
	if agentRow, aErr := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: run.AgentID}); aErr == nil {
		agentName = agentRow.Name
	}
	if agentName == "" {
		agentName = run.AgentID.String()[:8]
	}

	var issueLabel string
	if run.IssueID.Valid {
		if wsRow, wErr := issueWorkspace(ctx, s.queries, wsID); wErr == nil {
			if issueRow, iErr := s.queries.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: run.IssueID.Bytes}); iErr == nil {
				issueLabel = fmt.Sprintf("%s: %s", FormatIssueIdentifier(wsRow.IssuePrefix, issueRow.Number), issueRow.Title)
			} else if !errors.Is(iErr, pgx.ErrNoRows) {
				return RunExport{}, fmt.Errorf("load run export issue: %w", iErr)
			}
		}
	}

	rawEvents, err := s.queries.ListRunEventsInternal(ctx, db.ListRunEventsInternalParams{
		WorkspaceID: wsID,
		RunID:       runID,
	})
	if err != nil {
		return RunExport{}, fmt.Errorf("load run export events: %w", err)
	}

	view, err := loadRunEventView(ctx, s.queries, run, s.masterKey)
	if err != nil {
		return RunExport{}, err
	}
	for i := range rawEvents {
		rawEvents[i].Payload = view.payload(rawEvents[i].Kind, rawEvents[i].Payload)
	}
	maskSecrets := view.maskSecrets && len(view.secrets) > 0

	usageRows, err := s.ListUsage(ctx, wsID, runID)
	if err != nil {
		return RunExport{}, err
	}

	shortID := runID.String()[:8]
	tools := exportToolSteps(rawEvents)
	if maskSecrets {
		issueLabel = replaceSecretsInText(issueLabel, view.secrets)
		agentName = replaceSecretsInText(agentName, view.secrets)
		run.BranchName = replaceSecretsInText(run.BranchName, view.secrets)
		run.PrUrl = replaceSecretsInText(run.PrUrl, view.secrets)
		run.FailureMessage = replaceSecretsInText(run.FailureMessage, view.secrets)
		for i := range usageRows {
			usageRows[i].Provider = replaceSecretsInText(usageRows[i].Provider, view.secrets)
			usageRows[i].Model = replaceSecretsInText(usageRows[i].Model, view.secrets)
		}
	}
	if format == "mermaid" {
		mermaidText := buildRunMermaid(run, issueLabel, agentName, tools)
		return RunExport{
			RunID:       runID,
			ShortID:     shortID,
			Format:      "mermaid",
			ContentType: "text/plain; charset=utf-8",
			Filename:    "baton-run-" + shortID + ".mmd",
			Body:        []byte(replaceSecretsInText(mermaidText, view.secrets)),
		}, nil
	}

	lang := replayLanguage(language)
	timeline := buildExportTimeline(rawEvents, lang, view.secrets)
	htmlBody, err := renderRunExportHTML(run, shortID, issueLabel, agentName, timeline, usageRows, tools, lang, s.now())
	if err != nil {
		return RunExport{}, fmt.Errorf("render run export HTML: %w", err)
	}
	return RunExport{
		RunID:       runID,
		ShortID:     shortID,
		Format:      "html",
		ContentType: "text/html; charset=utf-8",
		Filename:    "baton-run-" + shortID + ".html",
		Body:        htmlBody,
	}, nil
}

func sanitizeMermaidLabel(s string, maxRunes int) string {
	var b strings.Builder
	count := 0
	for _, r := range strings.ToValidUTF8(s, "") {
		if count >= maxRunes {
			b.WriteString("...")
			break
		}
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			b.WriteByte(' ')
			count++
			continue
		}
		switch r {
		case '"', '\'':
			b.WriteByte('\'')
		case '<':
			b.WriteString("‹")
		case '>':
			b.WriteString("›")
		case '[', '(', '{':
			b.WriteByte('(')
		case ']', ')', '}':
			b.WriteByte(')')
		case '|', ';', '#', '`', '\\', '&':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
		count++
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if out == "" {
		return "-"
	}
	return out
}

type exportToolStep struct {
	Name    string
	IsError bool
	HasEnd  bool
}

func exportToolSteps(rawEvents []db.ListRunEventsInternalRow) []exportToolStep {
	var tools []exportToolStep
	byCallID := make(map[string]int)
	const maxSummaryTools = 40
	for _, ev := range rawEvents {
		norm := protocol.NormalizeRunEvent(ev.Kind, ev.Payload)
		if norm.Tool == nil {
			continue
		}
		switch norm.Kind {
		case protocol.EventKindToolStart:
			if len(tools) >= maxSummaryTools {
				continue
			}
			name := norm.Tool.Name
			if name == "" {
				name = norm.Tool.CallID
			}
			byCallID[norm.Tool.CallID] = len(tools)
			tools = append(tools, exportToolStep{Name: name})
		case protocol.EventKindToolEnd:
			if idx, ok := byCallID[norm.Tool.CallID]; ok {
				tools[idx].HasEnd = true
				tools[idx].IsError = norm.Tool.IsError
				if tools[idx].Name == "" && norm.Tool.Name != "" {
					tools[idx].Name = norm.Tool.Name
				}
			} else if len(tools) < maxSummaryTools {
				name := norm.Tool.Name
				if name == "" {
					name = norm.Tool.CallID
				}
				tools = append(tools, exportToolStep{
					Name:    name,
					HasEnd:  true,
					IsError: norm.Tool.IsError,
				})
			}
		}
	}

	return tools
}

func buildRunMermaid(run db.Run, issueLabel, agentName string, tools []exportToolStep) string {
	var b strings.Builder
	b.WriteString("flowchart TD\n")

	triggerDesc := "Trigger: " + run.TriggerKind
	if issueLabel != "" {
		triggerDesc += " · " + issueLabel
	}
	fmt.Fprintf(&b, "    trigger[\"%s\"]\n", sanitizeMermaidLabel(triggerDesc, 90))
	fmt.Fprintf(&b, "    agent[\"Agent: %s · attempt %d\"]\n", sanitizeMermaidLabel(agentName, 60), run.Attempt)
	b.WriteString("    trigger --> agent\n")

	prevNode := "agent"
	for i, tool := range tools {
		nodeID := fmt.Sprintf("tool_%d", i+1)
		state := "running"
		if tool.HasEnd {
			if tool.IsError {
				state = "error"
			} else {
				state = "ok"
			}
		}
		label := fmt.Sprintf("Tool %d: %s · %s", i+1, tool.Name, state)
		fmt.Fprintf(&b, "    %s[\"%s\"]\n", nodeID, sanitizeMermaidLabel(label, 70))
		fmt.Fprintf(&b, "    %s --> %s\n", prevNode, nodeID)
		prevNode = nodeID
	}

	outcomeParts := []string{"Outcome: " + run.Status}
	if run.BranchName != "" {
		outcomeParts = append(outcomeParts, "Branch: "+run.BranchName)
	}
	if run.PrUrl != "" {
		outcomeParts = append(outcomeParts, "PR: "+run.PrUrl)
	}
	if failure := PublicRunFailureMessage(run.Status, run.FailureKind, run.FailureMessage); failure != "" {
		outcomeParts = append(outcomeParts, failure)
	}
	if run.TranscriptPurgedAt.Valid {
		outcomeParts = append(outcomeParts, "Event log purged")
	}
	fmt.Fprintf(&b, "    outcome[\"%s\"]\n", sanitizeMermaidLabel(strings.Join(outcomeParts, " · "), 110))
	fmt.Fprintf(&b, "    %s --> outcome\n", prevNode)
	return b.String()
}

func buildExportTimeline(rawEvents []db.ListRunEventsInternalRow, lang replayLanguage, secrets []string) []exportTimelineItem {
	var items []exportTimelineItem
	var streamKind string
	var streamSeq int64
	var streamTime time.Time
	var streamBuf strings.Builder

	flushStream := func() {
		if streamKind == "" {
			return
		}
		// A stored secret can span adjacent text deltas.
		text := replaceSecretsInText(strings.TrimSpace(streamBuf.String()), secrets)
		if text != "" {
			title := lang.Text("智能体回复", "Assistant")
			if streamKind == protocol.EventKindThinking {
				title = lang.Text("思考", "Thinking")
			}
			items = append(items, exportTimelineItem{
				Seq:       streamSeq,
				Title:     title,
				Body:      lang.truncate(text, 32000),
				Timestamp: streamTime.UTC().Format(time.RFC3339),
			})
		}
		streamKind = ""
		streamSeq = 0
		streamBuf.Reset()
	}

	for _, ev := range rawEvents {
		norm := protocol.NormalizeRunEvent(ev.Kind, ev.Payload)
		ts := ev.CreatedAt.UTC().Format(time.RFC3339)

		switch norm.Kind {
		case protocol.EventKindMessage, protocol.EventKindThinking:
			if norm.Text == nil {
				continue
			}
			switch norm.Text.Type {
			case protocol.TextDelta:
				if streamKind != norm.Kind {
					flushStream()
					streamKind = norm.Kind
					streamSeq = ev.Seq
					streamTime = ev.CreatedAt
				}
				streamBuf.WriteString(norm.Text.Delta)
			case protocol.TextBlock:
				flushStream()
				title := lang.Text("智能体回复", "Assistant")
				if norm.Kind == protocol.EventKindThinking {
					title = lang.Text("思考", "Thinking")
				}
				if strings.TrimSpace(norm.Text.Text) != "" {
					items = append(items, exportTimelineItem{
						Seq:       ev.Seq,
						Title:     title,
						Body:      lang.truncate(norm.Text.Text, 32000),
						Timestamp: ts,
					})
				}
			case protocol.TextTurnEnd:
				streamKind = ""
				streamBuf.Reset()
				for _, th := range norm.Text.Thinkings {
					if strings.TrimSpace(th) != "" {
						items = append(items, exportTimelineItem{
							Seq:       ev.Seq,
							Title:     lang.Text("思考", "Thinking"),
							Body:      lang.truncate(th, 32000),
							Timestamp: ts,
						})
					}
				}
				if joined := strings.TrimSpace(strings.Join(norm.Text.Texts, "\n\n")); joined != "" {
					items = append(items, exportTimelineItem{
						Seq:       ev.Seq,
						Title:     lang.Text("智能体回复", "Assistant"),
						Body:      lang.truncate(joined, 32000),
						Timestamp: ts,
					})
				}
			}

		case protocol.EventKindToolStart:
			flushStream()
			name := norm.Tool.Name
			if name == "" {
				name = norm.Tool.CallID
			}
			items = append(items, exportTimelineItem{
				Seq:       ev.Seq,
				Title:     lang.Text("工具调用", "Tool Call") + " · " + name,
				Body:      lang.toolBody(norm.Tool, norm.Tool.Args),
				Timestamp: ts,
			})

		case protocol.EventKindToolEnd:
			flushStream()
			name := norm.Tool.Name
			if name == "" {
				name = norm.Tool.CallID
			}
			title := lang.Text("工具结果", "Tool Result") + " · " + name
			if norm.Tool.DurationMs != nil {
				title += fmt.Sprintf(" (%dms)", *norm.Tool.DurationMs)
			}
			items = append(items, exportTimelineItem{
				Seq:       ev.Seq,
				Title:     title,
				Body:      lang.toolBody(norm.Tool, norm.Tool.Result),
				Timestamp: ts,
				IsError:   norm.Tool.IsError,
			})

		case protocol.EventKindToolUpdate:
			// Omit intermediate streaming tool updates to keep replays concise.

		case protocol.EventKindStatus:
			flushStream()
			if norm.Status != nil {
				items = append(items, exportTimelineItem{
					Seq:       ev.Seq,
					Title:     lang.Text("状态", "Status") + " · " + lang.value(norm.Status.Phase),
					Body:      lang.value(norm.Status.Subtype),
					Timestamp: ts,
					IsError:   norm.Status.IsError,
				})
			}

		case protocol.EventKindError:
			flushStream()
			if norm.Error != nil {
				items = append(items, exportTimelineItem{
					Seq:       ev.Seq,
					Title:     lang.Text("错误", "Error"),
					Body:      lang.truncate(norm.Error.Message, 8000),
					Timestamp: ts,
					IsError:   true,
				})
			}

		default:
			flushStream()
			items = append(items, exportTimelineItem{
				Seq:       ev.Seq,
				Title:     lang.Text("事件", "Event"),
				Body:      lang.prettyJSON(ev.Payload),
				Timestamp: ts,
			})
		}
	}
	flushStream()
	for i := range items {
		items[i].Body = replaceSecretsInText(items[i].Body, secrets)
	}
	return items
}

func (lang replayLanguage) toolBody(tool *protocol.ToolEventPayload, value json.RawMessage) string {
	if tool.Redacted {
		return lang.Text("工具入参与返回已按智能体隐私设置隐藏。", "Input and output hidden by the agent's tool details setting.")
	}
	return lang.prettyJSON(value)
}

func (lang replayLanguage) prettyJSON(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, trimmed, "", "  ") == nil {
		return lang.truncate(pretty.String(), 16000)
	}
	return lang.truncate(string(trimmed), 16000)
}

func truncateExportText(s string, maxRunes int) string {
	return replayLanguage(locale.English).truncate(s, maxRunes)
}

func (lang replayLanguage) truncate(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + lang.Text("\n… [已截断]", "\n… [truncated]")
}

var runExportTemplate = template.Must(template.New("run_export").Parse(`<!DOCTYPE html>
<html lang="{{.Language}}">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Language.Text "Baton 运行回放" "Baton Run Replay"}} · {{.ShortID}}</title>
<style>
:root {
  color-scheme: light dark;
  --bg: #f8fafc;
  --surface: #ffffff;
  --border: #e2e8f0;
  --text: #0f172a;
  --muted: #64748b;
  --accent: #2563eb;
  --code-bg: #f1f5f9;
  --err-bg: #fef2f2;
  --err-border: #fecaca;
  --err-text: #b91c1c;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #0b1120;
    --surface: #111827;
    --border: #1f2937;
    --text: #f1f5f9;
    --muted: #94a3b8;
    --accent: #60a5fa;
    --code-bg: #0f172a;
    --err-bg: #2a1215;
    --err-border: #7f1d1d;
    --err-text: #fca5a5;
  }
}
* { box-sizing: border-box; }
body {
  margin: 0;
  padding: 2rem 1rem 4rem;
  font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
  background: var(--bg);
  color: var(--text);
  line-height: 1.55;
}
main { max-width: 920px; margin: 0 auto; }
header, section {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 1.25rem 1.5rem;
  margin-bottom: 1.25rem;
}
h1 { margin: 0 0 0.5rem; font-size: 1.35rem; }
h2 { margin: 0 0 0.9rem; font-size: 1.05rem; }
.meta {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 0.65rem 1rem;
  font-size: 0.9rem;
}
.meta dt { color: var(--muted); font-size: 0.78rem; text-transform: uppercase; letter-spacing: 0.04em; }
.meta dd { margin: 0.1rem 0 0; font-weight: 500; word-break: break-all; }
.badge {
  display: inline-block;
  padding: 0.12rem 0.55rem;
  border-radius: 999px;
  font-size: 0.75rem;
  font-weight: 600;
  border: 1px solid var(--border);
  background: var(--code-bg);
}
table { width: 100%; border-collapse: collapse; font-size: 0.88rem; }
th, td { text-align: left; padding: 0.5rem 0.65rem; border-bottom: 1px solid var(--border); }
th { color: var(--muted); font-weight: 600; }
.event {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 0.85rem 1rem;
  margin-bottom: 0.75rem;
}
.event.error {
  background: var(--err-bg);
  border-color: var(--err-border);
  color: var(--err-text);
}
.event-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 0.75rem;
  margin-bottom: 0.45rem;
  font-size: 0.85rem;
}
.event-time { color: var(--muted); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 0.78rem; }
pre {
  margin: 0;
  padding: 0.75rem;
  border-radius: 6px;
  background: var(--code-bg);
  overflow-x: auto;
  white-space: pre-wrap;
  word-break: break-word;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.83rem;
}
.flow { list-style: none; padding: 0; margin: 0; }
.flow li { position: relative; display: grid; grid-template-columns: 5rem 1fr; align-items: baseline;
  gap: 1rem; margin-left: .4rem; padding: .4rem 0 .65rem 1.25rem; overflow-wrap: anywhere; }
.flow li:not(:last-child)::after { content: ""; position: absolute; left: 0; top: 1rem; bottom: -.95rem; border-left: 2px solid var(--border); }
.flow li::before { content: ""; position: absolute; z-index: 1; top: .92rem; left: -.18rem;
  width: .5rem; height: .5rem; border-radius: 50%; background: var(--accent); }
.flow strong { color: var(--muted); font-size: .85rem; }
.metrics { overflow-x: auto; }
footer { text-align: center; color: var(--muted); font-size: 0.8rem; margin-top: 1.5rem; }
</style>
</head>
<body>
<main>
  <header>
    <h1>{{.Language.Text "Baton 运行回放" "Baton Run Replay"}} <span class="badge">{{.Status}}</span></h1>
    <dl class="meta">
      <div><dt>{{.Language.Text "运行编号" "Run ID"}}</dt><dd>{{.RunID}}</dd></div>
      {{if .IssueLabel}}<div><dt>{{.Language.Text "任务" "Issue"}}</dt><dd>{{.IssueLabel}}</dd></div>{{end}}
      <div><dt>{{.Language.Text "智能体" "Agent"}}</dt><dd>{{.AgentName}} · {{printf (.Language.Text "第 %d 次尝试" "Attempt %d") .Attempt}}</dd></div>
      <div><dt>{{.Language.Text "触发来源" "Trigger"}}</dt><dd>{{.TriggerKind}}</dd></div>
      <div><dt>{{.Language.Text "创建时间" "Created"}}</dt><dd>{{.CreatedAt}}</dd></div>
      {{if .StartedAt}}<div><dt>{{.Language.Text "开始时间" "Started"}}</dt><dd>{{.StartedAt}}</dd></div>{{end}}
      {{if .FinishedAt}}<div><dt>{{.Language.Text "结束时间" "Finished"}}</dt><dd>{{.FinishedAt}}</dd></div>{{end}}
      {{if .BranchName}}<div><dt>{{.Language.Text "分支" "Branch"}}</dt><dd>{{.BranchName}}</dd></div>{{end}}
      {{if .PRURL}}<div><dt>{{.Language.Text "拉取请求" "Pull Request"}}</dt><dd>{{.PRURL}}</dd></div>{{end}}
      {{if .FailureMessage}}<div><dt>{{.Language.Text "失败原因" "Failure"}}</dt><dd>{{.FailureMessage}}</dd></div>{{end}}
    </dl>
  </header>

  {{if .Usage}}
  <section>
    <h2>{{.Language.Text "模型用量" "Model Usage"}}</h2>
    <div class="metrics"><table>
      <thead>
        <tr><th>{{.Language.Text "提供商" "Provider"}}</th><th>{{.Language.Text "模型" "Model"}}</th><th>{{.Language.Text "输入" "Input"}}</th><th>{{.Language.Text "输出" "Output"}}</th><th>{{.Language.Text "缓存读取 / 写入" "Cache R/W"}}</th><th>{{.Language.Text "总令牌数" "Total"}}</th><th>{{.Language.Text "费用（美元）" "Cost (USD)"}}</th></tr>
      </thead>
      <tbody>
        {{range .Usage}}
        <tr>
          <td>{{.Provider}}</td>
          <td>{{.Model}}</td>
          <td>{{.Input}}</td>
          <td>{{.Output}}</td>
          <td>{{.CacheRead}} / {{.CacheWrite}}</td>
          <td>{{.TotalTokens}}</td>
          <td>{{.Cost}}</td>
        </tr>
        {{end}}
      </tbody>
    </table></div>
  </section>
  {{end}}

  <section>
    <h2>{{.Language.Text "运行流程" "Run flow"}}</h2>
    <ol class="flow">
      <li><strong>{{.Language.Text "触发来源" "Trigger"}}</strong><span>{{.TriggerKind}}{{if .IssueLabel}} · {{.IssueLabel}}{{end}}</span></li>
      <li><strong>{{.Language.Text "智能体" "Agent"}}</strong><span>{{.AgentName}} · {{printf (.Language.Text "第 %d 次尝试" "Attempt %d") .Attempt}}</span></li>
      {{range .Tools}}
      <li><strong>{{$.Language.Text "工具" "Tool"}}</strong><span>{{.Name}} · {{if .HasEnd}}{{if .IsError}}{{$.Language.Text "失败" "Failed"}}{{else}}{{$.Language.Text "已完成" "Completed"}}{{end}}{{else}}{{$.Language.Text "未记录结束" "No result recorded"}}{{end}}</span></li>
      {{end}}
      <li><strong>{{.Language.Text "结果" "Outcome"}}</strong><span>{{.Status}}{{if .FailureMessage}} · {{.FailureMessage}}{{end}}</span></li>
    </ol>
  </section>

  <section>
    <h2>{{.Language.Text "事件时间线" "Event Timeline"}} ({{len .Timeline}})</h2>
    {{if .TranscriptPurgedAt}}
      <p>{{printf (.Language.Text "工作区管理员于 %s 清除了运行日志。已保留状态、时间和用量。" "A workspace administrator purged this run’s event log at %s. Status, timing and usage are kept.") .TranscriptPurgedAt}}</p>
    {{else if .Timeline}}
      {{range .Timeline}}
      <article class="event{{if .IsError}} error{{end}}">
        <div class="event-head">
          <strong>#{{.Seq}} · {{.Title}}</strong>
          <span class="event-time">{{.Timestamp}}</span>
        </div>
        {{if .Body}}<pre>{{.Body}}</pre>{{end}}
      </article>
      {{end}}
    {{else}}
      <p>{{.Language.Text "这次运行没有记录事件。" "No events recorded for this run."}}</p>
    {{end}}
  </section>

  <footer>{{printf (.Language.Text "由 Baton 导出于 %s" "Exported from Baton at %s") .GeneratedAtUTC}}</footer>
</main>
</body>
</html>
`))

func renderRunExportHTML(run db.Run, shortID, issueLabel, agentName string, timeline []exportTimelineItem, usageRows []protocol.UsageSnapshot, tools []exportToolStep, lang replayLanguage, now time.Time) ([]byte, error) {
	data := exportHTMLData{
		RunID:          run.ID.String(),
		ShortID:        shortID,
		Status:         lang.value(run.Status),
		IssueLabel:     issueLabel,
		AgentName:      agentName,
		TriggerKind:    lang.value(run.TriggerKind),
		Attempt:        run.Attempt,
		BranchName:     run.BranchName,
		PRURL:          run.PrUrl,
		FailureMessage: PublicRunFailureMessage(run.Status, run.FailureKind, run.FailureMessage),
		CreatedAt:      run.CreatedAt.UTC().Format(time.RFC3339),
		Timeline:       timeline,
		Language:       lang,
		Tools:          tools,
		GeneratedAtUTC: now.UTC().Format(time.RFC3339),
	}
	if lang == locale.Chinese && data.FailureMessage != "" {
		if translated, ok := chineseRunFailures[data.FailureMessage]; ok {
			data.FailureMessage = translated
		}
	}
	if run.StartedAt.Valid {
		data.StartedAt = run.StartedAt.Time.UTC().Format(time.RFC3339)
	}
	if run.FinishedAt.Valid {
		data.FinishedAt = run.FinishedAt.Time.UTC().Format(time.RFC3339)
	}
	if run.TranscriptPurgedAt.Valid {
		data.TranscriptPurgedAt = run.TranscriptPurgedAt.Time.UTC().Format(time.RFC3339)
	}
	for _, u := range usageRows {
		cost := "-"
		if u.CostUSD != nil {
			cost = fmt.Sprintf("$%.4f", *u.CostUSD)
		}
		data.Usage = append(data.Usage, exportUsageItem{
			Provider:    u.Provider,
			Model:       u.Model,
			Input:       u.InputTokens,
			Output:      u.OutputTokens,
			CacheRead:   u.CacheReadTokens,
			CacheWrite:  u.CacheWriteTokens,
			TotalTokens: u.TotalTokens,
			Cost:        cost,
		})
	}
	var buf bytes.Buffer
	if err := runExportTemplate.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
