package service

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestDocBodyVectors(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/doc-body.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Unit string
		Repeat     int
		Valid      bool
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, v := range cases {
		t.Run(v.Name, func(t *testing.T) {
			unit, err := base64.StdEncoding.DecodeString(v.Unit)
			if err != nil {
				t.Fatal(err)
			}
			_, err = validateDocContent(strings.Repeat(string(unit), v.Repeat))
			if (err == nil) != v.Valid {
				t.Fatal(err)
			}
		})
	}
}

func TestNeutralDocLabelFitsTheAdmittedBody(t *testing.T) {
	t.Parallel()
	link := "[x](mention://doc/11111111-1111-4111-8111-111111111111)"
	if out, _ := validateDocContent(link); !strings.HasPrefix(out, "[doc]") {
		t.Fatal(out)
	}
	body := strings.Repeat("a", maxDocContentSize-len(link)-1) + " " + link
	out, err := validateDocContent(body)
	if err != nil || len(out) > maxDocContentSize || !strings.Contains(out, "[d](mention://doc/") {
		t.Fatal(len(out), err)
	}
}
