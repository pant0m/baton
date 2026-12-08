package service

import (
	"baton/server/internal/workspacekey"
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

const (
	SecretPlaceholderV1        = "__baton_secret_v1__"
	redactedSecretToken        = "[REDACTED_SECRET]"
	redactedToolToken          = "[REDACTED]"
	workspaceDEKEnvelopePrefix = "dek:v"
)

func encryptWorkspaceSecretString(ctx context.Context, q *db.Queries, wsID uuid.UUID, masterSecret []byte, now time.Time, plaintext string) (string, error) {
	ver, dek, err := workspacekey.Active(ctx, q, wsID, masterSecret, now)
	if err != nil {
		return "", err
	}
	sealed, err := workspacekey.Seal(dek, []byte(plaintext))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%d:%s", workspaceDEKEnvelopePrefix, ver, sealed), nil
}

func decryptWorkspaceSecretString(ctx context.Context, q *db.Queries, wsID uuid.UUID, masterSecret []byte, encoded string) (string, error) {
	if rest, ok := strings.CutPrefix(encoded, workspaceDEKEnvelopePrefix); ok {
		verStr, sealed, sep := strings.Cut(rest, ":")
		if !sep || verStr == "" || sealed == "" {
			return "", errors.New("malformed workspace DEK secret envelope")
		}
		ver, err := strconv.ParseInt(verStr, 10, 32)
		if err != nil || ver < 1 {
			return "", fmt.Errorf("invalid workspace DEK version %q", verStr)
		}
		dek, err := workspacekey.Load(ctx, q, wsID, int32(ver), masterSecret)
		if err != nil {
			return "", err
		}
		plain, err := workspacekey.Open(dek, sealed)
		if err != nil {
			return "", err
		}
		return string(plain), nil
	}
	return DecryptWeixinToken(masterSecret, encoded)
}

func reencryptWorkspaceSecretString(deks map[int32][]byte, legacyMaster, newDEK []byte, newVer int32, encoded string) (string, error) {
	var plain string
	if rest, ok := strings.CutPrefix(encoded, workspaceDEKEnvelopePrefix); ok {
		verStr, sealed, sep := strings.Cut(rest, ":")
		if !sep || verStr == "" || sealed == "" {
			return "", errors.New("malformed workspace DEK secret envelope")
		}
		ver, err := strconv.ParseInt(verStr, 10, 32)
		if err != nil || ver < 1 {
			return "", fmt.Errorf("invalid workspace DEK version %q", verStr)
		}
		oldDEK, ok := deks[int32(ver)]
		if !ok {
			return "", fmt.Errorf("missing workspace DEK version %d during rotation", ver)
		}
		raw, err := workspacekey.Open(oldDEK, sealed)
		if err != nil {
			return "", err
		}
		plain = string(raw)
	} else {
		dec, err := DecryptWeixinToken(legacyMaster, encoded)
		if err != nil {
			return "", err
		}
		plain = dec
	}
	sealed, err := workspacekey.Seal(newDEK, []byte(plain))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%d:%s", workspaceDEKEnvelopePrefix, newVer, sealed), nil
}

var (
	ErrSecurityForbidden     = errors.New("insufficient permissions for workspace security settings")
	ErrSecurityOwnerRequired = errors.New("only a workspace owner can rotate encryption keys")

	bearerValuePattern = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
	skTokenPattern     = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`)
)

type EncryptionStatus struct {
	ActiveKeyVersion     int32      `json:"active_key_version"`
	ActiveKeyCreatedAt   *time.Time `json:"active_key_created_at"`
	LastRotatedAt        *time.Time `json:"last_rotated_at"`
	RetiredKeyCount      int64      `json:"retired_key_count"`
	EncryptedSecretCount int64      `json:"encrypted_secret_count"`
}

type RotateDEKResult struct {
	EncryptionStatus
	ReencryptedCount int64 `json:"reencrypted_count"`
}

type SecurityService struct {
	pool      *pgxpool.Pool
	queries   *db.Queries
	now       func() time.Time
	masterKey []byte
}

func NewSecurityService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *SecurityService {
	if now == nil {
		now = time.Now
	}
	return &SecurityService{pool: pool, queries: queries, now: now}
}

func (s *SecurityService) SetMasterKey(secret []byte) {
	s.masterKey = slices.Clone(secret)
}

func encryptSecretWithDEK(dek []byte, plaintext string) (ciphertextB64 string, nonceB64 string, err error) {
	block, err := aes.NewCipher(dek)
	if err != nil {
		return "", "", fmt.Errorf("create DEK cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", fmt.Errorf("create DEK GCM: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", "", fmt.Errorf("generate DEK nonce: %w", err)
	}
	ciphertext := gcm.Seal(nil, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), base64.StdEncoding.EncodeToString(nonce), nil
}

func decryptSecretWithDEK(dek []byte, ciphertextB64, nonceB64 string) (string, error) {
	ct, err := base64.StdEncoding.DecodeString(ciphertextB64)
	if err != nil {
		return "", fmt.Errorf("decode secret ciphertext: %w", err)
	}
	nonce, err := base64.StdEncoding.DecodeString(nonceB64)
	if err != nil {
		return "", fmt.Errorf("decode secret nonce: %w", err)
	}
	block, err := aes.NewCipher(dek)
	if err != nil {
		return "", fmt.Errorf("create DEK cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create DEK GCM: %w", err)
	}
	if len(nonce) != gcm.NonceSize() {
		return "", errors.New("invalid secret nonce length")
	}
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt agent secret: %w", err)
	}
	return string(plain), nil
}

func syncAgentSecretsTx(ctx context.Context, q *db.Queries, wsID, agentID uuid.UUID, patch map[string]*string, masterSecret []byte, now time.Time) error {
	if len(patch) == 0 {
		return nil
	}
	hasSet := false
	for _, v := range patch {
		if v != nil {
			hasSet = true
			break
		}
	}
	var keyVersion int32
	var dek []byte
	if hasSet {
		var err error
		keyVersion, dek, err = workspacekey.Active(ctx, q, wsID, masterSecret, now)
		if err != nil {
			return err
		}
	}
	for _, key := range slices.Sorted(func(yield func(string) bool) {
		for k := range patch {
			if !yield(k) {
				return
			}
		}
	}) {
		val := patch[key]
		if val == nil {
			if err := q.DeleteAgentSecret(ctx, db.DeleteAgentSecretParams{
				WorkspaceID: wsID,
				AgentID:     agentID,
				EnvKey:      key,
			}); err != nil {
				return fmt.Errorf("delete agent secret: %w", err)
			}
			continue
		}
		ct, nonce, err := encryptSecretWithDEK(dek, *val)
		if err != nil {
			return err
		}
		if _, err := q.UpsertAgentSecret(ctx, db.UpsertAgentSecretParams{
			WorkspaceID: wsID,
			AgentID:     agentID,
			EnvKey:      key,
			KeyVersion:  keyVersion,
			Ciphertext:  ct,
			Nonce:       nonce,
			Now:         now,
		}); err != nil {
			return fmt.Errorf("upsert agent secret: %w", err)
		}
	}
	return nil
}

func decryptAgentSecretsTx(ctx context.Context, q *db.Queries, wsID, agentID uuid.UUID, masterSecret []byte) (map[string]string, error) {
	rows, err := q.ListAgentSecrets(ctx, db.ListAgentSecretsParams{
		WorkspaceID: wsID,
		AgentID:     agentID,
	})
	if err != nil {
		return nil, fmt.Errorf("list agent secrets: %w", err)
	}
	out := make(map[string]string, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	dekRows, err := q.ListWorkspaceDEKs(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list workspace DEKs: %w", err)
	}
	kek := workspacekey.KEK(masterSecret)
	deks := make(map[int32][]byte, len(dekRows))
	for _, r := range dekRows {
		dek, uErr := workspacekey.Open(kek, r.WrappedDek)
		if uErr != nil {
			return nil, uErr
		}
		deks[r.KeyVersion] = dek
	}
	for _, row := range rows {
		dek, ok := deks[row.KeyVersion]
		if !ok {
			return nil, fmt.Errorf("missing workspace DEK version %d", row.KeyVersion)
		}
		plain, err := decryptSecretWithDEK(dek, row.Ciphertext, row.Nonce)
		if err != nil {
			return nil, err
		}
		out[row.EnvKey] = plain
	}
	return out, nil
}

func resolveAgentEnvVarsTx(ctx context.Context, q *db.Queries, wsID, agentID uuid.UUID, rawEnvJSON []byte, masterSecret []byte) (map[string]string, error) {
	rawEnv := make(map[string]string)
	if len(rawEnvJSON) > 0 {
		if err := json.Unmarshal(rawEnvJSON, &rawEnv); err != nil {
			return nil, errors.New("decode execution agent environment")
		}
	}
	decrypted, err := decryptAgentSecretsTx(ctx, q, wsID, agentID, masterSecret)
	if err != nil {
		return nil, err
	}
	resolved := make(map[string]string, len(rawEnv))
	for k, v := range rawEnv {
		if plain, ok := decrypted[k]; ok {
			resolved[k] = plain
		} else if v != SecretPlaceholderV1 {
			resolved[k] = v
		}
	}
	for k, plain := range decrypted {
		if _, exists := rawEnv[k]; exists {
			resolved[k] = plain
		}
	}
	return resolved, nil
}

func (s *SecurityService) GetEncryptionStatus(ctx context.Context, wsID uuid.UUID, role string) (EncryptionStatus, error) {
	if !CanAdministerWorkspace(role) {
		return EncryptionStatus{}, ErrSecurityForbidden
	}
	var out EncryptionStatus
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		keys, err := q.ListWorkspaceDEKs(ctx, wsID)
		if err != nil {
			return fmt.Errorf("list workspace DEKs: %w", err)
		}
		count, err := q.CountWorkspaceEncryptedSecrets(ctx, wsID)
		if err != nil {
			return fmt.Errorf("count workspace encrypted secrets: %w", err)
		}
		out.EncryptedSecretCount = count
		for _, k := range keys {
			if k.Status == "active" && out.ActiveKeyVersion == 0 {
				out.ActiveKeyVersion = k.KeyVersion
				created := k.CreatedAt
				out.ActiveKeyCreatedAt = &created
			} else if k.Status == "retired" {
				out.RetiredKeyCount++
			}
			if k.RotatedAt.Valid {
				rot := k.RotatedAt.Time
				if out.LastRotatedAt == nil || rot.After(*out.LastRotatedAt) {
					out.LastRotatedAt = &rot
				}
			}
		}
		return nil
	})
	return out, err
}

func (s *SecurityService) RotateDEK(ctx context.Context, wsID uuid.UUID, role string) (RotateDEKResult, error) {
	if role != RoleOwner {
		return RotateDEKResult{}, ErrSecurityOwnerRequired
	}
	kek := workspacekey.KEK(s.masterKey)
	var out RotateDEKResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for DEK rotation: %w", err)
		}
		existingKeys, err := q.ListWorkspaceDEKsForUpdate(ctx, wsID)
		if err != nil {
			return fmt.Errorf("lock workspace DEKs: %w", err)
		}
		deks := make(map[int32][]byte, len(existingKeys))
		var maxVer int32
		var retiredCount int64
		var hadActive bool
		var lastRotated *time.Time
		for _, k := range existingKeys {
			dek, uErr := workspacekey.Open(kek, k.WrappedDek)
			if uErr != nil {
				return uErr
			}
			deks[k.KeyVersion] = dek
			if k.KeyVersion > maxVer {
				maxVer = k.KeyVersion
			}
			if k.Status == "active" {
				hadActive = true
			} else if k.Status == "retired" {
				retiredCount++
			}
			if k.RotatedAt.Valid {
				t := k.RotatedAt.Time
				if lastRotated == nil || t.After(*lastRotated) {
					lastRotated = &t
				}
			}
		}

		now := s.now()
		if hadActive {
			if err := q.RetireWorkspaceActiveDEK(ctx, db.RetireWorkspaceActiveDEKParams{
				WorkspaceID: wsID,
				RotatedAt:   pgconv.Timestamptz(now),
			}); err != nil {
				return fmt.Errorf("retire active DEK: %w", err)
			}
			retiredCount++
			rot := now
			lastRotated = &rot
		}

		newDEK := make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, newDEK); err != nil {
			return fmt.Errorf("generate rotated DEK: %w", err)
		}
		wrapped, err := workspacekey.Seal(kek, newDEK)
		if err != nil {
			return err
		}
		newVer := maxVer + 1
		createdKey, err := q.CreateWorkspaceDEK(ctx, db.CreateWorkspaceDEKParams{
			WorkspaceID: wsID,
			KeyVersion:  newVer,
			WrappedDek:  wrapped,
			Status:      "active",
			CreatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("insert rotated DEK: %w", err)
		}

		// Rank 1.5: message_issue_drafts (must lock before agents/mcp_servers/channels).
		draftSecrets, err := q.LockWorkspaceMessageDraftSecretsForRotation(ctx, wsID)
		if err != nil {
			return fmt.Errorf("lock message draft secrets for rotation: %w", err)
		}
		var reencrypted int64
		for _, d := range draftSecrets {
			rotated, err := reencryptWorkspaceSecretString(deks, s.masterKey, newDEK, newVer, d.ReplyContextEnc)
			if err != nil {
				return fmt.Errorf("rotate message draft secret: %w", err)
			}
			if err := q.UpdateMessageDraftReplyContextEnc(ctx, db.UpdateMessageDraftReplyContextEncParams{
				ReplyContextEnc: rotated,
				WorkspaceID:     wsID,
				ID:              d.ID,
			}); err != nil {
				return fmt.Errorf("save rotated message draft secret: %w", err)
			}
			reencrypted++
		}

		secretRows, err := q.ListWorkspaceAgentSecretsForUpdate(ctx, wsID)
		if err != nil {
			return fmt.Errorf("lock workspace agent secrets: %w", err)
		}
		seen := make(map[uuid.UUID]map[string]bool)
		for _, row := range secretRows {
			oldDEK, ok := deks[row.KeyVersion]
			if !ok {
				return fmt.Errorf("missing workspace DEK version %d during rotation", row.KeyVersion)
			}
			plain, err := decryptSecretWithDEK(oldDEK, row.Ciphertext, row.Nonce)
			if err != nil {
				return err
			}
			newCT, newNonce, err := encryptSecretWithDEK(newDEK, plain)
			if err != nil {
				return err
			}
			if err := q.UpdateAgentSecretCiphertext(ctx, db.UpdateAgentSecretCiphertextParams{
				KeyVersion:  newVer,
				Ciphertext:  newCT,
				Nonce:       newNonce,
				UpdatedAt:   now,
				WorkspaceID: wsID,
				ID:          row.ID,
			}); err != nil {
				return fmt.Errorf("re-encrypt agent secret: %w", err)
			}
			if seen[row.AgentID] == nil {
				seen[row.AgentID] = make(map[string]bool)
			}
			seen[row.AgentID][row.EnvKey] = true
			reencrypted++
		}

		agents, err := q.LockWorkspaceAgentsForSecretSweep(ctx, wsID)
		if err != nil {
			return fmt.Errorf("lock agents for legacy secret sweep: %w", err)
		}
		for _, ag := range agents {
			if len(ag.EnvVars) == 0 {
				continue
			}
			var env map[string]string
			if err := json.Unmarshal(ag.EnvVars, &env); err != nil || len(env) == 0 {
				continue
			}
			changed := false
			for _, k := range slices.Sorted(func(yield func(string) bool) {
				for key := range env {
					if !yield(key) {
						return
					}
				}
			}) {
				val := env[k]
				if val == SecretPlaceholderV1 {
					continue
				}
				if !seen[ag.ID][k] {
					ct, nonce, err := encryptSecretWithDEK(newDEK, val)
					if err != nil {
						return err
					}
					if _, err := q.UpsertAgentSecret(ctx, db.UpsertAgentSecretParams{
						WorkspaceID: wsID,
						AgentID:     ag.ID,
						EnvKey:      k,
						KeyVersion:  newVer,
						Ciphertext:  ct,
						Nonce:       nonce,
						Now:         now,
					}); err != nil {
						return fmt.Errorf("sweep legacy agent secret: %w", err)
					}
					reencrypted++
				}
				env[k] = SecretPlaceholderV1
				changed = true
			}
			if changed {
				encoded, err := json.Marshal(env)
				if err != nil {
					return err
				}
				if err := q.UpdateAgentEnvVarsPlaceholder(ctx, db.UpdateAgentEnvVarsPlaceholderParams{
					EnvVars:     encoded,
					UpdatedAt:   now,
					WorkspaceID: wsID,
					ID:          ag.ID,
				}); err != nil {
					return fmt.Errorf("update swept agent env_vars placeholder: %w", err)
				}
			}
		}

		mcpCount, err := workspacekey.RewriteMCP(ctx, q, wsID, newVer, func(version int32) (workspacekey.Transform, workspacekey.Transform, error) {
			change := workspacekey.Reencrypt(deks[version], newDEK)
			return change, change, nil
		})
		if err != nil {
			return err
		}
		reencrypted += mcpCount
		connections, err := q.LockAppConnectionsForRotation(ctx, wsID)
		if err != nil {
			return fmt.Errorf("lock personal app connections: %w", err)
		}
		for _, c := range connections {
			change := workspacekey.Reencrypt(deks[c.SecretKeyVersion], newDEK)
			access, err := change(c.AccessTokenEnc)
			if err != nil {
				return err
			}
			refresh := ""
			if c.RefreshTokenEnc != "" {
				refresh, err = change(c.RefreshTokenEnc)
				if err != nil {
					return err
				}
				reencrypted++
			}
			if err := q.SavePersonalAppConnection(ctx, db.SavePersonalAppConnectionParams{WorkspaceID: wsID, McpServerID: c.McpServerID, UserID: c.UserID, AccessTokenEnc: access, RefreshTokenEnc: refresh, ExpiresAt: c.ExpiresAt, AllowSharedMachines: c.AllowSharedMachines, SecretKeyVersion: newVer}); err != nil {
				return fmt.Errorf("rotate personal app credentials: %w", err)
			}
			reencrypted++
		}
		// Rank 16.5: agent_messaging_channels (after mcp_personal_connections rank 16).
		channelSecrets, err := q.LockWorkspaceMessagingChannelSecretsForRotation(ctx, wsID)
		if err != nil {
			return fmt.Errorf("lock messaging channel secrets for rotation: %w", err)
		}
		for _, ch := range channelSecrets {
			botEnc := ch.BotTokenEnc
			if botEnc != "" {
				rotated, err := reencryptWorkspaceSecretString(deks, s.masterKey, newDEK, newVer, botEnc)
				if err != nil {
					return fmt.Errorf("rotate messaging channel bot token: %w", err)
				}
				botEnc = rotated
				reencrypted++
			}
			sigEnc := ch.SigningSecretEnc
			if sigEnc != "" {
				rotated, err := reencryptWorkspaceSecretString(deks, s.masterKey, newDEK, newVer, sigEnc)
				if err != nil {
					return fmt.Errorf("rotate messaging channel signing secret: %w", err)
				}
				sigEnc = rotated
				reencrypted++
			}
			if err := q.UpdateMessagingChannelSecrets(ctx, db.UpdateMessagingChannelSecretsParams{
				BotTokenEnc:      botEnc,
				SigningSecretEnc: sigEnc,
				UpdatedAt:        now,
				WorkspaceID:      wsID,
				ID:               ch.ID,
			}); err != nil {
				return fmt.Errorf("save rotated messaging channel secrets: %w", err)
			}
		}
		totalSecrets, err := q.CountWorkspaceEncryptedSecrets(ctx, wsID)
		if err != nil {
			return fmt.Errorf("count workspace encrypted secrets after rotation: %w", err)
		}
		createdAt := createdKey.CreatedAt
		if lastRotated == nil {
			rot := now
			lastRotated = &rot
		}
		out = RotateDEKResult{
			EncryptionStatus: EncryptionStatus{
				ActiveKeyVersion:     newVer,
				ActiveKeyCreatedAt:   &createdAt,
				LastRotatedAt:        lastRotated,
				RetiredKeyCount:      retiredCount,
				EncryptedSecretCount: totalSecrets,
			},
			ReencryptedCount: reencrypted,
		}
		return nil
	})
	return out, err
}

func shouldRedactRunForViewer(ctx context.Context) bool {
	if run, ok := RunPrincipalFrom(ctx); ok {
		hasOrigin, _, role := run.OriginViewer()
		return hasOrigin && role != RoleOwner
	}
	viewer, ok := ViewerFromContext(ctx)
	return ok && viewer.Role != RoleOwner
}

func loadRedactionSecretsForAgent(ctx context.Context, q *db.Queries, wsID, agentID uuid.UUID, masterSecret []byte) ([]string, error) {
	var rawEnv []byte
	if ag, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID}); err == nil {
		rawEnv = ag.EnvVars
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("load agent for redaction: %w", err)
	}
	envMap, err := resolveAgentEnvVarsTx(ctx, q, wsID, agentID, rawEnv, masterSecret)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(envMap))
	secrets := make([]string, 0, len(envMap))
	for _, val := range envMap {
		if len(val) < 4 {
			continue
		}
		if _, dup := seen[val]; dup {
			continue
		}
		seen[val] = struct{}{}
		secrets = append(secrets, val)
	}
	slices.SortFunc(secrets, func(a, b string) int {
		if c := cmp.Compare(len(b), len(a)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return secrets, nil
}

func isSensitiveToolKey(key string) bool {
	lower := strings.ToLower(key)
	for _, token := range []string{"secret", "token", "password", "api_key", "apikey", "authorization", "private_key"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func replaceSecretsInText(s string, secrets []string) string {
	for _, sec := range secrets {
		if sec != "" && strings.Contains(s, sec) {
			s = strings.ReplaceAll(s, sec, redactedSecretToken)
		}
	}
	return s
}

func scrubToolStringPatterns(s string) string {
	if s == redactedSecretToken || s == redactedToolToken {
		return s
	}
	s = bearerValuePattern.ReplaceAllString(s, redactedToolToken)
	s = skTokenPattern.ReplaceAllString(s, redactedToolToken)
	return s
}

func scrubJSONValue(v any, secrets []string, isTool bool, depth int) any {
	switch typed := v.(type) {
	case string:
		replaced := replaceSecretsInText(typed, secrets)
		if isTool && depth > 0 && depth < 6 {
			trimmed := strings.TrimSpace(typed)
			if (strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) ||
				(strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")) {
				var nested any
				if json.Unmarshal([]byte(typed), &nested) == nil {
					scrubbedNested := scrubJSONValue(nested, secrets, true, depth+1)
					if encoded, err := json.Marshal(scrubbedNested); err == nil {
						return string(encoded)
					}
				}
			}
		}
		if isTool {
			replaced = scrubToolStringPatterns(replaced)
		}
		return replaced
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, child := range typed {
			if isTool && depth > 0 && isSensitiveToolKey(k) {
				if childStr, ok := child.(string); ok {
					afterSecrets := replaceSecretsInText(childStr, secrets)
					if afterSecrets == redactedSecretToken {
						out[k] = redactedSecretToken
						continue
					}
				}
				out[k] = redactedToolToken
				continue
			}
			// Also scrub top-level sensitive keys if payload is a flat map rather than {args,result}.
			if isTool && depth == 0 && isSensitiveToolKey(k) {
				if childStr, ok := child.(string); ok {
					afterSecrets := replaceSecretsInText(childStr, secrets)
					if afterSecrets == redactedSecretToken {
						out[k] = redactedSecretToken
						continue
					}
				}
				out[k] = redactedToolToken
				continue
			}
			out[k] = scrubJSONValue(child, secrets, isTool, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = scrubJSONValue(elem, secrets, isTool, depth+1)
		}
		return out
	default:
		return v
	}
}

func redactRunEventPayload(kind string, payload json.RawMessage, secrets []string) json.RawMessage {
	isTool := kind == protocol.EventKindToolStart || kind == protocol.EventKindToolUpdate || kind == protocol.EventKindToolEnd
	if !isTool && len(secrets) == 0 {
		return payload
	}
	var parsed any
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return json.RawMessage(replaceSecretsInText(string(payload), secrets))
	}
	scrubbed := scrubJSONValue(parsed, secrets, isTool, 0)
	encoded, err := json.Marshal(scrubbed)
	if err != nil {
		return json.RawMessage(replaceSecretsInText(string(payload), secrets))
	}
	return encoded
}
