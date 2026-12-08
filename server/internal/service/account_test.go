package service_test

import (
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

const email = "alice@x.com"

func newAccount(t *testing.T, opts ...testutil.Option) (*service.AccountService, *testutil.Server) {
	t.Helper()
	server := testutil.NewServer(t)
	cfg := config.Config{AllowSignup: true, DevVerificationCode: "888888"}
	for _, opt := range opts {
		opt(&cfg)
	}
	account := service.NewAccountService(server.Pool, db.New(server.Pool), cfg, server.Clock.Now,
		slog.New(slog.NewTextHandler(server.Logs, nil)))
	return account, server
}

func sendCode(t *testing.T, account *service.AccountService, email string) string {
	t.Helper()
	code, err := account.SendCode(t.Context(), email, "zh-CN")
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func verifyCode(t *testing.T, account *service.AccountService, email, code string) (db.User, bool) {
	t.Helper()
	user, isNew, err := account.VerifyCode(t.Context(), email, code)
	if err != nil {
		t.Fatal(err)
	}
	return user, isNew
}

func requireInvalidCode(t *testing.T, account *service.AccountService, code string) {
	t.Helper()
	if _, _, err := account.VerifyCode(t.Context(), email, code); !errors.Is(err, service.ErrInvalidCode) {
		t.Fatalf("VerifyCode() error = %v, want ErrInvalidCode", err)
	}
}

func TestVerifyCreatesUserOnFirstLogin(t *testing.T) {
	t.Parallel()
	account, _ := newAccount(t)
	first, isNew := verifyCode(t, account, email, sendCode(t, account, email))
	if !isNew || first.Name != "alice" || first.Email != email {
		t.Fatalf("first login = %+v, isNew = %v", first, isNew)
	}
	second, isNew := verifyCode(t, account, email, sendCode(t, account, email))
	if isNew || second.ID != first.ID {
		t.Fatalf("second login = %+v, isNew = %v, want existing user %s", second, isNew, first.ID)
	}
}

func TestVerifyNormalizesEmailAndTruncatesDefaultName(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t)
	longLocalPart := strings.Repeat("é", 81)
	for _, tc := range []struct {
		input, email, name string
	}{
		{" Alice@Example.com ", "alice@example.com", "alice"},
		{longLocalPart + "@localhost", longLocalPart + "@localhost", strings.Repeat("é", 80)},
	} {
		t.Run(tc.email, func(t *testing.T) {
			verifyCode(t, account, tc.input, sendCode(t, account, tc.input))
			user, err := db.New(server.Pool).GetUserByEmail(t.Context(), tc.email)
			if err != nil {
				t.Fatal(err)
			}
			if user.Email != tc.email || user.Name != tc.name {
				t.Errorf("stored email and name = %q, %q, want %q, %q", user.Email, user.Name, tc.email, tc.name)
			}
		})
	}
}

func TestDevCodeIsUsedWhenConfigured(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t)
	if got := sendCode(t, account, email); got != "888888" {
		t.Fatalf("dev code = %q, want 888888", got)
	}
	verifyCode(t, account, email, "888888")
	if strings.Contains(server.Logs.String(), "888888") {
		t.Fatal("development code appeared in logs")
	}
}

var loggedCode = regexp.MustCompile(`\bcode=([0-9]{6})\b`)

func randomCodes(t *testing.T, server *testutil.Server) []string {
	t.Helper()
	var codes []string
	for _, line := range strings.Split(server.Logs.String(), "\n") {
		match := loggedCode.FindStringSubmatch(line)
		if strings.Contains(line, email) && match != nil {
			codes = append(codes, match[1])
		}
	}
	if len(codes) == 0 {
		t.Fatal("no six-digit code logged with the email")
	}
	return codes
}

func TestRandomCodeIsLoggedWhenNoDevCode(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.DevVerificationCode = ""
	}))
	if got := sendCode(t, account, email); got != "" {
		t.Fatalf("SendCode() returned %q, want empty dev code", got)
	}
	verifyCode(t, account, email, randomCodes(t, server)[0])
}

