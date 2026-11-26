package service

var ReservedSlugs = map[string]struct{}{
	"login":      {},
	"logout":     {},
	"onboarding": {},
	"cli-auth":   {},
	"auth":       {},
	"api":        {},
	"settings":   {},
	"new":        {},
	"health":     {},
	"static":     {},
	"assets":     {},
	"admin":      {},
	"workspaces": {},
	"invite":     {},
}
