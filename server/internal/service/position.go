package service

const issuePositionStep = 1024

// Between finds a position in the space between the two adjacent cards.
func Between(before, after *float64) (float64, bool) {
	switch {
	case before == nil && after == nil:
		return 0, true
	case before == nil:
		pos := *after - issuePositionStep
		return pos, pos < *after
	case after == nil:
		pos := *before + issuePositionStep
		return pos, pos > *before
	default:
		// Halve each end first so the sum cannot overflow.
		pos := *before/2 + *after/2
		return pos, *after-*before >= 1e-6 && *before < pos && pos < *after
	}
}