func TestCodeIsSingleUse(t *testing.T) {
	t.Parallel()
	account, _ := newAccount(t)
	code := sendCode(t, account, email)

	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, _, err := account.VerifyCode(t.Context(), email, code)
			results <- err
		}()
	}
	close(start)
	successes := 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			successes++
		case !errors.Is(err, service.ErrInvalidCode):
			t.Errorf("VerifyCode() error = %v", err)
		}
	}
	if successes != 1 {
		t.Errorf("successful verifications = %d, want 1", successes)
	}
	requireInvalidCode(t, account, code)
}

func TestCodeExpires(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t)
	code := sendCode(t, account, email)
	server.Clock.Advance(11 * time.Minute)
	requireInvalidCode(t, account, code)
}

func TestSendCodeCooldownPreservesPendingCode(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.DevVerificationCode = ""
	}))
	server.Clock.Advance(2 * time.Hour)
	start := server.Clock.Now()
	sendCode(t, account, email)
	first := randomCodes(t, server)[0]

	server.Clock.Advance(10 * time.Second)
	requireRateLimit(t, account, " ALICE@X.COM ", 50*time.Second)
	server.Clock.Advance(49*time.Second + time.Millisecond)
	requireRateLimit(t, account, email, time.Second)

	var count int
	var createdAt time.Time
	err := server.Pool.QueryRow(t.Context(), `
		SELECT count(*), max(created_at) FROM verification_codes WHERE email = $1
	`, email).Scan(&count, &createdAt)
	if err != nil || count != 1 || !createdAt.Equal(start) {
		t.Fatalf("code rows = %d, created at = %v, err = %v, want one row at %v", count, createdAt, err, start)
	}
	verifyCode(t, account, email, first)
}

func TestSendCodeRollingHourlyCap(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.DevVerificationCode = ""
	}))
	start := server.Clock.Now()
	for i := range 5 {
		sendCode(t, account, email)
		if i == 0 {
			verifyCode(t, account, email, randomCodes(t, server)[0])
		}
		server.Clock.Advance(61 * time.Second)
	}
	requireRateLimit(t, account, email, time.Hour-5*61*time.Second)

	server.Clock.Advance(start.Add(time.Hour + time.Second).Sub(server.Clock.Now()))
	sendCode(t, account, email)
}

func TestSendCodeThrottleIsPerEmail(t *testing.T) {
	t.Parallel()
	account, _ := newAccount(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.DevVerificationCode = ""
	}))
	sendCode(t, account, email)
	requireRateLimit(t, account, email, time.Minute)
	sendCode(t, account, "bob@x.com")
}

func TestSendCodeThrottleSkipsDevCode(t *testing.T) {
	t.Parallel()
	account, _ := newAccount(t)
	for range 3 {
		sendCode(t, account, email)
	}
}

func requireRateLimit(t *testing.T, account *service.AccountService, email string, retryAfter time.Duration) {
	t.Helper()
	_, err := account.SendCode(t.Context(), email, "zh-CN")
	var limited service.ErrRateLimited
	if !errors.As(err, &limited) || limited.RetryAfter != retryAfter {
		t.Fatalf("SendCode() error = %v, delay = %v, want ErrRateLimited with delay %v", err, limited.RetryAfter, retryAfter)
	}
}

func TestNewCodeInvalidatesPrevious(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.DevVerificationCode = ""
	}))
	sendCode(t, account, email)
	server.Clock.Advance(61 * time.Second)
	sendCode(t, account, email)
	codes := randomCodes(t, server)
	if len(codes) != 2 {
		t.Fatalf("got %d logged codes, want 2", len(codes))
	}
	var invalidated bool
	err := server.Pool.QueryRow(t.Context(), `
		SELECT invalidated_at IS NOT NULL FROM verification_codes
		WHERE email = $1 ORDER BY created_at LIMIT 1
	`, email).Scan(&invalidated)
	if err != nil || !invalidated {
		t.Fatalf("previous code invalidated = %v, err = %v", invalidated, err)
	}
	// Two random draws can produce the same digits. In that case the
	// database assertion above still verifies that the old row was invalidated.
	if codes[0] != codes[1] {
		requireInvalidCode(t, account, codes[0])
	}
	verifyCode(t, account, email, codes[1])
}

