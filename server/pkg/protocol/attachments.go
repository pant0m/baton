package protocol

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

type AttachmentSnapshot struct {
	ID          uuid.UUID `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int64     `json:"size"`
}

// AppendAttachmentInstructions formats the same references for prompts and live steering.
func AppendAttachmentInstructions(body string, attachments []AttachmentSnapshot) string {
	if len(attachments) == 0 {
		return body
	}
	var prompt strings.Builder
	if body != "" {
		prompt.WriteString(body)
		prompt.WriteString("\n\n")
	}
	prompt.WriteString("Attachments (the download command prints the local scratch file path):\n")
	for _, file := range attachments {
		fmt.Fprintf(&prompt, "- %q (%s, %d bytes): baton attachment download %s --output %s\n",
			file.Filename, file.ContentType, file.Size, file.ID, file.ID)
	}
	return prompt.String()
}
