package protocol

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestEnvelopeRoundTrip(t *testing.T) {
	t.Run("heartbeat", func(t *testing.T) {
		checkEnvelope[HeartbeatPayload](t, TypeHeartbeat, `{
			"type":"daemon:heartbeat",
			"payload":{
				"runtime_id":"00000000-0000-4000-8000-000000000001",
				"generation":3,
				"active_run_ids":["00000000-0000-4000-8000-000000000002"],
				"sent_at":"2026-11-27T04:00:00Z"
			}
		}`)
	})
	t.Run("heartbeat acknowledgement", func(t *testing.T) {
		checkEnvelope[HeartbeatAckPayload](t, TypeHeartbeatAck, `{
			"type":"daemon:heartbeat_ack",
			"payload":{"server_time":"2026-11-27T04:00:00Z","online":true}
		}`)
	})
	t.Run("task available", func(t *testing.T) {
		checkEnvelope[TaskAvailablePayload](t, TypeTaskAvailable, `{
			"type":"daemon:task_available",
			"payload":{
				"workspace_id":"00000000-0000-4000-8000-000000000001",
				"runtime_id":"00000000-0000-4000-8000-000000000002"
			}
		}`)
	})
	t.Run("cancel run", func(t *testing.T) {
		checkEnvelope[CancelRunPayload](t, TypeCancelRun, `{
			"type":"daemon:cancel_run",
			"payload":{"run_id":"00000000-0000-4000-8000-000000000001","reason":"cancelled by member"}
		}`)
	})
	t.Run("RPC request", func(t *testing.T) {
		request := checkEnvelope[RPCRequestPayload](t, TypeRPCRequest, `{
			"type":"daemon:rpc_request","request_id":"request-1",
			"payload":{"method":"fs.list_dirs","params":{"path":"/home/daemon"}}
		}`)
		if request.Method != RPCBrowseDirs {
			t.Fatalf("RPC method = %q, want %q", request.Method, RPCBrowseDirs)
		}
		checkJSONRoundTrip[BrowseDirsRequest](t, string(request.Params))
	})
	t.Run("RPC response", func(t *testing.T) {
		response := checkEnvelope[RPCResponsePayload](t, TypeRPCResponse, `{
			"type":"daemon:rpc_response","request_id":"request-1",
			"payload":{"ok":true,"result":{
				"current_path":"/home/daemon","parent_path":"/home","home_path":"/home/daemon",
				"entries":[{"name":"work","path":"/home/daemon/work"}],"truncated":true
			}}
		}`)
		checkJSONRoundTrip[BrowseDirsResponse](t, string(response.Result))
	})
	t.Run("RPC error", func(t *testing.T) {
		checkEnvelope[RPCResponsePayload](t, TypeRPCResponse, `{
			"type":"daemon:rpc_response","request_id":"request-2",
			"payload":{"ok":false,"error":{"code":"path_denied","message":"Path is outside the allowed roots"}}
		}`)
	})
	t.Run("omitted envelope fields", func(t *testing.T) {
		checkJSONRoundTrip[Envelope](t, `{"type":"daemon:heartbeat_ack"}`)
	})
}

func TestRPCPayloadRoundTrip(t *testing.T) {
	checkJSONRoundTrip[BrowseDirsRequest](t, `{}`)
	checkJSONRoundTrip[RPCRequestPayload](t, `{"method":"skills.scan"}`)
	checkJSONRoundTrip[RPCRequestPayload](t, `{"method":"skills.read","params":{"candidate_id":"opaque"}}`)
	checkJSONRoundTrip[RPCRequestPayload](t, `{"method":"agent.generate","params":{"prompt":"Draft a reviewer"}}`)
	if RPCScanSkills != "skills.scan" || RPCReadSkill != "skills.read" || RPCGenerateAgent != "agent.generate" {
		t.Fatalf("unexpected RPC method names: %q, %q, %q", RPCScanSkills, RPCReadSkill, RPCGenerateAgent)
	}

	checkJSONRoundTrip[ScanSkillsResponse](t, `{
		"skills":[{"candidate_id":"opaque","name":"Review","description":"Review code","file_count":1,"total_bytes":20}]
	}`)
	checkJSONRoundTrip[ReadSkillRequest](t, `{"candidate_id":"opaque"}`)
	checkJSONRoundTrip[ReadSkillResponse](t, `{
		"skill":{
			"id":"00000000-0000-4000-8000-000000000001","name":"Review","description":"Review code",
			"content":"Read the diff","files":[{"rel_path":"references/checklist.md","content":"Check tests"}]
		}
	}`)
	checkJSONRoundTrip[GenerateAgentRequest](t, `{
		"prompt":"Draft a reviewer","existing_skills":[
			{"id":"00000000-0000-4000-8000-000000000001","name":"Review","description":"Review code"}
		]
	}`)
	checkJSONRoundTrip[GenerateAgentResponse](t, `{
		"name":"Reviewer","description":"Reviews code","instructions":"Read the diff",
		"suggested_skill_ids":["00000000-0000-4000-8000-000000000001"]
	}`)
}

