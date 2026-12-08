package service_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"baton/server/internal/service"
)

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 120, B: 40, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 40, G: 180, B: 220, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeWebPChunk(fourCC string, payload []byte) []byte {
	chunkLen := uint32(len(payload))
	pad := len(payload) % 2
	riffSize := uint32(4 + 8 + len(payload) + pad)
	buf := make([]byte, 0, 8+riffSize)
	buf = append(buf, "RIFF"...)
	buf = binary.LittleEndian.AppendUint32(buf, riffSize)
	buf = append(buf, "WEBP"...)
	buf = append(buf, fourCC...)
	buf = binary.LittleEndian.AppendUint32(buf, chunkLen)
	buf = append(buf, payload...)
	if pad == 1 {
		buf = append(buf, 0)
	}
	return buf
}

func makeWebPVP8(w, h int) []byte {
	payload := make([]byte, 10)
	payload[0] = 0x10 // bit 0 == 0 => keyframe
	payload[3], payload[4], payload[5] = 0x9d, 0x01, 0x2a
	binary.LittleEndian.PutUint16(payload[6:8], uint16(w))
	binary.LittleEndian.PutUint16(payload[8:10], uint16(h))
	return makeWebPChunk("VP8 ", payload)
}

func makeWebPVP8L(w, h int) []byte {
	payload := make([]byte, 5)
	payload[0] = 0x2f
	bits := uint32(w-1) | (uint32(h-1) << 14)
	binary.LittleEndian.PutUint32(payload[1:5], bits)
	return makeWebPChunk("VP8L", payload)
}

func makeWebPVP8X(w, h int) []byte {
	payload := make([]byte, 10)
	wMinus1 := uint32(w - 1)
	hMinus1 := uint32(h - 1)
	payload[4] = byte(wMinus1)
	payload[5] = byte(wMinus1 >> 8)
	payload[6] = byte(wMinus1 >> 16)
	payload[7] = byte(hMinus1)
	payload[8] = byte(hMinus1 >> 8)
	payload[9] = byte(hMinus1 >> 16)
	return makeWebPChunk("VP8X", payload)
}

