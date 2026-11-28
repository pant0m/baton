package protocol

import "github.com/google/uuid"

type DirectoryWaitRequest struct {
	RuntimeID    uuid.UUID `json:"runtime_id"`
	Generation   int64     `json:"generation"`
	Waiting      bool      `json:"waiting"`
	BlockerRunID uuid.UUID `json:"blocker_run_id"`
}
