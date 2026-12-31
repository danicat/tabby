// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/danicat/tabby/internal/domain"
)

// SanitizeFileExtension returns a safe lowercase dot-prefixed extension (or ".bin").
func SanitizeFileExtension(fileName string) string {
	raw := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(fileName)), "."))
	if len(raw) == 0 || len(raw) > 12 {
		return ".bin"
	}
	for i := range len(raw) {
		ch := raw[i]
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
			return ".bin"
		}
	}
	return "." + raw
}

func audioMimeByExt(ext string) (string, bool) {
	switch ext {
	case ".mp3":
		return "audio/mpeg", true
	case ".wav":
		return "audio/wav", true
	case ".ogg":
		return "audio/ogg", true
	case ".flac":
		return "audio/flac", true
	case ".aac":
		return "audio/aac", true
	case ".m4a":
		return "audio/mp4", true
	default:
		return "", false
	}
}

func detectFileMime(ext string, header []byte) string {
	switch ext {
	case ".md", ".markdown", ".mdx":
		return "text/markdown"
	case ".yaml", ".yml":
		return "text/yaml"
	case ".json":
		return "application/json"
	case ".csv":
		return "text/csv"
	case ".tsv":
		return "text/tab-separated-values"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".html", ".htm":
		return "text/html"
	case ".r", ".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".rs", ".sh", ".sql", ".toml", ".log", ".txt", ".diff", ".patch":
		return "text/plain"
	}
	for _, candidate := range []string{mime.TypeByExtension(ext), http.DetectContentType(header)} {
		if candidate == "" {
			continue
		}
		if mediaType, _, err := mime.ParseMediaType(candidate); err == nil && mediaType != "" {
			return mediaType
		}
	}
	return "application/octet-stream"
}

func isASCIIBrand(b []byte) bool {
	for _, ch := range b {
		valid := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == ' ' || ch == '-' || ch == '_'
		if !valid {
			return false
		}
	}
	return true
}

// DetectMediaMagic sniffs media kind, MIME type, and canonical extension from
// the leading bytes and file name of an attachment.
func DetectMediaMagic(header []byte, fileName string) (domain.MediaKind, string, string, error) {
	if len(header) == 0 {
		return "", "", "", fmt.Errorf("%w: attachment payload is empty", ErrInvalidInput)
	}

	ext := SanitizeFileExtension(fileName)
	isFtyp := len(header) >= 12 && bytes.Equal(header[4:8], []byte("ftyp")) && isASCIIBrand(header[8:12])

	switch {
	// Images
	case len(header) >= 8 && bytes.Equal(header[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return domain.MediaImage, "image/png", ".png", nil
	case len(header) >= 3 && header[0] == 0xff && header[1] == 0xd8 && header[2] == 0xff:
		return domain.MediaImage, "image/jpeg", ".jpg", nil
	case len(header) >= 6 && (bytes.Equal(header[:6], []byte("GIF87a")) || bytes.Equal(header[:6], []byte("GIF89a"))):
		return domain.MediaImage, "image/gif", ".gif", nil
	case len(header) >= 12 && bytes.Equal(header[:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WEBP")):
		return domain.MediaImage, "image/webp", ".webp", nil

	// Audio (ISO BMFF M4A checked before MP4/MOV video)
	case isFtyp && (ext == ".m4a" || bytes.Equal(header[8:12], []byte("M4A "))):
		return domain.MediaAudio, "audio/mp4", ".m4a", nil

	// Video
	case isFtyp && (ext == ".mov" || bytes.Equal(header[8:12], []byte("qt  "))):
		return domain.MediaVideo, "video/quicktime", ".mov", nil
	case isFtyp:
		return domain.MediaVideo, "video/mp4", ".mp4", nil
	case len(header) >= 4 && bytes.Equal(header[:4], []byte{0x1a, 0x45, 0xdf, 0xa3}) && bytes.Contains(bytes.ToLower(header[:min(len(header), 512)]), []byte("webm")):
		return domain.MediaVideo, "video/webm", ".webm", nil

	// Audio magic bytes
	case len(header) >= 3 && bytes.Equal(header[:3], []byte("ID3")):
		return domain.MediaAudio, "audio/mpeg", ".mp3", nil
	case len(header) >= 2 && header[0] == 0xff && (header[1] == 0xfb || header[1] == 0xf3 || header[1] == 0xf2 || header[1] == 0xfa):
		return domain.MediaAudio, "audio/mpeg", ".mp3", nil
	case len(header) >= 12 && bytes.Equal(header[:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WAVE")):
		return domain.MediaAudio, "audio/wav", ".wav", nil
	case len(header) >= 4 && bytes.Equal(header[:4], []byte("OggS")):
		return domain.MediaAudio, "audio/ogg", ".ogg", nil
	case len(header) >= 4 && bytes.Equal(header[:4], []byte("fLaC")):
		return domain.MediaAudio, "audio/flac", ".flac", nil
	}

	if audioMime, ok := audioMimeByExt(ext); ok {
		return domain.MediaAudio, audioMime, ext, nil
	}

	return domain.MediaFile, detectFileMime(ext, header), ext, nil
}

// SanitizeBlobName produces a safe display filename with the canonical extension.
func SanitizeBlobName(raw, ext string) string {
	stem := strings.TrimSuffix(filepath.Base(strings.TrimSpace(raw)), filepath.Ext(strings.TrimSpace(raw)))
	var b strings.Builder
	for _, r := range stem {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	clean := strings.Trim(b.String(), ".-_")
	if clean == "" {
		clean = "attachment"
	}
	if len(clean) > 48 {
		clean = clean[:48]
	}
	return clean + ext
}
