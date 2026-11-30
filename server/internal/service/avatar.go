package service

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	maxAvatarBytes     = 48 * 1024
	maxAvatarBase64Len = ((maxAvatarBytes + 2) / 3) * 4
	maxAvatarDimension = 256
)

var (
	avatarPresetIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,31}$`)
	pngMagicHeader        = []byte("\x89PNG\r\n\x1a\n")
)

// ValidateAvatar validates a user or agent avatar value.
// Accepted values:
//   - "" (empty or whitespace-only, normalized to "") for automatic animal avatar
//   - "preset:<id>" where <id> matches ^[a-z0-9][a-z0-9-]{1,31}$
//   - "data:image/png;base64,...", "data:image/jpeg;base64,...", or "data:image/webp;base64,..."
//     with decoded payload <= 48 KiB, valid magic bytes, and 1..256 px dimensions.
func ValidateAvatar(raw string) (string, error) {
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return "", ErrValidation{Field: "avatar", Message: "avatar must be valid UTF-8 and contain no null characters"}
	}
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", nil
	}
	if id, ok := strings.CutPrefix(cleaned, "preset:"); ok {
		if !avatarPresetIDPattern.MatchString(id) {
			return "", ErrValidation{Field: "avatar", Message: "invalid avatar preset id"}
		}
		return cleaned, nil
	}

	var format, payload string
	switch {
	case strings.HasPrefix(cleaned, "data:image/png;base64,"):
		format = "png"
		payload = strings.TrimPrefix(cleaned, "data:image/png;base64,")
	case strings.HasPrefix(cleaned, "data:image/jpeg;base64,"):
		format = "jpeg"
		payload = strings.TrimPrefix(cleaned, "data:image/jpeg;base64,")
	case strings.HasPrefix(cleaned, "data:image/webp;base64,"):
		format = "webp"
		payload = strings.TrimPrefix(cleaned, "data:image/webp;base64,")
	default:
		return "", ErrValidation{Field: "avatar", Message: "avatar must be empty, preset:<id>, or a PNG/JPEG/WebP data URI"}
	}

	if payload == "" || strings.ContainsAny(payload, " \t\r\n") {
		return "", ErrValidation{Field: "avatar", Message: "invalid base64 avatar payload"}
	}
	if len(payload) > maxAvatarBase64Len {
		return "", ErrValidation{Field: "avatar", Message: fmt.Sprintf("avatar image must be at most %d bytes", maxAvatarBytes)}
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(decoded) == 0 {
		return "", ErrValidation{Field: "avatar", Message: "invalid base64 avatar payload"}
	}
	if len(decoded) > maxAvatarBytes {
		return "", ErrValidation{Field: "avatar", Message: fmt.Sprintf("avatar image must be at most %d bytes", maxAvatarBytes)}
	}

	var width, height int
	switch format {
	case "png":
		if !bytes.HasPrefix(decoded, pngMagicHeader) {
			return "", ErrValidation{Field: "avatar", Message: "invalid PNG avatar data"}
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(decoded))
		if err != nil {
			return "", ErrValidation{Field: "avatar", Message: "invalid PNG avatar data"}
		}
		width, height = cfg.Width, cfg.Height
	case "jpeg":
		if len(decoded) < 3 || decoded[0] != 0xFF || decoded[1] != 0xD8 || decoded[2] != 0xFF {
			return "", ErrValidation{Field: "avatar", Message: "invalid JPEG avatar data"}
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(decoded))
		if err != nil {
			return "", ErrValidation{Field: "avatar", Message: "invalid JPEG avatar data"}
		}
		width, height = cfg.Width, cfg.Height
	case "webp":
		w, h, err := decodeWebPDimensions(decoded)
		if err != nil {
			return "", ErrValidation{Field: "avatar", Message: "invalid WebP avatar data"}
		}
		width, height = w, h
	}

	if width < 1 || width > maxAvatarDimension || height < 1 || height > maxAvatarDimension {
		return "", ErrValidation{
			Field:   "avatar",
			Message: fmt.Sprintf("avatar image dimensions must be between 1x1 and %dx%d", maxAvatarDimension, maxAvatarDimension),
		}
	}
	return cleaned, nil
}

func decodeWebPDimensions(data []byte) (int, int, error) {
	if len(data) < 20 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return 0, 0, errors.New("invalid webp header")
	}
	riffSize := binary.LittleEndian.Uint32(data[4:8])
	if riffSize < 12 || uint64(riffSize)+8 > uint64(len(data)) {
		return 0, 0, errors.New("invalid webp riff size")
	}
	fourCC := string(data[12:16])
	chunkLen := binary.LittleEndian.Uint32(data[16:20])
	if uint64(20)+uint64(chunkLen) > uint64(riffSize)+8 {
		return 0, 0, errors.New("invalid webp chunk size")
	}
	payload := data[20 : 20+chunkLen]
	switch fourCC {
	case "VP8 ":
		if len(payload) < 10 || payload[0]&1 != 0 ||
			payload[3] != 0x9d || payload[4] != 0x01 || payload[5] != 0x2a {
			return 0, 0, errors.New("invalid vp8 frame")
		}
		w := int(binary.LittleEndian.Uint16(payload[6:8]) & 0x3FFF)
		h := int(binary.LittleEndian.Uint16(payload[8:10]) & 0x3FFF)
		return w, h, nil
	case "VP8L":
		if len(payload) < 5 || payload[0] != 0x2f {
			return 0, 0, errors.New("invalid vp8l header")
		}
		bits := binary.LittleEndian.Uint32(payload[1:5])
		if (bits>>29)&0x7 != 0 {
			return 0, 0, errors.New("invalid vp8l version")
		}
		w := int(bits&0x3FFF) + 1
		h := int((bits>>14)&0x3FFF) + 1
		return w, h, nil
	case "VP8X":
		if len(payload) != 10 {
			return 0, 0, errors.New("invalid vp8x header")
		}
		w := int(uint32(payload[4])|uint32(payload[5])<<8|uint32(payload[6])<<16) + 1
		h := int(uint32(payload[7])|uint32(payload[8])<<8|uint32(payload[9])<<16) + 1
		return w, h, nil
	default:
		return 0, 0, errors.New("unsupported webp chunk")
	}
}
