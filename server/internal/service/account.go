package service

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	"baton/server/internal/locale"
	"baton/server/internal/mailer"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	CodeTTL       = 10 * time.Minute
	codeCooldown  = 60 * time.Second
	codeHourlyCap = 5
	codeCapWindow = time.Hour
)

var (
	ErrInvalidCode      = errors.New("invalid or expired code")
	ErrSignupNotAllowed = errors.New("signup not allowed")
	// ErrEmailCodeLoginDisabled refuses sign-in codes when only single sign-on is allowed.
	ErrEmailCodeLoginDisabled = errors.New("this server only allows single sign-on")
	ErrUserNotFound           = errors.New("user not found")
)

type ErrValidation struct {
	Field   string
	Message string
}

func (e ErrValidation) Error() string { return e.Message }

type ErrRateLimited struct {
	RetryAfter time.Duration
}

func (e ErrRateLimited) Error() string { return "too many codes requested, try again later" }

type AccountService struct {
	pool            *pgxpool.Pool
	queries         *db.Queries
	config          config.Config
	now             func() time.Time
	logger          *slog.Logger
	mailer          mailer.Sender
	OAuthHTTPClient *http.Client
	// Workspaces settles the workspaces an account leaves or deletes when the
	// account is deleted.
	Workspaces *WorkspaceService

	remoteLoginLimiter ipRateWindow
}

func NewAccountService(pool *pgxpool.Pool, queries *db.Queries, cfg config.Config, now func() time.Time, logger *slog.Logger) *AccountService {
	return &AccountService{
		pool:    pool,
		queries: queries,
		config:  cfg,
		now:     now,
		logger:  logger,
		mailer:  mailer.NewFromConfig(cfg, nil),
	}
}

func (s *AccountService) SetMailer(m mailer.Sender) {
	s.mailer = m
}

func (s *AccountService) SendCode(ctx context.Context, email, recipientLanguage string) (string, error) {
	if s.config.DisableEmailCodeLogin {
		return "", ErrEmailCodeLoginDisabled
	}
	email, err := validateEmail(email)
	if err != nil {
		return "", err
	}

	devCode := s.config.DevVerificationCode
	code := devCode
	if code == "" {
		code, err = auth.NewCode()
		if err != nil {
			return "", err
		}
	}

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Row locks cannot serialize issuance when the email has no code yet.
		if err := q.LockVerificationCodeIssuance(ctx, email); err != nil {
			return fmt.Errorf("lock code issuance: %w", err)
		}
		now := s.now()
		user, err := q.GetUserByEmail(ctx, email)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			allowed, signupErr := s.signupAllowed(ctx, q, email, now)
			if signupErr != nil {
				return signupErr
			}
			if !allowed {
				return ErrSignupNotAllowed
			}
		case err != nil:
			return fmt.Errorf("look up user by email: %w", err)
		case user.DeletedAt.Valid:
			return ErrSignupNotAllowed
		case user.InterfaceLanguage != "":
			recipientLanguage = user.InterfaceLanguage
		}
		if devCode == "" {
			if err := checkCodeIssuanceLimit(ctx, q, email, now); err != nil {
				return err
			}
		}
		if err := q.InvalidateVerificationCodes(ctx, email); err != nil {
			return fmt.Errorf("invalidate previous codes: %w", err)
		}
		if _, err := q.CreateVerificationCode(ctx, db.CreateVerificationCodeParams{
			Email: email, CodeHash: auth.HashCode(code), ExpiresAt: now.Add(CodeTTL), CreatedAt: now,
		}); err != nil {
			return fmt.Errorf("store verification code: %w", err)
		}
		return nil
	})
	if errors.Is(err, ErrSignupNotAllowed) {
		return "", ErrSignupNotAllowed
	}
	if err != nil {
		return "", fmt.Errorf("issue verification code: %w", err)
	}
	if devCode == "" {
		if !mailer.IsNoop(s.mailer) {
			if err := s.mailer.SendVerificationCode(ctx, email, code, recipientLanguage); err != nil {
				return "", fmt.Errorf("deliver verification code email: %w", err)
			}
		} else {
			s.logger.Info("email verification code", "email", email, "code", code)
		}
	}
	return devCode, nil
}

