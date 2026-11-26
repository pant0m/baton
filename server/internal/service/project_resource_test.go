package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestRepositoryIndexSizeErrorMapsToURLValidation(t *testing.T) {
	pgErr := &pgconn.PgError{Code: "54000"}
	err := projectWriteError("add project resource", fmt.Errorf("insert: %w", pgErr))
	var validation ErrValidation
	if !errors.As(err, &validation) || validation.Field != "url" {
		t.Fatalf("index size error = %v, want validation on url", err)
	}
}
