package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

const (
	// DaemonCapabilitySkillBundlesV1 advertises that the daemon resolves skill
	// references via the daemon skill-bundle resolve endpoint and caches them
	// locally by content hash instead of receiving inline skill bodies on claim.
	DaemonCapabilitySkillBundlesV1 = "skill-bundles-v1"
	// DaemonCapabilityPlatformSkillV1 advertises that the daemon consumes
	// server-delivered built-in skills and server-composed platform instructions
	// instead of hard-coded chief-of-staff text.
	DaemonCapabilityPlatformSkillV1 = "platform-skill-v1"

	SkillSourceWorkspace = "workspace"
	SkillSourceBuiltin   = "builtin"

	ChiefOfStaffSkillName = "baton-chief-of-staff"
)

// ChiefOfStaffSkillID is the stable identifier for the built-in Chief of Staff
// skill so deduplication by skill ID stays consistent across server and older
// daemons.
var ChiefOfStaffSkillID = uuid.MustParse("00000000-0000-4000-8000-00000000c051")

// HasCapability reports whether caps advertises the given protocol capability.
func HasCapability(caps []string, want string) bool {
	return want != "" && slices.Contains(caps, want)
}

// SkillRef identifies a content-addressed skill bundle in a slim run claim.
type SkillRef struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Source      string    `json:"source,omitempty"`
	ContentHash string    `json:"content_hash"`
	SizeBytes   int64     `json:"size_bytes"`
	FileCount   int       `json:"file_count,omitempty"`
}

// ResolveRunSkillRef names one missing skill bundle the daemon requests from
// the server for an active claimed run.
type ResolveRunSkillRef struct {
	ID          uuid.UUID `json:"id"`
	Source      string    `json:"source,omitempty"`
	ContentHash string    `json:"content_hash"`
}

// ResolveRunSkillsRequest asks the server for full skill bundles belonging to a
// claimed run whose content hashes were not present in the daemon's local cache.
type ResolveRunSkillsRequest struct {
	RuntimeID  uuid.UUID            `json:"runtime_id"`
	Generation int64                `json:"generation"`
	Refs       []ResolveRunSkillRef `json:"refs"`
}

// ResolveRunSkillsResponse carries resolved full skill bundles for a run.
type ResolveRunSkillsResponse struct {
	Skills []SkillBundle `json:"skills"`
}

// PlatformInstructions carries server-composed chief-of-staff instruction
// sections for daemons advertising DaemonCapabilityPlatformSkillV1.
type PlatformInstructions struct {
	SystemSection   string `json:"system_section,omitempty"`
	ChatModeSection string `json:"chat_mode_section,omitempty"`
}

// SkillBundleHash computes a deterministic SHA-256 hex digest over a skill's
// name, description, SKILL.md body, and sorted supporting files.
func SkillBundleHash(skill SkillBundle) string {
	h := sha256.New()
	writeField := func(s string) {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{':'})
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	writeField("skill-bundle-v1")
	writeField(skill.Name)
	writeField(skill.Description)
	writeField(skill.Content)
	files := make([]SkillFileBundle, len(skill.Files))
	copy(files, skill.Files)
	slices.SortFunc(files, func(a, b SkillFileBundle) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	for _, f := range files {
		writeField(f.RelPath)
		writeField(f.Content)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SkillBundleSizeBytes returns the total byte size of SKILL.md and all
// supporting files in the bundle.
func SkillBundleSizeBytes(skill SkillBundle) int64 {
	total := int64(len(skill.Content))
	for _, f := range skill.Files {
		total += int64(len(f.Content))
	}
	return total
}

// IsValidSkillContentHash reports whether hash is a 64-character lowercase hex
// SHA-256 digest.
func IsValidSkillContentHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for i := range len(hash) {
		c := hash[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// SkillRefFromBundle summarizes a full SkillBundle as a content-addressed ref.
func SkillRefFromBundle(skill SkillBundle) SkillRef {
	hash := skill.ContentHash
	if !IsValidSkillContentHash(hash) {
		hash = SkillBundleHash(skill)
	}
	size := skill.SizeBytes
	if size <= 0 {
		size = SkillBundleSizeBytes(skill)
	}
	return SkillRef{
		ID:          skill.ID,
		Name:        skill.Name,
		Description: skill.Description,
		Source:      skill.Source,
		ContentHash: hash,
		SizeBytes:   size,
		FileCount:   len(skill.Files),
	}
}
