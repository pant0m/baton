// Package workspacekey manages the data keys shared by workspace credentials.
package workspacekey

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"time"

	db "baton/server/pkg/db/generated"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func KEK(secret []byte) []byte {
	h := sha256.New()
	h.Write([]byte("baton-kek-v1:"))
	if len(secret) == 0 {
		h.Write([]byte("default-dev-kek"))
	} else {
		h.Write(secret)
	}
	return h.Sum(nil)
}

func Seal(kek, dek []byte) (string, error) {
	block, err := aes.NewCipher(kek)
	if err != nil {
		return "", fmt.Errorf("create KEK cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create KEK GCM: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate KEK nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, dek, nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func Open(kek []byte, wrapped string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(wrapped)
	if err != nil {
		return nil, fmt.Errorf("decode wrapped DEK: %w", err)
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, fmt.Errorf("create KEK cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create KEK GCM: %w", err)
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return nil, errors.New("encrypted value is truncated")
	}
	dek, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return nil, fmt.Errorf("open encrypted value: %w", err)
	}
	return dek, nil
}

func Active(ctx context.Context, q *db.Queries, wsID uuid.UUID, masterSecret []byte, now time.Time) (int32, []byte, error) {
	kek := KEK(masterSecret)
	active, err := q.GetActiveWorkspaceDEK(ctx, wsID)
	if err == nil {
		dek, uErr := Open(kek, active.WrappedDek)
		if uErr != nil {
			return 0, nil, uErr
		}
		return active.KeyVersion, dek, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, fmt.Errorf("load active workspace DEK: %w", err)
	}
	existing, err := q.ListWorkspaceDEKsForUpdate(ctx, wsID)
	if err != nil {
		return 0, nil, fmt.Errorf("lock workspace DEKs: %w", err)
	}
	var maxVer int32
	for _, row := range existing {
		if row.Status == "active" {
			dek, uErr := Open(kek, row.WrappedDek)
			if uErr != nil {
				return 0, nil, uErr
			}
			return row.KeyVersion, dek, nil
		}
		if row.KeyVersion > maxVer {
			maxVer = row.KeyVersion
		}
	}
	dek := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return 0, nil, fmt.Errorf("generate workspace DEK: %w", err)
	}
	wrapped, err := Seal(kek, dek)
	if err != nil {
		return 0, nil, err
	}
	created, err := q.CreateWorkspaceDEK(ctx, db.CreateWorkspaceDEKParams{
		WorkspaceID: wsID,
		KeyVersion:  maxVer + 1,
		WrappedDek:  wrapped,
		Status:      "active",
		CreatedAt:   now,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("create workspace DEK: %w", err)
	}
	return created.KeyVersion, dek, nil
}

func Load(ctx context.Context, q *db.Queries, ws uuid.UUID, version int32, master []byte) ([]byte, error) {
	wrapped, err := q.GetWorkspaceDEKVersion(ctx, db.GetWorkspaceDEKVersionParams{WorkspaceID: ws, KeyVersion: version})
	if err != nil {
		return nil, fmt.Errorf("load workspace key version %d: %w", version, err)
	}
	return Open(KEK(master), wrapped)
}
