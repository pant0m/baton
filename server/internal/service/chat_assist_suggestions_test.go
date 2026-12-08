package service_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/internal/service"
	"baton/server/pkg/assist"
)

func TestAssistSuggestionsPersistAndRefresh(t *testing.T) {
	t.Parallel()
	const message = "给咖啡店写周末海报"
	const reply = "周末限定海报可以用暖色调，也可加入饮品照片。"
	const batch = `[{"label":"用暖色调","prompt":"我想看使用暖色调的咖啡店海报文案。","primary":true},{"label":"加入饮品照片","prompt":"请给我的咖啡店海报配上饮品照片。","primary":false},{"label":"制作竖版","prompt":"请把我的周末海报改成竖版。","primary":false}]`
	const newBatch = `[{"label":"改用橙色","prompt":"请把我的咖啡店海报改成橙色。","primary":false},{"label":"突出拿铁","prompt":"我想让拿铁成为咖啡店海报的主图。","primary":true},{"label":"制作方图","prompt":"请为我的周末海报做一个方形版本。","primary":false}]`
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 ||
			!strings.Contains(request.Messages[1].Content, message) || !strings.Contains(request.Messages[1].Content, reply) {
			t.Error("request must contain the latest member text and completed reply")
		}
		switch calls.Add(1) {
		case 1:
			writeAssistResponse(w, batch)
		case 2:
			for _, label := range []string{"用暖色调", "加入饮品照片", "制作竖版"} {
				if !strings.Contains(request.Messages[1].Content, label) {
					t.Errorf("refresh omitted previous label %q", label)
				}
			}
			writeAssistResponse(w, newBatch)
		default:
			writeAssistResponse(w, "{}")
		}
	}))
	defer upstream.Close()
	client, err := assist.New(upstream.URL, "fake", "")
	if err != nil {
		t.Fatal(err)
	}
	f := newRunFixture(t)
	ctx := t.Context()
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	chats.SetAssist(client)
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent, Title: "Release"})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: message})
	if err != nil {
		t.Fatal(err)
	}
	completeTestChatRun(t, f, chat.ID, sent.Run.ID, reply)

	var first service.ChatSuggestionBatch
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		first, err = chats.Suggestions(ctx, f.ws, f.owner, chat.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(first.Suggestions) == 3 {
			break
		}
	}
	if len(first.Suggestions) != 3 || !first.Suggestions[0].Primary || !first.CanRefresh || first.MessageID == nil {
		t.Fatalf("first stored batch: %+v", first)
	}
	refreshed, err := chats.RefreshSuggestions(ctx, f.ws, f.owner, chat.ID, *first.MessageID)
	if err != nil || len(refreshed.Suggestions) != 3 || refreshed.Suggestions[1].Label != "突出拿铁" || !refreshed.Suggestions[1].Primary {
		t.Fatalf("refreshed batch: %+v, %v", refreshed, err)
	}
	if _, err := chats.RefreshSuggestions(ctx, f.ws, f.owner, chat.ID, *first.MessageID); !errors.Is(err, service.ErrChatAssistFailed) {
		t.Fatalf("invalid upstream refresh: %v", err)
	}
	stored, err := chats.Suggestions(ctx, f.ws, f.owner, chat.ID)
	if err != nil || len(stored.Suggestions) != 3 || stored.Suggestions[1] != refreshed.Suggestions[1] {
		t.Fatalf("stored batch after failed refresh: %+v, %v", stored, err)
	}
}

func TestAssistSuggestionsPendingAndFailureClearsPending(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()
	client, err := assist.New(upstream.URL, "fake", "")
	if err != nil {
		t.Fatal(err)
	}

	f := newRunFixture(t)
	ctx := t.Context()
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	chats.SetAssist(client)
	var eventsMu atomic.Int32
	chats.SetPublisher(testEventPublisher(func(evt service.Event) {
		if evt.Type == service.EventChatMessageChanged {
			eventsMu.Add(1)
		}
	}))

	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent, Title: "Pending test"})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{Body: "Check deploy"})
	if err != nil {
		t.Fatal(err)
	}
	completeTestChatRun(t, f, chat.ID, sent.Run.ID, "Deploy looks healthy.")

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("assist upstream was not called")
	}

	beforeEvents := eventsMu.Load()
	during, err := chats.Suggestions(ctx, f.ws, f.owner, chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !during.Pending || len(during.Suggestions) != 0 {
		t.Fatalf("expected Pending=true while assist is in flight, got %+v", during)
	}

	close(release)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		after, err := chats.Suggestions(ctx, f.ws, f.owner, chat.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !after.Pending && eventsMu.Load() > beforeEvents {
			return
		}
	}
	t.Fatalf("expected pending to clear and EventChatMessageChanged to fire on assist failure")
}
