package cursor

import (
	"encoding/json"
	"slices"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/hookrelay"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindCursor, binary, streamcli.Command{
		Args:       []string{"--print", "--output-format", "stream-json", "--force"},
		Approve:    "--force",
		Model:      true,
		Steerable:  true,
		Resume:     "--resume",
		Fallback:   "agent",
		Aliases:    []string{"-p", "-f", "--stream-partial-output", "--continue"},
		Decode:     decode,
		PrepareRun: prepareHookRelay,
	})
}

func buildCursorHooksJSON(cliPath string) ([]byte, error) {
	cmd := hookrelay.ShellQuote(cliPath, "hook-relay")
	entry := []map[string]any{{"command": cmd, "timeout": 10}}
	payload := map[string]any{
		"version": 1,
		"hooks": map[string]any{
			"postToolUse":        entry,
			"postToolUseFailure": entry,
		},
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func prepareHookRelay(opts agent.RunOptions, baseEnv []string) (streamcli.RunPreparation, error) {
	var prep streamcli.RunPreparation
	cliPath := strings.TrimSpace(opts.BatonEnv.CLIPath)
	workDir := strings.TrimSpace(opts.WorkDir)
	if opts.Container != nil || cliPath == "" || workDir == "" {
		return prep, nil
	}

	hooksJSON, err := buildCursorHooksJSON(cliPath)
	if err != nil {
		return prep, err
	}

	envMap := make(map[string]string, len(baseEnv))
	for _, entry := range baseEnv {
		if k, v, ok := strings.Cut(entry, "="); ok && k != "" {
			envMap[k] = v
		}
	}

	staged, stageCleanup, gitEnv, err := hookrelay.StageHookConfig(workDir, ".cursor", "hooks.json", hooksJSON, "hook-relay", envMap)
	if err != nil || !staged {
		return prep, err
	}

	relay, err := hookrelay.NewServer(hookrelay.FormatCursor)
	if err != nil {
		stageCleanup()
		return prep, err
	}
	if opts.SessionID != "" {
		relay.BindSessionID(opts.SessionID)
	}

	gitKeys := make([]string, 0, len(gitEnv))
	for k := range gitEnv {
		gitKeys = append(gitKeys, k)
	}
	slices.Sort(gitKeys)
	extraEnv := make([]string, 0, len(gitKeys)+2)
	for _, k := range gitKeys {
		extraEnv = append(extraEnv, k+"="+gitEnv[k])
	}
	extraEnv = append(extraEnv, relay.Env()...)

	prep.ExtraEnv = extraEnv
	prep.ExtraSecrets = []string{relay.Token()}
	prep.Cleanup = func() {
		_ = relay.Close()
		stageCleanup()
	}
	prep.Wrap = func(s agent.Session, r *agent.Redactor) agent.Session {
		return hookrelay.WrapSession(s, relay, r)
	}
	return prep, nil
}

func decode(o *streamcli.Output, r streamcli.Record) {
	streamcli.MessageEvent(o, r)
	if r.String("type") != "tool_call" {
		return
	}
	id := r.String("call_id")
	tools := r.Object("tool_call")
	for name := range tools {
		call := tools.Object(name)
		switch r.String("subtype") {
		case "started":
			o.ToolStart(id, name, call["args"])
		case "completed":
			o.ToolEnd(id, name, call["result"], call.Object("result")["error"] != nil)
		}
	}
}
