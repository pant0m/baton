package realtime

import (
	"encoding/json"

	"github.com/google/uuid"
)

type Actor struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

type Event struct {
	Type        string     `json:"type"`
	WorkspaceID uuid.UUID  `json:"workspace_id"`
	Actor       *Actor     `json:"actor"`
	Payload     any        `json:"payload"`
	UserID      *uuid.UUID `json:"-"`
}

func (e Event) Encode() ([]byte, error) {
	return json.Marshal(e)
}
