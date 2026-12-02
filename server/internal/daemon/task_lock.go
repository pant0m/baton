package daemon

import "context"

func taskLockKey(gitRootLockKey, issueID string) string {
	return gitRootLockKey + "\x00task:" + issueID
}

// Only one writable session holds a task key, so it has at most one outgoing
// wait. Decline the last edge of a mixed hierarchy/prerequisite cycle.
func (l *DirLocks) acquireSource(ctx context.Context, receiver, source string) (func(), error) {
	l.mu.Lock()
	for key := source; key != ""; key = l.sourceWaits[key] {
		if key == receiver {
			l.mu.Unlock()
			return nil, nil
		}
	}
	if l.sourceWaits == nil {
		l.sourceWaits = make(map[string]string)
	}
	l.sourceWaits[receiver] = source
	l.mu.Unlock()
	defer func() { l.mu.Lock(); delete(l.sourceWaits, receiver); l.mu.Unlock() }()
	return l.acquire(ctx, source)
}