func checkCodeIssuanceLimit(ctx context.Context, q *db.Queries, email string, now time.Time) error {
	issuance, err := q.GetVerificationCodeIssuance(ctx, db.GetVerificationCodeIssuanceParams{
		Email: email,
		// A code exactly one hour old has left the window at PostgreSQL's precision.
		WindowStart: now.Add(-codeCapWindow + time.Microsecond),
	})
	if err != nil {
		return fmt.Errorf("load verification code issuance: %w", err)
	}
	if issuance.IssuedCount == 0 {
		return nil
	}

	retry := issuance.Latest.Add(codeCooldown).Sub(now)
	if issuance.IssuedCount >= codeHourlyCap {
		// The fifth newest code must age out even if older rows also exist.
		capCode, err := q.GetVerificationCodeCreatedAt(ctx, db.GetVerificationCodeCreatedAtParams{
			Email: email, CodeOffset: codeHourlyCap - 1,
		})
		if err != nil {
			return fmt.Errorf("load verification code at issuance cap: %w", err)
		}
		retry = max(retry, capCode.Add(codeCapWindow).Sub(now))
	}
	if retry > 0 {
		return ErrRateLimited{RetryAfter: ((retry-1)/time.Second + 1) * time.Second}
	}
	return nil
}

func (s *AccountService) VerifyCode(ctx context.Context, email, code string) (db.User, bool, error) {
	if s.config.DisableEmailCodeLogin {
		return db.User{}, false, ErrEmailCodeLoginDisabled
	}
	email, err := validateEmail(email)
	if err != nil {
		return db.User{}, false, err
	}
	var user db.User
	var verified, isNew bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		record, err := q.GetLatestUsableVerificationCode(ctx, db.GetLatestUsableVerificationCodeParams{
			Email: email, Now: s.now(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock verification code: %w", err)
		}
		if record.Attempts >= 5 {
			return nil
		}
		if subtle.ConstantTimeCompare([]byte(record.CodeHash), []byte(auth.HashCode(code))) != 1 {
			if err := q.IncrementVerificationAttempts(ctx, record.ID); err != nil {
				return fmt.Errorf("increment verification attempts: %w", err)
			}
			// Commit the attempt before reporting the verification failure.
			return nil
		}

		user, err = q.GetUserByEmail(ctx, email)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			allowed, signupErr := s.signupAllowed(ctx, q, email, s.now())
			if signupErr != nil {
				return signupErr
			}
			if !allowed {
				return nil
			}
			local, _, _ := strings.Cut(email, "@")
			name := []rune(local)
			user, err = q.CreateUser(ctx, db.CreateUserParams{Email: email, Name: string(name[:min(len(name), maxDisplayNameRunes)])})
			if err != nil {
				return fmt.Errorf("create user: %w", err)
			}
			isNew = true
		case err != nil:
			return fmt.Errorf("look up user by email: %w", err)
		case user.DeletedAt.Valid:
			return nil
		}
		if err := q.ConsumeVerificationCode(ctx, record.ID); err != nil {
			return fmt.Errorf("consume verification code: %w", err)
		}
		verified = true
		return nil
	})
	if err != nil {
		return db.User{}, false, fmt.Errorf("verify code: %w", err)
	}
	if !verified {
		return db.User{}, false, ErrInvalidCode
	}
	return user, isNew, nil
}

const maxAboutMeRunes = 2000

func validateAboutMe(raw string) (string, error) {
	about := strings.TrimSpace(raw)
	if !utf8.ValidString(about) || utf8.RuneCountInString(about) > maxAboutMeRunes || strings.ContainsRune(about, 0) {
		return "", ErrValidation{Field: "about_me", Message: fmt.Sprintf("about_me must be at most %d characters and contain no null characters", maxAboutMeRunes)}
	}
	return about, nil
}

func (s *AccountService) UpdateName(ctx context.Context, userID uuid.UUID, name string) (db.User, error) {
	name, err := validateDisplayName(name)
	if err != nil {
		return db.User{}, err
	}
	user, err := s.queries.UpdateUserName(ctx, db.UpdateUserNameParams{ID: userID, Name: name})
	if err != nil {
		return db.User{}, fmt.Errorf("update user name: %w", err)
	}
	return user, nil
}

func (s *AccountService) UpdateAboutMe(ctx context.Context, userID uuid.UUID, aboutMe string) (db.User, error) {
	about, err := validateAboutMe(aboutMe)
	if err != nil {
		return db.User{}, err
	}
	user, err := s.queries.UpdateUserAboutMe(ctx, db.UpdateUserAboutMeParams{ID: userID, AboutMe: about})
	if err != nil {
		return db.User{}, fmt.Errorf("update user about_me: %w", err)
	}
	return user, nil
}

