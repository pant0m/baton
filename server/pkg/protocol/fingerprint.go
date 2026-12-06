package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
)

var (
	fingerprintDateTime = regexp.MustCompile(`\d{4}-\d{2}-\d{2}(?:[T ]\d{1,2}:\d{2}(?::\d{2})?(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?)?`)
	fingerprintClock    = regexp.MustCompile(`\b\d{1,2}:\d{2}:\d{2}(?:[.,]\d+)?\b`)
	fingerprintDuration = regexp.MustCompile(`\b\d+(?:\.\d+)?\s*(?:ns|µs|us|ms|s|secs?|seconds?|m|mins?|minutes?|h)\b`)
	fingerprintPath     = regexp.MustCompile(`(^|[\s'"(=\[,])(?:[A-Za-z]:)?[/\\](?:[^\s/\\'"()\[\],]+[/\\])+`)
	fingerprintHex      = regexp.MustCompile(`\b0x[0-9a-fA-F]+\b`)
	fingerprintSpace    = regexp.MustCompile(`\s+`)
)

// NormalizeFailureOutput removes the parts of check output that change between
// two runs of the same failure: timestamps, durations, directories of absolute
// paths and memory addresses.
func NormalizeFailureOutput(output string) string {
	out := fingerprintDateTime.ReplaceAllString(output, "<time>")
	out = fingerprintClock.ReplaceAllString(out, "<time>")
	out = fingerprintDuration.ReplaceAllString(out, "<duration>")
	out = fingerprintPath.ReplaceAllString(out, "${1}<path>/")
	out = fingerprintHex.ReplaceAllString(out, "<hex>")
	return strings.TrimSpace(fingerprintSpace.ReplaceAllString(out, " "))
}

// FailureFingerprint identifies a failure so that two attempts failing the same
// way can be recognised. Failed checks are identified by name and normalised
// output tail; a failure without failed checks is identified by its failure code.
func FailureFingerprint(results []VerificationCheckResult, failureCode string) string {
	entries := make([]string, 0, len(results))
	for _, r := range results {
		if r.Passed {
			continue
		}
		entries = append(entries, r.Name+"\x00"+NormalizeFailureOutput(r.OutputSnippet))
	}
	if len(entries) == 0 {
		if failureCode == "" {
			return ""
		}
		return "code:" + failureCode
	}
	slices.Sort(entries)
	sum := sha256.Sum256([]byte(strings.Join(entries, "\x01")))
	return "checks:" + hex.EncodeToString(sum[:16])
}
