package handler_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
)

func previewAttachment(t *testing.T, f projectFixture, ref string) (*http.Response, string) {
	t.Helper()
	return download(t, f, ref+"/preview", "")
}

func assertPreviewHeaders(t *testing.T, header http.Header) {
	t.Helper()
	for name, value := range map[string]string{
		"Content-Type":            "application/json",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Cache-Control":           "private, no-store",
	} {
		if got := header.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

type attachmentPreviewBody struct {
	ID, Filename, Kind, Content string
	Size                        int64
	Truncated                   bool
}

func decodePreview(t *testing.T, resp *http.Response, body string) attachmentPreviewBody {
	t.Helper()
	var preview attachmentPreviewBody
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &preview) != nil {
		t.Fatalf("preview = %d %.200s", resp.StatusCode, body)
	}
	return preview
}

func TestAttachmentPreviewReturnsTextAsJSON(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	for _, tc := range []struct{ name, stored, contents, kind string }{
		{"notes.txt", "notes.txt", "Release notes\n", "text"},
		{"build.log", "build.log", "step 1 ok\nstep 2 ok\n", "text"},
		{"config.YAML", "config.YAML", "key: value\n", "text"},
		{"main.go", "main.go", "package main\n", "text"},
		{"Dockerfile", "Dockerfile", "FROM scratch\n", "text"},
		{".env.example", "env.example", "TOKEN=\n", "text"},
		{"page.html", "page.html", `<script>alert("x")</script>`, "text"},
		{"data.csv", "data.csv", "name,count\n\"a, b\",1\n", "csv"},
		{"data.tsv", "data.tsv", "name\tcount\nalpha\t1\n", "csv"},
		{"résumé.md", "résumé.md", "# 标题\n", "text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uploadAttachment(t, f, tc.name, []byte(tc.contents))
			resp, body := previewAttachment(t, f, id)
			assertPreviewHeaders(t, resp.Header)
			fields := projectFields(t, resp, body, http.StatusOK)
			assertWorkflowKeys(t, fields, "id", "filename", "content_type", "size", "url", "created_at", "kind", "content", "truncated")
			preview := decodePreview(t, resp, body)
			if preview.ID != id || preview.Filename != tc.stored || preview.Kind != tc.kind || preview.Content != tc.contents ||
				preview.Size != int64(len(tc.contents)) || preview.Truncated {
				t.Fatalf("preview = %+v", preview)
			}
			if strings.ContainsAny(body, "<>") {
				t.Errorf("markup is not escaped in the JSON body: %s", body)
			}
		})
	}
}

func TestAttachmentPreviewTruncatesOnARuneBoundary(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	const limit = 64 << 10
	for _, tc := range []struct {
		name, contents, want string
		truncated            bool
	}{
		{"exact.txt", strings.Repeat("a", limit), strings.Repeat("a", limit), false},
		{"three-byte.txt", strings.Repeat("b", limit-1) + "画tail", strings.Repeat("b", limit-1), true},
		{"four-byte.txt", strings.Repeat("c", limit-2) + "😀tail", strings.Repeat("c", limit-2), true},
		{"whole-rune.txt", strings.Repeat("d", limit-3) + "画tail", strings.Repeat("d", limit-3) + "画", true},
		// Only the bytes within the limit are read, so binary content after them does not matter.
		{"nul-after-limit.log", strings.Repeat("e", limit) + "\x00", strings.Repeat("e", limit), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uploadAttachment(t, f, tc.name, []byte(tc.contents))
			resp, body := previewAttachment(t, f, id)
			preview := decodePreview(t, resp, body)
			if preview.Content != tc.want || preview.Truncated != tc.truncated || preview.Size != int64(len(tc.contents)) {
				t.Fatalf("preview has %d content bytes, truncated %v, size %d; want %d bytes, truncated %v",
					len(preview.Content), preview.Truncated, preview.Size, len(tc.want), tc.truncated)
			}
			if !utf8.ValidString(preview.Content) || len(preview.Content) > limit {
				t.Fatalf("preview content is not valid UTF-8 within the limit")
			}
		})
	}
}

func TestAttachmentPreviewRejectsBinaryAndOtherFormats(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	for _, tc := range []struct{ name, contents string }{
		{"nul.txt", "text\x00more"},
		{"latin1.txt", "caf\xe9"},
		{"truncated-rune.txt", "ends mid-rune \xe7\x94"},
		{"pixel.png", "\x89PNG\r\n\x1a\n"},
		{"paper.pdf", "%PDF-1.7"},
		{"archive.zip", "PK\x03\x04"},
		{"notes", "a file without an extension"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uploadAttachment(t, f, tc.name, []byte(tc.contents))
			resp, body := previewAttachment(t, f, id)
			assertStatusError(t, resp, body, http.StatusUnsupportedMediaType, "unsupported_media_type", "")
			assertPreviewHeaders(t, resp.Header)
		})
	}
}

func TestAttachmentPreviewFollowsDownloadAuthorization(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	id := uploadAttachment(t, f, "private.txt", []byte("private"))
	other, _ := f.member(t, f.otherWorkspace(t), "preview-outsider@x.com", "member")
	var want string
	for _, ref := range []string{id, uuid.NewString(), "not-a-uuid", uuid.Nil.String()} {
		resp, body := previewAttachment(t, other, ref)
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
		assertPreviewHeaders(t, resp.Header)
		downloadResp, downloadBody := download(t, other, ref, "")
		if downloadResp.StatusCode != resp.StatusCode || !bytes.Equal([]byte(downloadBody), []byte(body)) {
			t.Errorf("preview of %s = %d %s, download = %d %s", ref, resp.StatusCode, body, downloadResp.StatusCode, downloadBody)
		}
		if want == "" {
			want = body
		} else if want != body {
			t.Errorf("404 bodies differ: %s / %s", want, body)
		}
	}

	req, err := http.NewRequestWithContext(t.Context(), "GET", f.server.URL+"/api/attachments/"+id+"/preview", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, body := attachmentRequest(t, http.DefaultClient, req)
	assertStatusError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
	assertPreviewHeaders(t, resp.Header)

	token := createAccessToken(t, f.server, f.client, f.csrf, `{"name":"Preview"}`)
	req.Header.Set("Authorization", "Bearer "+token.Token)
	resp, body = attachmentRequest(t, http.DefaultClient, req)
	if preview := decodePreview(t, resp, body); preview.Content != "private" {
		t.Fatalf("bearer preview = %+v", preview)
	}
}