func validateUserTimezone(raw string) (string, error) {
	tz := strings.TrimSpace(raw)
	if tz == "" || strings.EqualFold(tz, "local") || strings.ContainsAny(tz, "\x00\r\n") {
		return "", ErrValidation{Field: "timezone", Message: "timezone must be a valid IANA timezone"}
	}
	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		return "", ErrValidation{Field: "timezone", Message: "timezone must be a valid IANA timezone"}
	}
	return tz, nil
}

type UpdateProfileInput struct {
	Name                     *string
	AboutMe                  *string
	Avatar                   *string
	InterfaceLanguage        *string
	InterfaceLanguageIfUnset bool
	SetTimezone              bool
	Timezone                 *string
}

func (s *AccountService) UpdateProfile(ctx context.Context, userID uuid.UUID, input UpdateProfileInput) (db.User, error) {
	name, aboutMe, avatar, language := input.Name, input.AboutMe, input.Avatar, input.InterfaceLanguage
	var cleanName string
	if name != nil {
		var err error
		cleanName, err = validateDisplayName(*name)
		if err != nil {
			return db.User{}, err
		}
	}
	var cleanAbout string
	if aboutMe != nil {
		var err error
		cleanAbout, err = validateAboutMe(*aboutMe)
		if err != nil {
			return db.User{}, err
		}
	}
	var cleanAvatar string
	if avatar != nil {
		var err error
		cleanAvatar, err = ValidateAvatar(*avatar)
		if err != nil {
			return db.User{}, err
		}
	}
	if language != nil && *language != locale.English && *language != locale.Chinese {
		return db.User{}, ErrValidation{Field: "interface_language", Message: "interface_language must be en or zh-CN"}
	}
	var cleanTimezone pgtype.Text
	if input.SetTimezone && input.Timezone != nil {
		tz, err := validateUserTimezone(*input.Timezone)
		if err != nil {
			return db.User{}, err
		}
		cleanTimezone = pgconv.Text(tz)
	}
	if name == nil && aboutMe == nil && avatar == nil && language == nil && !input.SetTimezone {
		return s.GetUserByID(ctx, userID)
	}
	var user db.User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		if name != nil {
			user, err = q.UpdateUserName(ctx, db.UpdateUserNameParams{ID: userID, Name: cleanName})
			if err != nil {
				return fmt.Errorf("update user name: %w", err)
			}
		}
		if aboutMe != nil {
			user, err = q.UpdateUserAboutMe(ctx, db.UpdateUserAboutMeParams{ID: userID, AboutMe: cleanAbout})
			if err != nil {
				return fmt.Errorf("update user about_me: %w", err)
			}
		}
		if avatar != nil {
			user, err = q.UpdateUserAvatar(ctx, db.UpdateUserAvatarParams{ID: userID, Avatar: cleanAvatar})
			if err != nil {
				return fmt.Errorf("update user avatar: %w", err)
			}
		}
		if language != nil {
			user, err = q.UpdateUserInterfaceLanguage(ctx, db.UpdateUserInterfaceLanguageParams{
				ID: userID, InterfaceLanguage: *language, IfUnset: input.InterfaceLanguageIfUnset,
			})
			if err != nil {
				return fmt.Errorf("update user interface language: %w", err)
			}
		}
		if input.SetTimezone {
			user, err = q.UpdateUserTimezone(ctx, db.UpdateUserTimezoneParams{ID: userID, Timezone: cleanTimezone})
			if err != nil {
				return fmt.Errorf("update user timezone: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return db.User{}, err
	}
	return user, nil
}

// GetUserByID returns a live account; a deleted account is not found.
func (s *AccountService) GetUserByID(ctx context.Context, id uuid.UUID) (db.User, error) {
	user, err := s.queries.GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && user.DeletedAt.Valid) {
		return db.User{}, ErrUserNotFound
	}
	if err != nil {
		return db.User{}, fmt.Errorf("get user by ID: %w", err)
	}
	return user, nil
}

func (s *AccountService) ListWorkspacesForUser(ctx context.Context, id uuid.UUID) ([]db.ListWorkspacesForUserRow, error) {
	rows, err := s.queries.ListWorkspacesForUser(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list user workspaces: %w", err)
	}
	return rows, nil
}

type NotificationPreferences struct {
	DesktopEnabled  bool `json:"desktop_enabled"`
	RunCompleted    bool `json:"run_completed"`
	RunFailed       bool `json:"run_failed"`
	ReviewRequested bool `json:"review_requested"`
	CommentMentions bool `json:"comment_mentions"`
	IssueAssigned   bool `json:"issue_assigned"`
	ChatReplies     bool `json:"chat_replies"`
	// AutoArchive says when the member's own inbox notifications about an issue they handled are archived.
	AutoArchive string `json:"auto_archive"`
}

const (
	AutoArchiveNever         = "never"
	AutoArchiveDone          = "done"
	AutoArchiveDoneOrTrigger = "done_or_trigger"
)

func validAutoArchive(level string) bool {
	return level == AutoArchiveNever || level == AutoArchiveDone || level == AutoArchiveDoneOrTrigger
}

type UpdateNotificationPreferencesInput struct {
	DesktopEnabled  *bool   `json:"desktop_enabled"`
	RunCompleted    *bool   `json:"run_completed"`
	RunFailed       *bool   `json:"run_failed"`
	ReviewRequested *bool   `json:"review_requested"`
	CommentMentions *bool   `json:"comment_mentions"`
	IssueAssigned   *bool   `json:"issue_assigned"`
	ChatReplies     *bool   `json:"chat_replies"`
	AutoArchive     *string `json:"auto_archive"`
}

func defaultNotificationPreferences() NotificationPreferences {
	return NotificationPreferences{
		DesktopEnabled:  true,
		RunCompleted:    true,
		RunFailed:       true,
		ReviewRequested: true,
		CommentMentions: true,
		IssueAssigned:   true,
		ChatReplies:     true,
		AutoArchive:     AutoArchiveDoneOrTrigger,
	}
}

func decodeNotificationPreferences(raw []byte) NotificationPreferences {
	prefs := defaultNotificationPreferences()
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &prefs)
	}
	if !validAutoArchive(prefs.AutoArchive) {
		prefs.AutoArchive = AutoArchiveDoneOrTrigger
	}
	return prefs
}