func TestFiveWrongAttemptsLockTheCode(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t)
	code := sendCode(t, account, email)
	for range 5 {
		requireInvalidCode(t, account, "000000")
	}
	requireInvalidCode(t, account, code)
	var attempts int
	err := server.Pool.QueryRow(t.Context(), "SELECT attempts FROM verification_codes WHERE email = $1", email).Scan(&attempts)
	if err != nil || attempts != 5 {
		t.Fatalf("attempts = %d, err = %v, want 5", attempts, err)
	}
}

func TestEmailIsCaseInsensitive(t *testing.T) {
	t.Parallel()
	account, _ := newAccount(t)
	user, _ := verifyCode(t, account, "a@X.COM", sendCode(t, account, " A@x.com "))
	if user.Email != "a@x.com" {
		t.Fatalf("email = %q, want a@x.com", user.Email)
	}
}

func TestSendCodeRejectsNewEmailWhenSignupClosed(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t, testutil.WithConfig(func(cfg *config.Config) { cfg.AllowSignup = false }))
	if _, err := account.SendCode(t.Context(), email, "zh-CN"); !errors.Is(err, service.ErrSignupNotAllowed) {
		t.Fatalf("SendCode() error = %v, want ErrSignupNotAllowed", err)
	}
	var exists bool
	err := server.Pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM verification_codes WHERE email = $1)", email).Scan(&exists)
	if err != nil || exists {
		t.Fatalf("code exists = %v, err = %v", exists, err)
	}
}

func TestExistingUserCanLogInWhenSignupClosed(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t, testutil.WithConfig(func(cfg *config.Config) { cfg.AllowSignup = false }))
	existing, err := db.New(server.Pool).CreateUser(t.Context(), db.CreateUserParams{Email: email, Name: "Alice"})
	if err != nil {
		t.Fatal(err)
	}
	user, isNew := verifyCode(t, account, email, sendCode(t, account, email))
	if isNew || user.ID != existing.ID {
		t.Fatalf("login = %+v, isNew = %v, want existing user %s", user, isNew, existing.ID)
	}
}

func TestCodePlaintextIsNotStored(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t)
	code := sendCode(t, account, email)
	var found bool
	err := server.Pool.QueryRow(t.Context(), `
		SELECT EXISTS (
			SELECT 1 FROM verification_codes v, jsonb_each_text(to_jsonb(v)) field
			WHERE v.email = $1 AND field.value = $2
		)
	`, email, code).Scan(&found)
	if err != nil || found {
		t.Fatalf("plaintext stored = %v, err = %v", found, err)
	}
}

func TestUpdateNameValidation(t *testing.T) {
	t.Parallel()
	account, _ := newAccount(t)
	for _, name := range []string{"  ", strings.Repeat("字", 81), "Ali\x1bce", "Alice\n"} {
		_, err := account.UpdateName(t.Context(), uuid.New(), name)
		var validation service.ErrValidation
		if !errors.As(err, &validation) || validation.Field != "name" {
			t.Errorf("UpdateName(%q) error = %v, want ErrValidation with field name", name, err)
		}
	}
}

func TestConcurrentSendCodeLeavesOneUsableCode(t *testing.T) {
	t.Parallel()
	account, server := newAccount(t)
	const sends = 8
	start := make(chan struct{})
	results := make(chan error, sends)
	for range sends {
		go func() {
			<-start
			_, err := account.SendCode(t.Context(), email, "zh-CN")
			results <- err
		}()
	}
	close(start)
	for range sends {
		if err := <-results; err != nil {
			t.Errorf("SendCode() error = %v", err)
		}
	}
	var active int
	err := server.Pool.QueryRow(t.Context(), `
		SELECT count(*) FROM verification_codes
		WHERE email = $1 AND invalidated_at IS NULL AND consumed_at IS NULL
	`, email).Scan(&active)
	if err != nil || active != 1 {
		t.Fatalf("active codes = %d, err = %v, want 1", active, err)
	}
}