func dataURI(mime string, raw []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func TestValidateAvatarValidCases(t *testing.T) {
	t.Parallel()
	png1 := dataURI("image/png", makePNG(t, 1, 1))
	png256 := dataURI("image/png", makePNG(t, 256, 256))
	jpg64 := dataURI("image/jpeg", makeJPEG(t, 64, 64))
	jpg256 := dataURI("image/jpeg", makeJPEG(t, 256, 256))
	vp8 := dataURI("image/webp", makeWebPVP8(128, 96))
	vp8Max := dataURI("image/webp", makeWebPVP8(256, 256))
	vp8l := dataURI("image/webp", makeWebPVP8L(64, 64))
	vp8lMax := dataURI("image/webp", makeWebPVP8L(256, 256))
	vp8x := dataURI("image/webp", makeWebPVP8X(200, 150))
	vp8xMax := dataURI("image/webp", makeWebPVP8X(256, 256))

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", "   \t\n  ", ""},
		{"preset chief-fox", "preset:chief-fox", "preset:chief-fox"},
		{"preset trimmed", "  preset:shiba-inu  ", "preset:shiba-inu"},
		{"preset min len 2", "preset:a1", "preset:a1"},
		{"preset max len 32", "preset:" + strings.Repeat("a", 32), "preset:" + strings.Repeat("a", 32)},
		{"png 1x1", png1, png1},
		{"png 256x256", png256, png256},
		{"jpeg 64x64", jpg64, jpg64},
		{"jpeg 256x256", jpg256, jpg256},
		{"webp vp8", vp8, vp8},
		{"webp vp8 256x256", vp8Max, vp8Max},
		{"webp vp8l", vp8l, vp8l},
		{"webp vp8l 256x256", vp8lMax, vp8lMax},
		{"webp vp8x", vp8x, vp8x},
		{"webp vp8x 256x256", vp8xMax, vp8xMax},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := service.ValidateAvatar(tc.in)
			if err != nil {
				t.Fatalf("ValidateAvatar(%q) unexpected err = %v", tc.name, err)
			}
			if got != tc.want {
				t.Fatalf("ValidateAvatar(%q) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestValidateAvatarRejectsInvalidInputs(t *testing.T) {
	t.Parallel()
	validPNG := makePNG(t, 32, 32)
	validJPEG := makeJPEG(t, 32, 32)

	// Oversized valid PNG (> 48 KiB) via trailing padding chunk / raw bytes > 48 KiB
	oversizedWebP := makeWebPVP8(32, 32)
	oversizedWebP = append(oversizedWebP, bytes.Repeat([]byte{0}, 48*1024)...)

	// Oversized PNG image (> 48 KiB raw) with noisy pixels so zlib doesn't compress small
	noisyImg := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 200; x++ {
			v := uint8((x*73 ^ y*151 ^ (x*y)&0xff) & 0xff)
			noisyImg.SetRGBA(x, y, color.RGBA{R: v, G: v ^ 0x55, B: v ^ 0xAA, A: 255})
		}
	}
	var noisyBuf bytes.Buffer
	if err := png.Encode(&noisyBuf, noisyImg); err != nil {
		t.Fatal(err)
	}
	// If somehow under 48 KiB, append bytes to exceed 48 KiB
	oversizedPNG := noisyBuf.Bytes()
	if len(oversizedPNG) <= 48*1024 {
		oversizedPNG = append(oversizedPNG, bytes.Repeat([]byte{1}, 48*1024-len(oversizedPNG)+1)...)
	}

	// Corrupt VP8 variants
	vp8Interframe := makeWebPVP8(64, 64)
	vp8Interframe[20] |= 1 // interframe bit set

	vp8BadStart := makeWebPVP8(64, 64)
	vp8BadStart[23] = 0x00

	vp8ZeroDim := makeWebPVP8(0, 64)

	vp8lBadSig := makeWebPVP8L(64, 64)
	vp8lBadSig[20] = 0x30

	vp8lBadVer := makeWebPVP8L(64, 64)
	vp8lBadVer[24] |= 0x20 // version != 0

	vp8xBadLen := makeWebPChunk("VP8X", make([]byte, 9))
	webpUnknownChunk := makeWebPChunk("ANIM", make([]byte, 10))
	webpTruncated := makeWebPVP8(32, 32)[:19]

	cases := []struct {
		name string
		in   string
	}{
		// Invalid presets
		{"preset empty", "preset:"},
		{"preset too short", "preset:a"},
		{"preset too long", "preset:" + strings.Repeat("a", 33)},
		{"preset uppercase", "preset:Chief-Fox"},
		{"preset underscore", "preset:chief_fox"},
		{"preset leading hyphen", "preset:-fox"},
		{"preset space inside", "preset:chief fox"},
		{"preset path traversal", "preset:../etc"},
		{"preset slash", "preset:a/b"},

		// XSS & non-image schemes
		{"svg base64", dataURI("image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`))},
		{"svg plain", `data:image/svg+xml,<svg onload="alert(1)"/>`},
		{"html data uri", dataURI("text/html", []byte(`<script>alert(1)</script>`))},
		{"gif data uri", dataURI("image/gif", []byte("GIF89a"))},
		{"javascript url", "javascript:alert(1)"},
		{"http url", "http://example.com/avatar.png"},
		{"https url", "https://example.com/avatar.png"},
		{"arbitrary text", "chief-fox"},

		// Null bytes & invalid UTF-8
		{"null byte alone", "\x00"},
		{"null byte in preset", "preset:fox\x00"},
		{"invalid utf8", string([]byte{0xff, 0xfe})},

		// Base64 defects
		{"empty payload", "data:image/png;base64,"},
		{"invalid base64", "data:image/png;base64,not-valid-base64!!!"},
		{"whitespace in base64", "data:image/png;base64," + base64.StdEncoding.EncodeToString(validPNG)[:8] + "\n" + base64.StdEncoding.EncodeToString(validPNG)[8:]},

		// Size > 48 KiB
		{"oversized png", dataURI("image/png", oversizedPNG)},
		{"oversized webp", dataURI("image/webp", oversizedWebP)},

		// Dimensions > 256
		{"png width 257", dataURI("image/png", makePNG(t, 257, 64))},
		{"png height 257", dataURI("image/png", makePNG(t, 64, 257))},
		{"jpeg width 257", dataURI("image/jpeg", makeJPEG(t, 257, 64))},
		{"jpeg height 257", dataURI("image/jpeg", makeJPEG(t, 64, 257))},
		{"webp vp8 257", dataURI("image/webp", makeWebPVP8(257, 64))},
		{"webp vp8l 257", dataURI("image/webp", makeWebPVP8L(64, 257))},
		{"webp vp8x 257", dataURI("image/webp", makeWebPVP8X(257, 257))},
		{"webp vp8 zero dim", dataURI("image/webp", vp8ZeroDim)},

		// Corrupt bytes & MIME spoofing
		{"png corrupt bytes", dataURI("image/png", []byte("not a png at all"))},
		{"jpeg corrupt bytes", dataURI("image/jpeg", []byte("not a jpeg at all"))},
		{"webp corrupt bytes", dataURI("image/webp", []byte("not a webp at all"))},
		{"jpeg disguised as png", dataURI("image/png", validJPEG)},
		{"png disguised as jpeg", dataURI("image/jpeg", validPNG)},
		{"png disguised as webp", dataURI("image/webp", validPNG)},
		{"webp vp8 interframe", dataURI("image/webp", vp8Interframe)},
		{"webp vp8 bad start code", dataURI("image/webp", vp8BadStart)},
		{"webp vp8l bad signature", dataURI("image/webp", vp8lBadSig)},
		{"webp vp8l bad version", dataURI("image/webp", vp8lBadVer)},
		{"webp vp8x bad length", dataURI("image/webp", vp8xBadLen)},
		{"webp unknown chunk", dataURI("image/webp", webpUnknownChunk)},
		{"webp truncated", dataURI("image/webp", webpTruncated)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := service.ValidateAvatar(tc.in)
			var valErr service.ErrValidation
			if !errors.As(err, &valErr) || valErr.Field != "avatar" {
				t.Fatalf("ValidateAvatar(%q) = (%q, %v), want ErrValidation{Field: avatar}", tc.name, got, err)
			}
		})
	}
}
