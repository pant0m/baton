package migrations_test

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"strconv"
	"strings"
	"testing"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"

	"github.com/google/uuid"
)

func TestMCPSecretStorageUpgrade(t *testing.T) {
	ctx := t.Context()
	files, err := fs.Glob(schema.FS, "???_mcp_secret_storage.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("locate MCP secret migration: %v %v", files, err)
	}
	version, err := strconv.Atoi(files[0][:3])
	if err != nil {
		t.Fatal(err)
	}
	pool := testutil.NewEmptyDB(t)
	if _, err = migrations.Up(ctx, pool, migrationsThrough(t, version-1)); err != nil {
		t.Fatal(err)
	}
	ws, id := uuid.New(), uuid.New()
	key := strings.Repeat("m", 32)
	legacy := sha256.Sum256([]byte("baton-mcp-oauth-v1:" + key))
	block, _ := aes.NewCipher(legacy[:])
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	rand.Read(nonce)
	old := base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte("legacy-token"), nil))
	_, err = pool.Exec(ctx, `INSERT INTO mcp_servers(id,workspace_id,name,normalized_name,transport,headers,oauth_access_token_enc,oauth_last_error,created_by,created_at,updated_at) VALUES($1,$2,'remote','remote','http','{"X-Key":"original"}',$3,'legacy provider diagnostic',gen_random_uuid(),now(),now())`, id, ws, old)
	if err != nil {
		t.Fatal(err)
	}
	through := migrationsThrough(t, version)
	t.Setenv("BATON_JWT_SECRET", strings.Repeat("w", 32))
	if _, err = migrations.Up(ctx, pool, through); err == nil {
		t.Fatal("wrong migration key accepted")
	}
	t.Setenv("BATON_JWT_SECRET", key)
	if _, err = migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	var h, a, diagnostic string
	read := func() {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT headers->>'X-Key',oauth_access_token_enc,oauth_last_error FROM mcp_servers WHERE workspace_id=$1 AND id=$2`, ws, id).Scan(&h, &a, &diagnostic); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if diagnostic != "" {
		t.Fatal("legacy provider diagnostic remains visible")
	}
	if h == "original" || a == old {
		t.Fatal("legacy values survived migration")
	}
	if _, err = migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	read()
	raw, err := base64.StdEncoding.DecodeString(a)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil || h != "original" || string(plain) != "legacy-token" {
		t.Fatal("rollback did not preserve legacy credentials")
	}
}
