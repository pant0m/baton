package workspacekey

import (
	"context"
	"encoding/json"
	"fmt"

	db "baton/server/pkg/db/generated"
	"github.com/google/uuid"
)

type Key []byte

func (key Key) Encrypt(value string) (string, error) { return Seal(key, []byte(value)) }
func (key Key) Decrypt(value string) (string, error) {
	plain, err := Open(key, value)
	return string(plain), err
}

type Transform func(string) (string, error)

func MapValues(m map[string]string, transform Transform) error {
	for name, value := range m {
		next, err := transform(value)
		if err != nil {
			return err
		}
		m[name] = next
	}
	return nil
}

func rewriteJSON(raw []byte, transform Transform) ([]byte, int64, error) {
	var values map[string]string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, 0, fmt.Errorf("decode MCP credentials: %w", err)
	}
	if err := MapValues(values, transform); err != nil {
		return nil, 0, err
	}
	encoded, err := json.Marshal(values)
	return encoded, int64(len(values)), err
}

// RewriteMCP visits the stable credential columns shared by migrations and rotation.
func RewriteMCP(ctx context.Context, q *db.Queries, ws uuid.UUID, newVersion int32, transforms func(int32) (Transform, Transform, error)) (int64, error) {
	rows, err := q.LockWorkspaceMCPCredentials(ctx, ws)
	if err != nil {
		return 0, fmt.Errorf("lock MCP credentials: %w", err)
	}
	var count int64
	for _, r := range rows {
		field, token, err := transforms(r.SecretKeyVersion)
		if err != nil {
			return 0, err
		}
		env, n, err := rewriteJSON(r.Env, field)
		if err != nil {
			return 0, err
		}
		headers, h, err := rewriteJSON(r.Headers, field)
		if err != nil {
			return 0, err
		}
		for _, v := range []*string{&r.OauthClientSecretEnc, &r.OauthAccessTokenEnc, &r.OauthRefreshTokenEnc} {
			if *v != "" {
				next, err := token(*v)
				if err != nil {
					return 0, err
				}
				*v = next
				count++
			}
		}
		err = q.RewriteWorkspaceMCPCredentials(ctx, db.RewriteWorkspaceMCPCredentialsParams{WorkspaceID: ws, ID: r.ID, SecretKeyVersion: newVersion, Env: env, Headers: headers, OauthClientSecretEnc: r.OauthClientSecretEnc, OauthAccessTokenEnc: r.OauthAccessTokenEnc, OauthRefreshTokenEnc: r.OauthRefreshTokenEnc})
		if err != nil {
			return 0, fmt.Errorf("rewrite MCP credentials: %w", err)
		}
		count += n + h
	}
	private, err := q.LockPrivateMCPCredentials(ctx, ws)
	if err != nil {
		return 0, fmt.Errorf("lock private MCP credentials: %w", err)
	}
	for _, r := range private {
		field, _, err := transforms(r.SecretKeyVersion)
		if err != nil {
			return 0, err
		}
		env, n, err := rewriteJSON(r.Env, field)
		if err != nil {
			return 0, err
		}
		headers, h, err := rewriteJSON(r.Headers, field)
		if err != nil {
			return 0, err
		}
		err = q.RewritePrivateMCPCredentials(ctx, db.RewritePrivateMCPCredentialsParams{WorkspaceID: ws, ID: r.ID, SecretKeyVersion: newVersion, Env: env, Headers: headers})
		if err != nil {
			return 0, fmt.Errorf("rewrite private MCP credentials: %w", err)
		}
		count += n + h
	}
	return count, nil
}

func Reencrypt(oldKey, newKey Key) Transform {
	return func(value string) (string, error) {
		plain, err := oldKey.Decrypt(value)
		if err != nil {
			return "", err
		}
		return newKey.Encrypt(plain)
	}
}