func TestExecutionBundleRoundTrip(t *testing.T) {
	checkJSONRoundTrip[RunExecutionBundle](t, `{
		"run":{
			"id":"00000000-0000-4000-8000-000000000001","workspace_id":"00000000-0000-4000-8000-000000000002",
			"issue_id":"00000000-0000-4000-8000-000000000003","agent_id":"00000000-0000-4000-8000-000000000004",
			"runtime_id":"00000000-0000-4000-8000-000000000005","attempt":2,"trigger_kind":"assignment",
			"generation":3,"session_id":"00000000-0000-4000-8000-000000000006"
		},
		"run_token":"test-token","run_token_expires_at":"2026-11-27T05:00:00Z",
		"issue":{
			"id":"00000000-0000-4000-8000-000000000003","identifier":"BAT-1","title":"Review task",
			"description":"Check the changes","status_key":"in_progress","priority":"high",
			"project_id":"00000000-0000-4000-8000-000000000007","parent_id":null
		},
		"project":{
			"id":"00000000-0000-4000-8000-000000000007","name":"Baton","resources":[
				{
					"id":"00000000-0000-4000-8000-000000000008","kind":"repository","label":"Source","position":1,
					"url":"https://example.test/baton.git","git_ref":"main"
				},
				{
					"id":"00000000-0000-4000-8000-000000000009","kind":"local_directory","label":"Local","position":2,
					"machine_id":"machine-1","path":"/home/daemon/work","mode":"in_place"
				}
			]
		},
		"agent":{
			"id":"00000000-0000-4000-8000-000000000004","name":"Reviewer","instructions":"Read the diff",
			"model":"test-model","thinking_level":"low","env_vars":{"LANG":"en_US.UTF-8"},"custom_args":["--verbose"]
		},
		"skills":[{
			"id":"00000000-0000-4000-8000-000000000010","name":"Review","description":"Review code",
			"content":"Read the diff","files":[{"rel_path":"references/checklist.md","content":"Check tests"}]
		}],
		"workspace_mcp_servers":[{
			"name":"review-tools","transport":"stdio","description":"Workspace tools","command":"review",
			"args":["serve"],"env":{"MODE":"review"},"cwd":"/home/daemon/work"
		}],
		"agent_private_mcp_servers":[{
			"name":"review-tools","transport":"http","url":"https://example.test/mcp",
			"headers":{"Authorization":"Bearer test-token"}
		}]
	}`)
}

func TestUsageCostRoundTrip(t *testing.T) {
	const usageFields = `"provider":"test-provider","model":"test-model","input_tokens":10,
		"output_tokens":4,"cache_read_tokens":2,"cache_write_tokens":3,"total_tokens":19,"observation_seq":7`
	unknown := checkJSONRoundTrip[UsageSnapshot](t, `{`+usageFields+`,"cost_usd":null}`)
	free := checkJSONRoundTrip[UsageSnapshot](t, `{`+usageFields+`,"cost_usd":0}`)
	if unknown.CostUSD != nil || free.CostUSD == nil || *free.CostUSD != 0 {
		t.Fatalf("cost must distinguish unknown from measured zero: unknown=%+v free=%+v", unknown, free)
	}
}

func TestRuntimeGenerationAndRunAcknowledgements(t *testing.T) {
	const registration = `"machine_id":"machine-1","machine_name":"Build Host",
		"boot_id":"00000000-0000-4000-8000-000000000001","daemon_secret":"test-secret",
		"runtimes":[{"cli_kind":"test-cli","cli_version":"1.0","max_concurrency":2}]`
	checkJSONRoundTrip[RegisterRequest](t, `{`+registration+`}`)
	checkJSONRoundTrip[RegisterRequest](t, `{`+registration+`,"expected_generation":0}`)
	checkJSONRoundTrip[RunHeartbeatResponse](t, `{
		"run_id":"00000000-0000-4000-8000-000000000002","status":"running",
		"cancel_requested":true,"lease_until":"2026-11-27T04:03:00Z"
	}`)
	checkJSONRoundTrip[EventsBatchResponse](t, `{"inserted":2,"acked_seq":7}`)
}

func TestUnknownFields(t *testing.T) {
	const base = `{"type":"daemon:rpc_request","request_id":"request-1","payload":{"method":"skills.read","params":{"candidate_id":"opaque","extra":true}}}`
	const extended = `{"type":"daemon:rpc_request","request_id":"request-1","payload":{"method":"skills.read","params":{"candidate_id":"opaque","extra":true}},"version":2}`

	want := checkJSONRoundTrip[Envelope](t, base)
	got := decodeJSON[Envelope](t, extended)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown envelope field changed the decoded value: got %+v, want %+v", got, want)
	}

	request := decodeJSON[RPCRequestPayload](t, string(got.Payload))
	params := decodeJSON[ReadSkillRequest](t, string(request.Params))
	if request.Method != RPCReadSkill || params.CandidateID != "opaque" {
		t.Fatalf("unknown RPC param changed the decoded request: %s %+v", request.Method, params)
	}
}

func checkEnvelope[T any](t *testing.T, messageType, wire string) T {
	t.Helper()
	envelope := checkJSONRoundTrip[Envelope](t, wire)
	if envelope.Type != messageType {
		t.Fatalf("envelope type = %q, want %q", envelope.Type, messageType)
	}
	return checkJSONRoundTrip[T](t, string(envelope.Payload))
}

func checkJSONRoundTrip[T any](t *testing.T, wire string) T {
	t.Helper()
	decoded := decodeJSON[T](t, wire)
	encoded, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("marshal %T: %v", decoded, err)
	}
	if !reflect.DeepEqual(decodeJSON[any](t, string(encoded)), decodeJSON[any](t, wire)) {
		t.Fatalf("round trip for %T:\ngot  %s\nwant %s", decoded, encoded, wire)
	}
	return decoded
}

func decodeJSON[T any](t *testing.T, wire string) T {
	t.Helper()
	var message T
	if err := json.Unmarshal([]byte(wire), &message); err != nil {
		t.Fatalf("unmarshal %T: %v", message, err)
	}
	return message
}
