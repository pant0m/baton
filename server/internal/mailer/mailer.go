package mailer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"baton/server/internal/config"
	"baton/server/internal/locale"
)

const (
	defaultFromAddress = "Baton <noreply@baton.local>"
	defaultSendTimeout = 10 * time.Second
)

type Sender interface {
	SendVerificationCode(ctx context.Context, toEmail, code, language string) error
	SendAccountDeletionCode(ctx context.Context, toEmail, code, language string) error
	SendWorkspaceInvite(ctx context.Context, toEmail, workspaceName, inviterName, role, inviteURL string) error
}

type noopSender struct{}

func (noopSender) SendVerificationCode(context.Context, string, string, string) error { return nil }

func (noopSender) SendAccountDeletionCode(context.Context, string, string, string) error { return nil }

func (noopSender) SendWorkspaceInvite(ctx context.Context, toEmail, workspaceName, inviterName, role, _ string) error {
	slog.InfoContext(ctx, "workspace invite email delivery unavailable", "recipient", toEmail, "workspace", workspaceName, "inviter", inviterName, "role", role)
	return nil
}

func IsNoop(s Sender) bool {
	if s == nil {
		return true
	}
	_, ok := s.(noopSender)
	return ok
}

func NewFromConfig(cfg config.Config, httpClient *http.Client) Sender {
	from := strings.TrimSpace(cfg.SMTPFrom)
	if from == "" {
		from = defaultFromAddress
	}
	if strings.TrimSpace(cfg.ResendAPIKey) != "" {
		apiURL := strings.TrimRight(strings.TrimSpace(cfg.ResendAPIURL), "/")
		if apiURL == "" {
			apiURL = "https://api.resend.com"
		}
		if httpClient == nil {
			httpClient = &http.Client{Timeout: defaultSendTimeout}
		}
		return &ResendSender{
			APIKey: strings.TrimSpace(cfg.ResendAPIKey),
			APIURL: apiURL,
			From:   from,
			Client: httpClient,
		}
	}
	if strings.TrimSpace(cfg.SMTPHost) != "" {
		port := cfg.SMTPPort
		if port <= 0 {
			port = 587
		}
		return &SMTPSender{
			Host: strings.TrimSpace(cfg.SMTPHost),
			Port: port,
			User: cfg.SMTPUser,
			Pass: cfg.SMTPPass,
			From: from,
		}
	}
	return noopSender{}
}

type ResendSender struct {
	APIKey string
	APIURL string
	From   string
	Client *http.Client
}

func (s *ResendSender) SendVerificationCode(ctx context.Context, toEmail, code, language string) error {
	subject, body := verificationCodeMessage(code, language)
	return s.send(ctx, toEmail, subject, body)
}

func (s *ResendSender) SendAccountDeletionCode(ctx context.Context, toEmail, code, language string) error {
	subject, body := accountDeletionCodeMessage(code, language)
	return s.send(ctx, toEmail, subject, body)
}

func (s *ResendSender) SendWorkspaceInvite(ctx context.Context, toEmail, workspaceName, inviterName, role, inviteURL string) error {
	subject, body := workspaceInviteMessage(workspaceName, inviterName, role, inviteURL)
	return s.send(ctx, toEmail, subject, body)
}

