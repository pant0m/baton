//go:build unix

package cliproc

import (
	"errors"
	"syscall"
)

func isTextFileBusy(err error) bool {
	return errors.Is(err, syscall.ETXTBSY)
}
