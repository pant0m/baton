package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

type identity struct {
	MachineID      string `json:"machine_id"`
	DaemonSecret   string `json:"daemon_secret"`
	LastGeneration *int64 `json:"last_generation,omitempty"`
}

func loadIdentity(dir string) (identity, error) {
	path := filepath.Join(dir, "identity.json")
	var id identity
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		secret := make([]byte, 32)
		rand.Read(secret)
		id = identity{MachineID: uuid.NewString(), DaemonSecret: hex.EncodeToString(secret)}
		return id, writeJSONAtomic(path, id)
	}
	if err != nil {
		return id, err
	}
	if err := json.Unmarshal(data, &id); err != nil {
		return id, errors.New("invalid daemon identity file")
	}
	secret, err := hex.DecodeString(id.DaemonSecret)
	machine, uuidErr := uuid.Parse(id.MachineID)
	if err != nil || len(secret) != 32 || uuidErr != nil || machine == uuid.Nil ||
		(id.LastGeneration != nil && *id.LastGeneration < 1) {
		return id, errors.New("invalid daemon identity fields")
	}
	return id, nil
}

func writeJSONAtomic(path string, value any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".baton-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := json.NewEncoder(file).Encode(value); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

func readJSONFile(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}
