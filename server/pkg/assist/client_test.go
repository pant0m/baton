package assist

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDisabledClientSendsNothing(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer upstream.Close()
	client, err := New(upstream.URL+"/v1", "", "")
	if err != nil || client.Enabled() {
		t.Fatalf("partially configured client is enabled: %v", err)
	}
	if _, err := client.Title(t.Context(), uuid.New(), "private text"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled title: %v", err)
	}
	if _, err := client.Suggestions(t.Context(), uuid.New(), "private text", "private reply", nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled suggestions: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("disabled client contacted upstream")
	}
}

func TestAssistTitleAndSuggestions(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("unexpected upstream request")
		}
		var in struct {
			Model    string `json:"model"`
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Model != "test-model" || len(in.Messages) != 2 {
			t.Errorf("upstream request metadata: %v", err)
			w.WriteHeader(400)
			return
		}
		switch calls.Add(1) {
		case 1:
			if !strings.Contains(in.Messages[1].Content, "咖啡店") {
				t.Error("title request omitted the first message")
			}
			writeCompletion(w, "```markdown\n# 标题：**「[咖啡店宣传语](https://example.test)」**\n```")
		case 2:
			if !strings.Contains(in.Messages[1].Content, "现有文案") || !strings.Contains(in.Messages[1].Content, "周末推广") {
				t.Error("suggestion request omitted the current turn")
			}
			writeCompletion(w, validSuggestions)
		default:
			if !strings.Contains(in.Messages[1].Content, "换个语气") {
				t.Error("refresh request omitted the previous labels")
			}
			writeCompletion(w, strings.Replace(validSuggestions, "换个语气", "加入限时优惠", 1))
		}
	}))
	defer upstream.Close()
	client, err := New(upstream.URL+"/v1", "test-model", "test-key")
	if err != nil {
		t.Fatal(err)
	}
	chat := uuid.New()
	if got, err := client.Title(t.Context(), chat, "为咖啡店写宣传语"); got != "咖啡店宣传语" || err != nil {
		t.Fatalf("title = %q, %v", got, err)
	}
	suggestions, err := client.Suggestions(t.Context(), chat, "周末推广", "现有文案", nil)
	if err != nil || len(suggestions) != 3 || suggestions[0].Label != "换个语气" || !suggestions[1].Primary {
		t.Fatalf("suggestions = %+v, %v", suggestions, err)
	}
	next, err := client.Suggestions(t.Context(), chat, "周末推广", "现有文案", []string{suggestions[0].Label})
	if err != nil || len(next) != 3 || next[0].Label != "加入限时优惠" {
		t.Fatalf("refresh = %+v, %v", next, err)
	}
}

func TestAssistRejectsInvalidBatchesAndTimesOut(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		previous     []string
	}{
		{name: "malformed JSON", output: "{incorrect}"},
		{name: "wrong count", output: "[]"},
		{name: "no primary", output: strings.ReplaceAll(validSuggestions, `"primary":true`, `"primary":false`)},
		{name: "reuses previous label", output: validSuggestions, previous: []string{"换个语气"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeCompletion(w, tc.output)
			}))
			defer upstream.Close()
			client, err := New(upstream.URL, "test", "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.Suggestions(t.Context(), uuid.New(), "message", "reply", tc.previous); !errors.Is(err, ErrInvalidOutput) {
				t.Fatalf("invalid output error = %v", err)
			}
		})
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(200 * time.Millisecond):
			writeCompletion(w, validSuggestions)
		}
	}))
	defer upstream.Close()
	client, err := New(upstream.URL, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err := client.Suggestions(ctx, uuid.New(), "message", "reply", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout = %v", err)
	}
}

func TestAssistLimitsConcurrentRequests(t *testing.T) {
	started := make(chan struct{}, 6)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-release:
			writeCompletion(w, "A title")
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()
	client, err := New(upstream.URL, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	chat := uuid.New()
	done := make(chan error, 6)
	start := func(id uuid.UUID) {
		go func() {
			_, err := client.Title(t.Context(), id, "Sample")
			done <- err
		}()
	}
	waitForStart := func() {
		t.Helper()
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("request never started")
		}
	}
	checkBlocked := func() {
		t.Helper()
		select {
		case <-started:
			t.Fatal("request bypassed the concurrency limit")
		case <-time.After(30 * time.Millisecond):
		}
	}
	start(chat)
	waitForStart()
	start(chat)
	checkBlocked()
	for range 4 {
		start(uuid.New())
	}
	for range 3 {
		waitForStart()
	}
	checkBlocked()
	close(release)
	for range 6 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

const validSuggestions = `[{"label":"**换个语气**","prompt":"我想要语气更活泼的咖啡店文案。","primary":false},{"label":"加门店信息","prompt":"帮我加上咖啡店地址和营业时间。","primary":true},{"label":"改成海报","prompt":"我想把这段咖啡店文案整理成海报。","primary":false}]`

func writeCompletion(w http.ResponseWriter, content string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
}

func TestAssistAcceptsSuggestionsWrappedInAnObject(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeCompletion(w, `{"suggestions":[{"label":"确认执行","prompt":"确认，按预览执行。","primary":true},{"label":"指定模型","prompt":"请改用更快的模型。","primary":false},{"label":"多给几版","prompt":"请多给三版备选。","primary":false}]}`)
	}))
	defer upstream.Close()
	client, err := New(upstream.URL, "test-model", "")
	if err != nil {
		t.Fatal(err)
	}
	suggestions, err := client.Suggestions(t.Context(), uuid.New(), "message", "reply", nil)
	if err != nil || len(suggestions) != 3 || suggestions[0].Label != "确认执行" {
		t.Fatalf("wrapped suggestions = %#v, %v", suggestions, err)
	}
}

