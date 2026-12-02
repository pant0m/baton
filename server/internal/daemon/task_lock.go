package daemon

func taskLockKey(gitRootLockKey, issueID string) string {
	return gitRootLockKey + "\x00task:" + issueID
}