func (s *ResendSender) send(ctx context.Context, toEmail, subject, message string) error {
	toEmail = sanitizeHeaderLine(toEmail)
	from := sanitizeHeaderLine(s.From)
	if from == "" {
		from = defaultFromAddress
	}
	apiURL := strings.TrimRight(s.APIURL, "/")
	if apiURL == "" {
		apiURL = "https://api.resend.com"
	}
	payload := map[string]any{
		"from":    from,
		"to":      []string{toEmail},
		"subject": subject,
		"text":    message,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode resend email payload: %w", err)
	}
	sendCtx, cancel := context.WithTimeout(ctx, defaultSendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, apiURL+"/emails", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build resend email request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+s.APIKey)
	req.Header.Set("Content-Type", "application/json")
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: defaultSendTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("send email via resend: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("resend API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

type SMTPSender struct {
	Host string
	Port int
	User string
	Pass string
	From string
}

func (s *SMTPSender) SendVerificationCode(ctx context.Context, toEmail, code, language string) error {
	subject, body := verificationCodeMessage(code, language)
	return s.send(ctx, toEmail, subject, body)
}

func (s *SMTPSender) SendAccountDeletionCode(ctx context.Context, toEmail, code, language string) error {
	subject, body := accountDeletionCodeMessage(code, language)
	return s.send(ctx, toEmail, subject, body)
}

func (s *SMTPSender) SendWorkspaceInvite(ctx context.Context, toEmail, workspaceName, inviterName, role, inviteURL string) error {
	subject, body := workspaceInviteMessage(workspaceName, inviterName, role, inviteURL)
	return s.send(ctx, toEmail, subject, body)
}

func (s *SMTPSender) send(ctx context.Context, toEmail, subject, message string) error {
	toEmail = sanitizeHeaderLine(toEmail)
	fromHeader := sanitizeHeaderLine(s.From)
	if fromHeader == "" {
		fromHeader = defaultFromAddress
	}
	envelopeFrom := extractEnvelopeAddress(fromHeader)
	if envelopeFrom == "" {
		return errors.New("invalid SMTP from address")
	}
	port := s.Port
	if port <= 0 {
		port = 587
	}
	addr := net.JoinHostPort(s.Host, strconv.Itoa(port))

	sendCtx, cancel := context.WithTimeout(ctx, defaultSendTimeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: defaultSendTimeout}
	var conn net.Conn
	var err error
	if port == 465 {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config:    &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12},
		}
		conn, err = tlsDialer.DialContext(sendCtx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(sendCtx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("dial SMTP server %s: %w", addr, err)
	}
	if deadline, ok := sendCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	client, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("open SMTP client: %w", err)
	}
	defer client.Close()

	if err := client.Hello("localhost"); err != nil {
		return fmt.Errorf("SMTP EHLO: %w", err)
	}
	if port != 465 {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("SMTP STARTTLS: %w", err)
			}
		}
	}
	if strings.TrimSpace(s.User) != "" {
		if ok, _ := client.Extension("AUTH"); ok {
			if err := client.Auth(smtp.PlainAuth("", s.User, s.Pass, s.Host)); err != nil {
				return fmt.Errorf("SMTP AUTH: %w", err)
			}
		}
	}
	if err := client.Mail(envelopeFrom); err != nil {
		return fmt.Errorf("SMTP MAIL FROM: %w", err)
	}
	if err := client.Rcpt(toEmail); err != nil {
		return fmt.Errorf("SMTP RCPT TO: %w", err)
	}
	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA: %w", err)
	}
	msg := strings.Join([]string{
		"From: " + fromHeader,
		"To: " + toEmail,
		"Subject: " + mime.QEncoding.Encode("UTF-8", sanitizeHeaderLine(subject)),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		strings.ReplaceAll(message, "\n", "\r\n"),
		"",
	}, "\r\n")
	if _, err := io.WriteString(wc, msg); err != nil {
		_ = wc.Close()
		return fmt.Errorf("write SMTP body: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("finish SMTP DATA: %w", err)
	}
	return client.Quit()
}

func verificationCodeMessage(code, language string) (string, string) {
	code = sanitizeHeaderLine(code)
	return fmt.Sprintf(locale.Text(language, "接力登录验证码：%s", "Your Baton sign-in code is %s"), code),
		fmt.Sprintf(locale.Text(language, "你的接力登录验证码为 %s。\n\n验证码在 10 分钟后失效。",
			"Your Baton verification code is %s.\n\nThis code expires in 10 minutes."), code)
}

func accountDeletionCodeMessage(code, language string) (string, string) {
	code = sanitizeHeaderLine(code)
	return fmt.Sprintf(locale.Text(language, "接力账号注销验证码：%s", "Your Baton account deletion code is %s"), code),
		fmt.Sprintf(locale.Text(language,
			"有人请求注销你的接力账号。验证码为 %s，10 分钟内有效。\n\n账号注销后无法恢复。如果不是你本人操作，请忽略这封邮件，账号不会有任何变化。",
			"A request was made to delete your Baton account. Your verification code is %s and it expires in 10 minutes.\n\nA deleted account cannot be restored. If you did not ask for this, ignore this email and your account stays as it is."), code)
}

func workspaceInviteMessage(workspaceName, inviterName, role, inviteURL string) (string, string) {
	subject := "You're invited to join " + sanitizeHeaderLine(workspaceName) + " on Baton"
	return subject, fmt.Sprintf("%s invited you to join %s on Baton as %s.\n\nAccept your invitation:\n%s", inviterName, workspaceName, role, inviteURL)
}

func sanitizeHeaderLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(s))
}

func extractEnvelopeAddress(raw string) string {
	if parsed, err := mail.ParseAddress(raw); err == nil && parsed.Address != "" {
		return parsed.Address
	}
	return sanitizeHeaderLine(raw)
}