func TestAssistAllowsSlowSuggestionsAndTitles(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(6 * time.Second)
		if calls.Add(1) == 1 {
			writeCompletion(w, "慢速标题")
			return
		}
		writeCompletion(w, `[{"label":"甲","prompt":"甲。","primary":true},{"label":"乙","prompt":"乙。","primary":false},{"label":"丙","prompt":"丙。","primary":false}]`)
	}))
	defer upstream.Close()
	client, err := New(upstream.URL, "test-model", "")
	if err != nil {
		t.Fatal(err)
	}
	if title, err := client.Title(t.Context(), uuid.New(), "message"); err != nil || title != "慢速标题" {
		t.Fatalf("slow title = %q, %v", title, err)
	}
	if suggestions, err := client.Suggestions(t.Context(), uuid.New(), "message", "reply", nil); err != nil || len(suggestions) != 3 {
		t.Fatalf("slow suggestions = %#v, %v", suggestions, err)
	}
}

func TestFailureReasonNamesTheCategoryOnly(t *testing.T) {
	cases := map[error]string{
		context.DeadlineExceeded: "timeout",
		ErrInvalidOutput:         "invalid_output",
		ErrDisabled:              "disabled",
		&StatusError{Code: 429}:  "http_429",
		errors.New("assist request failed: dial tcp"): "request_failed",
	}
	for err, want := range cases {
		if got := FailureReason(err); got != want {
			t.Errorf("FailureReason(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestAssistClipsLongReplyHeadAndTail(t *testing.T) {
	var sentReply string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Messages []struct{ Role, Content string } `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(400)
			return
		}
		var payload struct {
			Reply string `json:"reply"`
		}
		if err := json.Unmarshal([]byte(in.Messages[1].Content), &payload); err != nil {
			t.Errorf("decode user payload: %v", err)
			w.WriteHeader(400)
			return
		}
		sentReply = payload.Reply
		writeCompletion(w, validSuggestions)
	}))
	defer upstream.Close()
	client, err := New(upstream.URL, "test-model", "")
	if err != nil {
		t.Fatal(err)
	}
	longReply := "HEAD_MARKER " + strings.Repeat("中", 9500) + " TAIL_NEXT_STEP_MARKER"
	if _, err := client.Suggestions(t.Context(), uuid.New(), "帮我看方案", longReply, nil); err != nil {
		t.Fatalf("suggestions failed: %v", err)
	}
	if len([]rune(sentReply)) > 8000 {
		t.Fatalf("reply runes = %d, want <= 8000", len([]rune(sentReply)))
	}
	if !strings.Contains(sentReply, "HEAD_MARKER") || !strings.Contains(sentReply, "TAIL_NEXT_STEP_MARKER") {
		t.Fatalf("expected both head and tail markers preserved in clipped reply (len=%d)", len([]rune(sentReply)))
	}
}

func TestAssistDecodesProseWrappedAndTrailingTokenOutput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		output string
	}{
		{
			name:   "prose before fenced json",
			output: "Here are three suggested follow-ups:\n```json\n" + validSuggestions + "\n```\nHope this helps!",
		},
		{
			name:   "trailing prose and duplicate block",
			output: validSuggestions + "\nNote: generated for latest turn.\n" + validSuggestions,
		},
		{
			name:   "leading prose before object wrapper",
			output: `Sure! {"suggestions":` + validSuggestions + `} trailing text`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeCompletion(w, tc.output)
			}))
			defer upstream.Close()
			client, err := New(upstream.URL, "test-model", "")
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.Suggestions(t.Context(), uuid.New(), "周末推广", "现有文案", nil)
			if err != nil || len(got) != 3 || !got[1].Primary {
				t.Fatalf("got = %+v, err = %v", got, err)
			}
		})
	}
}
