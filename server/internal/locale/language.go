package locale

import (
	"strings"

	"golang.org/x/text/language"
)

const (
	English = "en"
	Chinese = "zh-CN"
)

func FromAcceptLanguage(header string) string {
	tags, _, err := language.ParseAcceptLanguage(header)
	if err == nil && len(tags) > 0 && strings.HasPrefix(tags[0].String(), "en") {
		return English
	}
	return Chinese
}

func Text(preference, chinese, english string) string {
	if preference == English {
		return english
	}
	return chinese
}
