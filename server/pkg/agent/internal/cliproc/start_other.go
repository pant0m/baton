//go:build !unix

package cliproc

func isTextFileBusy(error) bool {
	return false
}
