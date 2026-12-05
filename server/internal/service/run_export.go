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
	Kind      string
	Badge     string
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

type exportHTMLData struct {
	RunID           string
	ShortID         string
	Status          string
	IssueLabel      string
	AgentName       string
	TriggerKind     string
	Attempt         int32
	BranchName      string
	PRURL           string
	FailureMessage  string
	TranscriptPurgedAt string
	CreatedAt       string
	StartedAt       string
	FinishedAt      string
	Usage           []exportUsageItem
	Timeline        []exportTimelineItem
	MermaidDiagram  string
	GeneratedAtUTC  string
}

func (s *RunService) ExportRun(ctx context.Context, wsID, runID uuid.UUID, format string) (RunExport, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "html"
	}
	if format != "html" && format != "mermaid" {
		return RunExport{}, ErrValidation{Field: "format", Message: "format must be html or mermaid"}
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
	mermaidText := buildRunMermaid(run, issueLabel, agentName, rawEvents)
	if maskSecrets {
		mermaidText = replaceSecretsInText(mermaidText, view.secrets)
	}
	if format == "mermaid" {
		return RunExport{
			RunID:       runID,
			ShortID:     shortID,
			Format:      "mermaid",
			ContentType: "text/plain; charset=utf-8",
			Filename:    "baton-run-" + shortID + ".mmd",
			Body:        []byte(mermaidText),
		}, nil
	}

	htmlBody, err := renderRunExportHTML(run, shortID, issueLabel, agentName, rawEvents, usageRows, mermaidText, s.now())
	if err != nil {
		return RunExport{}, fmt.Errorf("render run export HTML: %w", err)
	}
	if maskSecrets {
		htmlBody = []byte(replaceSecretsInText(string(htmlBody), view.secrets))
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

type mermaidToolStep struct {
	CallID  string
	Name    string
	IsError bool
	HasEnd  bool
}

func buildRunMermaid(run db.Run, issueLabel, agentName string, rawEvents []db.ListRunEventsInternalRow) string {
	var b strings.Builder
	b.WriteString("flowchart TD\n")

	triggerDesc := "Trigger: " + run.TriggerKind
	if issueLabel != "" {
		triggerDesc += " · " + issueLabel
	}
	fmt.Fprintf(&b, "    trigger[\"%s\"]\n", sanitizeMermaidLabel(triggerDesc, 90))
	fmt.Fprintf(&b, "    agent[\"Agent: %s · attempt %d\"]\n", sanitizeMermaidLabel(agentName, 60), run.Attempt)
	b.WriteString("    trigger --> agent\n")

	var tools []mermaidToolStep
	byCallID := make(map[string]int)
	const maxMermaidTools = 40
	for _, ev := range rawEvents {
		norm := protocol.NormalizeRunEvent(ev.Kind, ev.Payload)
		if norm.Tool == nil {
			continue
		}
		switch norm.Kind {
		case protocol.EventKindToolStart:
			if len(tools) >= maxMermaidTools {
				continue
			}
			name := norm.Tool.Name
			if name == "" {
				name = norm.Tool.CallID
			}
			byCallID[norm.Tool.CallID] = len(tools)
			tools = append(tools, mermaidToolStep{CallID: norm.Tool.CallID, Name: name})
		case protocol.EventKindToolEnd:
			if idx, ok := byCallID[norm.Tool.CallID]; ok {
				tools[idx].HasEnd = true
				tools[idx].IsError = norm.Tool.IsError
				if tools[idx].Name == "" && norm.Tool.Name != "" {
					tools[idx].Name = norm.Tool.Name
				}
			} else if len(tools) < maxMermaidTools {
				name := norm.Tool.Name
				if name == "" {
					name = norm.Tool.CallID
				}
				tools = append(tools, mermaidToolStep{
					CallID:  norm.Tool.CallID,
					Name:    name,
					HasEnd:  true,
					IsError: norm.Tool.IsError,
				})
			}
		}
	}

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

func buildExportTimeline(rawEvents []db.ListRunEventsInternalRow) []exportTimelineItem {
	var items []exportTimelineItem
	var streamKind string
	var streamSeq int64
	var streamTime time.Time
	var streamBuf strings.Builder

	flushStream := func() {
		if streamKind == "" {
			return
		}
		text := strings.TrimSpace(streamBuf.String())
		if text != "" {
			title := "Assistant"
			if streamKind == protocol.EventKindThinking {
				title = "Thinking"
			}
			items = append(items, exportTimelineItem{
				Seq:       streamSeq,
				Kind:      streamKind,
				Badge:     streamKind,
				Title:     title,
				Body:      truncateExportText(text, 32000),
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
				title := "Assistant"
				if norm.Kind == protocol.EventKindThinking {
					title = "Thinking"
				}
				if strings.TrimSpace(norm.Text.Text) != "" {
					items = append(items, exportTimelineItem{
						Seq:       ev.Seq,
						Kind:      norm.Kind,
						Badge:     norm.Kind,
						Title:     title,
						Body:      truncateExportText(norm.Text.Text, 32000),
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
							Kind:      protocol.EventKindThinking,
							Badge:     protocol.EventKindThinking,
							Title:     "Thinking",
							Body:      truncateExportText(th, 32000),
							Timestamp: ts,
						})
					}
				}
				if joined := strings.TrimSpace(strings.Join(norm.Text.Texts, "\n\n")); joined != "" {
					items = append(items, exportTimelineItem{
						Seq:       ev.Seq,
						Kind:      protocol.EventKindMessage,
						Badge:     protocol.EventKindMessage,
						Title:     "Assistant",
						Body:      truncateExportText(joined, 32000),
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
				Kind:      norm.Kind,
				Badge:     "tool_start",
				Title:     "Tool Call · " + name,
				Body:      exportToolBody(norm.Tool, norm.Tool.Args),
				Timestamp: ts,
			})

		case protocol.EventKindToolEnd:
			flushStream()
			name := norm.Tool.Name
			if name == "" {
				name = norm.Tool.CallID
			}
			title := "Tool Result · " + name
			if norm.Tool.DurationMs != nil {
				title += fmt.Sprintf(" (%dms)", *norm.Tool.DurationMs)
			}
			items = append(items, exportTimelineItem{
				Seq:       ev.Seq,
				Kind:      norm.Kind,
				Badge:     "tool_end",
				Title:     title,
				Body:      exportToolBody(norm.Tool, norm.Tool.Result),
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
					Kind:      norm.Kind,
					Badge:     "status",
					Title:     "Status · " + norm.Status.Phase,
					Body:      norm.Status.Subtype,
					Timestamp: ts,
					IsError:   norm.Status.IsError,
				})
			}

		case protocol.EventKindError:
			flushStream()
			if norm.Error != nil {
				items = append(items, exportTimelineItem{
					Seq:       ev.Seq,
					Kind:      norm.Kind,
					Badge:     "error",
					Title:     "Error",
					Body:      truncateExportText(norm.Error.Message, 8000),
					Timestamp: ts,
					IsError:   true,
				})
			}

		default:
			flushStream()
			items = append(items, exportTimelineItem{
				Seq:       ev.Seq,
				Kind:      "other",
				Badge:     "event",
				Title:     "Event",
				Body:      prettyExportJSON(ev.Payload),
				Timestamp: ts,
			})
		}
	}
	flushStream()
	return items
}

const exportToolDetailsHidden = "Input and output hidden by the agent's tool details setting."

func exportToolBody(tool *protocol.ToolEventPayload, value json.RawMessage) string {
	if tool.Redacted {
		return exportToolDetailsHidden
	}
	return prettyExportJSON(value)
}

func prettyExportJSON(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, trimmed, "", "  ") == nil {
		return truncateExportText(pretty.String(), 16000)
	}
	return truncateExportText(string(trimmed), 16000)
}

func truncateExportText(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + "\n… [truncated]"
}

var runExportTemplate = template.Must(template.New("run_export").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Baton Run Replay · {{.ShortID}}</title>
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
footer { text-align: center; color: var(--muted); font-size: 0.8rem; margin-top: 1.5rem; }
</style>
</head>
<body>
<main>
  <header>
    <h1>Baton Run Replay <span class="badge">{{.Status}}</span></h1>
    <dl class="meta">
      <div><dt>Run ID</dt><dd>{{.RunID}}</dd></div>
      {{if .IssueLabel}}<div><dt>Issue</dt><dd>{{.IssueLabel}}</dd></div>{{end}}
      <div><dt>Agent</dt><dd>{{.AgentName}} (attempt {{.Attempt}})</dd></div>
      <div><dt>Trigger</dt><dd>{{.TriggerKind}}</dd></div>
      <div><dt>Created</dt><dd>{{.CreatedAt}}</dd></div>
      {{if .StartedAt}}<div><dt>Started</dt><dd>{{.StartedAt}}</dd></div>{{end}}
      {{if .FinishedAt}}<div><dt>Finished</dt><dd>{{.FinishedAt}}</dd></div>{{end}}
      {{if .BranchName}}<div><dt>Branch</dt><dd>{{.BranchName}}</dd></div>{{end}}
      {{if .PRURL}}<div><dt>Pull Request</dt><dd>{{.PRURL}}</dd></div>{{end}}
      {{if .FailureMessage}}<div><dt>Failure</dt><dd>{{.FailureMessage}}</dd></div>{{end}}
    </dl>
  </header>

  {{if .Usage}}
  <section>
    <h2>Model Usage</h2>
    <table>
      <thead>
        <tr><th>Provider</th><th>Model</th><th>Input</th><th>Output</th><th>Cache R/W</th><th>Total</th><th>Cost (USD)</th></tr>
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
    </table>
  </section>
  {{end}}

  <section>
    <h2>Mermaid Summary</h2>
    <pre><code>{{.MermaidDiagram}}</code></pre>
  </section>

  <section>
    <h2>Event Timeline ({{len .Timeline}})</h2>
    {{if .TranscriptPurgedAt}}
      <p>A workspace administrator purged this run's event log at {{.TranscriptPurgedAt}}. Status, timing and usage are kept.</p>
    {{else if .Timeline}}
      {{range .Timeline}}
      <article class="event{{if .IsError}} error{{end}}">
        <div class="event-head">
          <strong>#{{.Seq}} · {{.Title}} <span class="badge">{{.Badge}}</span></strong>
          <span class="event-time">{{.Timestamp}}</span>
        </div>
        {{if .Body}}<pre>{{.Body}}</pre>{{end}}
      </article>
      {{end}}
    {{else}}
      <p>No events recorded for this run.</p>
    {{end}}
  </section>

  <footer>Exported from Baton at {{.GeneratedAtUTC}}</footer>
</main>
</body>
</html>
`))

func renderRunExportHTML(run db.Run, shortID, issueLabel, agentName string, rawEvents []db.ListRunEventsInternalRow, usageRows []protocol.UsageSnapshot, mermaidDiagram string, now time.Time) ([]byte, error) {
	data := exportHTMLData{
		RunID:          run.ID.String(),
		ShortID:        shortID,
		Status:         run.Status,
		IssueLabel:     issueLabel,
		AgentName:      agentName,
		TriggerKind:    run.TriggerKind,
		Attempt:        run.Attempt,
		BranchName:     run.BranchName,
		PRURL:          run.PrUrl,
		FailureMessage: PublicRunFailureMessage(run.Status, run.FailureKind, run.FailureMessage),
		CreatedAt:      run.CreatedAt.UTC().Format(time.RFC3339),
		Timeline:       buildExportTimeline(rawEvents),
		MermaidDiagram: mermaidDiagram,
		GeneratedAtUTC: now.UTC().Format(time.RFC3339),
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
