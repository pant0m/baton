package service_test

import (
	"testing"

	"baton/server/internal/config"
	"baton/server/internal/service"
)

func TestSignupAllowed(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		cfg  config.Config
		want bool
	}{
		{"open", config.Config{AllowSignup: true}, true},
		{"closed", config.Config{}, false},
		{"listed email", config.Config{AllowedEmails: []string{"alice@x.com"}}, true},
		{"listed domain", config.Config{AllowedEmails: []string{"bob@x.com"}, AllowedEmailDomains: []string{"x.com"}}, true},
		{"unlisted", config.Config{AllowSignup: true, AllowedEmails: []string{"bob@x.com"}, AllowedEmailDomains: []string{"y.com"}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := service.SignupAllowed(tt.cfg, "alice@x.com"); got != tt.want {
				t.Errorf("SignupAllowed() = %v, want %v", got, tt.want)
			}
		})
	}
}
