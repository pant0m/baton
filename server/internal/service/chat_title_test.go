package service_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"baton/server/internal/service"
	"baton/server/pkg/assist"
)

func TestAssistTitleCompareAndSet(t *testing.T) {
	t.Parallel()
	const message = "帮我为咖啡店写适合周末推广的宣传语"
	const title = "周末咖啡店宣传语"
	for _, manual := range []bool{false, true} {
		name := "automatic"
		if manual {
			name = "member saved the same text during generation"
		}
		t.Run(name, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				select {
				case <-release:
					writeAssistResponse(w, title)
				case <-r.Context().Done():
				}
			}))
			defer upstream.Close()
			client, err := assist.New(upstream.URL, "fake", "")
			if err != nil {
				t.Fatal(err)
			}

			f := newRunFixture(t)
			chats, chat := newRunChat(t, f)
			chats.SetAssist(client)
			ctx := t.Context()
			if _, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: message}); err != nil {
				t.Fatal(err)
			}
			readTitle := func() string {
				t.Helper()
				detail, err := chats.Get(ctx, f.ws, f.owner, chat.ID, service.ChatGetInput{})
				if err != nil {
					t.Fatal(err)
				}
				return detail.Chat.Title
			}
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("assistant title request did not start")
			}
			if got := readTitle(); got != message {
				t.Fatalf("immediate title = %q", got)
			}
			if manual {
				if _, err := chats.UpdateTitle(ctx, f.ws, f.owner, chat.ID, message); err != nil {
					t.Fatal(err)
				}
			}
			close(release)
			if manual {
				for range 20 {
					if got := readTitle(); got != message {
						t.Fatalf("assistant overwrote a member's title: %q", got)
					}
					time.Sleep(10 * time.Millisecond)
				}
				return
			}
			for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if readTitle() == title {
					return
				}
			}
			t.Fatalf("assistant title was not saved: %q", readTitle())
		})
	}
}

func writeAssistResponse(w http.ResponseWriter, content string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}})
}
