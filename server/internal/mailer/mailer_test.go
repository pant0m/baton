package mailer_test

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"baton/server/internal/config"
	"baton/server/internal/mailer"
)

func TestResendSenderDeliversAndHandlesErrors(t *testing.T) {
	var gotAuth, gotContentType string
	var gotBody map[string]any
	status := http.StatusOK

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/emails" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"id":"email_123"}`))
	}))
	defer srv.Close()

	sender := mailer.NewFromConfig(config.Config{
		ResendAPIKey: "re_test_key_999",
		ResendAPIURL: srv.URL,
		SMTPFrom:     "Baton Team <login@example.com>",
	}, srv.Client())
	if mailer.IsNoop(sender) {
		t.Fatal("expected ResendSender, got noop")
	}

	if err := sender.SendVerificationCode(t.Context(), "alice@example.com", "654321", "en"); err != nil {
		t.Fatalf("SendVerificationCode via Resend: %v", err)
	}
	if gotAuth != "Bearer re_test_key_999" || gotContentType != "application/json" {
		t.Fatalf("headers = (%q, %q)", gotAuth, gotContentType)
	}
	if gotBody["from"] != "Baton Team <login@example.com>" || !strings.Contains(gotBody["text"].(string), "654321") {
		t.Fatalf("unexpected Resend body: %#v", gotBody)
	}

	status = http.StatusBadGateway
	if err := sender.SendVerificationCode(t.Context(), "alice@example.com", "654321", "en"); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("expected HTTP 502 error, got %v", err)
	}
}

func TestSMTPSenderDeliversWithAuthAndMessageBody(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	type capturedMail struct {
		authed bool
		from   string
		rcpt   string
		data   string
	}
	capturedCh := make(chan capturedMail, 1)

	serveSMTP := func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		writeLine := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }

		writeLine("220 localhost ESMTP")
		var mail capturedMail
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			trimmed := strings.TrimSpace(line)
			upper := strings.ToUpper(trimmed)
			switch {
			case strings.HasPrefix(upper, "EHLO") || strings.HasPrefix(upper, "HELO"):
				writeLine("250-localhost")
				writeLine("250 AUTH PLAIN")
			case strings.HasPrefix(upper, "AUTH PLAIN"):
				mail.authed = true
				writeLine("235 2.7.0 Authentication successful")
			case strings.HasPrefix(upper, "MAIL FROM:"):
				mail.from = trimmed
				writeLine("250 OK")
			case strings.HasPrefix(upper, "RCPT TO:"):
				mail.rcpt = trimmed
				writeLine("250 OK")
			case upper == "DATA":
				writeLine("354 End data with <CR><LF>.<CR><LF>")
				var body strings.Builder
				for {
					dl, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if dl == ".\r\n" || dl == ".\n" {
						break
					}
					body.WriteString(dl)
				}
				mail.data = body.String()
				writeLine("250 OK: queued")
			case upper == "QUIT":
				writeLine("221 Bye")
				capturedCh <- mail
				return
			default:
				writeLine("250 OK")
			}
		}
	}
	go func() {
		for range 2 {
			serveSMTP()
		}
	}()

	sender := mailer.NewFromConfig(config.Config{
		SMTPHost: "127.0.0.1",
		SMTPPort: port,
		SMTPUser: "mailer-user",
		SMTPPass: "mailer-pass",
		SMTPFrom: "Baton Auth <auth@example.com>",
	}, nil)
	if mailer.IsNoop(sender) {
		t.Fatal("expected SMTPSender, got noop")
	}

	if err := sender.SendVerificationCode(t.Context(), "bob@example.com", "112233", "en"); err != nil {
		t.Fatalf("SendVerificationCode via SMTP: %v", err)
	}
	got := <-capturedCh
	if !got.authed {
		t.Fatal("expected SMTP AUTH PLAIN")
	}
	if !strings.Contains(got.from, "<auth@example.com>") || !strings.Contains(got.rcpt, "<bob@example.com>") {
		t.Fatalf("unexpected envelope (%q -> %q)", got.from, got.rcpt)
	}
	if !strings.Contains(got.data, "Subject: Your Baton sign-in code is 112233") || !strings.Contains(got.data, "112233") {
		t.Fatalf("unexpected SMTP data:\n%s", got.data)
	}

	const inviteURL = "https://example.com/invite/bati_sample"
	if err := sender.SendWorkspaceInvite(t.Context(), "invitee@example.com", "Example Workspace", "Alice", "member", inviteURL); err != nil {
		t.Fatalf("SendWorkspaceInvite via SMTP: %v", err)
	}
	invite := <-capturedCh
	if !strings.Contains(invite.rcpt, "<invitee@example.com>") ||
		!strings.Contains(invite.data, "Subject: You're invited to join Example Workspace on Baton") ||
		!strings.Contains(invite.data, "Alice invited you to join Example Workspace on Baton as member.") ||
		!strings.Contains(invite.data, inviteURL) {
		t.Fatalf("unexpected SMTP invitation: %+v", invite)
	}

	noop := mailer.NewFromConfig(config.Config{AppURL: url.URL{Scheme: "http", Host: "127.0.0.1:3000"}}, nil)
	if !mailer.IsNoop(noop) {
		t.Fatal("expected NoopSender when neither Resend nor SMTP is configured")
	}
}

func TestAccountDeletionCodeEmailIsLocalizedAndDistinctFromSignIn(t *testing.T) {
	var subjects, texts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Subject, Text string }
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		subjects = append(subjects, payload.Subject)
		texts = append(texts, payload.Text)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	sender := mailer.NewFromConfig(config.Config{ResendAPIKey: "re_test_key", ResendAPIURL: srv.URL}, srv.Client())

	for _, language := range []string{"en", "zh-CN"} {
		if err := sender.SendAccountDeletionCode(t.Context(), "alice@example.com", "246810", language); err != nil {
			t.Fatalf("SendAccountDeletionCode(%s): %v", language, err)
		}
	}
	if err := sender.SendVerificationCode(t.Context(), "alice@example.com", "246810", "en"); err != nil {
		t.Fatal(err)
	}
	if len(subjects) != 3 || subjects[0] != "Your Baton account deletion code is 246810" ||
		subjects[1] != "接力账号注销验证码：246810" || subjects[2] == subjects[0] {
		t.Fatalf("subjects = %q", subjects)
	}
	if !strings.Contains(texts[0], "delete your Baton account") || !strings.Contains(texts[1], "注销你的接力账号") ||
		!strings.Contains(texts[0], "246810") || !strings.Contains(texts[1], "246810") {
		t.Fatalf("bodies = %q", texts)
	}
}