func (s *AccountService) GetNotificationPreferences(ctx context.Context, userID uuid.UUID) (NotificationPreferences, error) {
	user, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return NotificationPreferences{}, err
	}
	return decodeNotificationPreferences(user.NotificationPreferences), nil
}

func (s *AccountService) UpdateNotificationPreferences(ctx context.Context, userID uuid.UUID, in UpdateNotificationPreferencesInput) (NotificationPreferences, error) {
	if in.AutoArchive != nil && !validAutoArchive(*in.AutoArchive) {
		return NotificationPreferences{}, ErrValidation{Field: "auto_archive", Message: "auto_archive must be never, done or done_or_trigger"}
	}
	var result NotificationPreferences
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		user, err := q.GetUserByID(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		if err != nil {
			return fmt.Errorf("load user notification preferences: %w", err)
		}
		prefs := decodeNotificationPreferences(user.NotificationPreferences)
		if in.DesktopEnabled != nil {
			prefs.DesktopEnabled = *in.DesktopEnabled
		}
		if in.RunCompleted != nil {
			prefs.RunCompleted = *in.RunCompleted
		}
		if in.RunFailed != nil {
			prefs.RunFailed = *in.RunFailed
		}
		if in.ReviewRequested != nil {
			prefs.ReviewRequested = *in.ReviewRequested
		}
		if in.CommentMentions != nil {
			prefs.CommentMentions = *in.CommentMentions
		}
		if in.IssueAssigned != nil {
			prefs.IssueAssigned = *in.IssueAssigned
		}
		if in.ChatReplies != nil {
			prefs.ChatReplies = *in.ChatReplies
		}
		if in.AutoArchive != nil {
			prefs.AutoArchive = *in.AutoArchive
		}
		encoded, err := json.Marshal(prefs)
		if err != nil {
			return fmt.Errorf("encode user notification preferences: %w", err)
		}
		updated, err := q.UpdateUserNotificationPreferences(ctx, db.UpdateUserNotificationPreferencesParams{
			ID:                      userID,
			NotificationPreferences: encoded,
		})
		if err != nil {
			return fmt.Errorf("update user notification preferences: %w", err)
		}
		result = decodeNotificationPreferences(updated.NotificationPreferences)
		return nil
	})
	if err != nil {
		return NotificationPreferences{}, err
	}
	return result, nil
}
