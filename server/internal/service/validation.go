package service

import (
	"fmt"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxDisplayNameRunes = 80

func validateEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	invalid := ErrValidation{Field: "email", Message: "email must be a valid address"}
	if len(email) > 254 || strings.ContainsFunc(email, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return "", invalid
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return "", invalid
	}
	local, domain, found := strings.Cut(email, "@")
	if !found || local == "" || (domain != "localhost" && !strings.Contains(domain, ".")) {
		return "", invalid
	}
	return email, nil
}

func validateDisplayName(name string) (string, error) {
	return validateName(name, "name", maxDisplayNameRunes)
}

func validateName(name, field string, maxRunes int) (string, error) {
	if strings.ContainsFunc(name, unicode.IsControl) {
		return "", ErrValidation{Field: field, Message: field + " must not contain control characters"}
	}
	name = strings.TrimSpace(name)
	if count := utf8.RuneCountInString(name); count < 1 || count > maxRunes {
		return "", ErrValidation{Field: field, Message: fmt.Sprintf("%s must be 1 to %d characters", field, maxRunes)}
	}
	return name, nil
}
