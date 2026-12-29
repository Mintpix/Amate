//go:build !android && !ios

package daemon

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"amate/internal/protocol"
)

const (
	maxImageBytes     = 8 << 20
	maxImageDimension = 8192
	maxImagePixels    = 32 << 20
)

func imageExtension(mime string) (string, bool) {
	switch mime {
	case "image/png":
		return ".png", true
	case "image/jpeg":
		return ".jpg", true
	case "image/gif":
		return ".gif", true
	case "image/webp":
		return ".webp", true
	default:
		return "", false
	}
}

func detectImageMime(data []byte) string {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg"
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "image/gif"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	return ""
}

func validateImageDims(w, h int) error {
	if w <= 0 || h <= 0 {
		return errors.New("image has invalid dimensions")
	}
	if w > maxImageDimension || h > maxImageDimension || w*h > maxImagePixels {
		return fmt.Errorf("image dimensions %dx%d exceed the %dpx limit", w, h, maxImageDimension)
	}
	return nil
}

func validateImageBytes(data []byte, declared string) (string, error) {
	if len(data) == 0 {
		return "", errors.New("image is empty")
	}
	if len(data) > maxImageBytes {
		return "", fmt.Errorf("image exceeds %d MiB limit", maxImageBytes>>20)
	}
	detected := detectImageMime(data)
	if _, ok := imageExtension(detected); !ok {
		return "", errors.New("unsupported image format (use PNG, JPEG, GIF or WebP)")
	}
	if declared != "" && declared != detected {
		return "", fmt.Errorf("image content is %s, not %s", detected, declared)
	}
	switch detected {
	case "image/png":
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", errors.New("invalid PNG image")
		}
		if err := validateImageDims(cfg.Width, cfg.Height); err != nil {
			return "", err
		}
		// Decode fully so truncated or forged PNG chunks are rejected
		// before the payload is written to disk.
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			return "", errors.New("invalid PNG image")
		}
	case "image/jpeg", "image/gif":
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", fmt.Errorf("invalid %s image", strings.TrimPrefix(detected, "image/"))
		}
		if err := validateImageDims(cfg.Width, cfg.Height); err != nil {
			return "", err
		}
	}
	return detected, nil
}

// normalizeImageName keeps only the base filename and rewrites the
// extension to match the detected image format.
func normalizeImageName(name, mime string) string {
	ext, _ := imageExtension(mime)
	clean := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	clean = strings.TrimSpace(clean)
	if clean == "." || clean == "/" || clean == "" {
		return "image" + ext
	}
	base := strings.TrimSuffix(clean, filepath.Ext(clean))
	base = strings.TrimSpace(base)
	if base == "" || base == "." {
		base = "image"
	}
	return base + ext
}

func (s *Store) sessionImagesDir(id string) (string, error) {
	if err := validID(id); err != nil {
		return "", err
	}
	dir := filepath.Join(s.dir, "sessions", id, "images")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func (s *Store) saveImage(sessionID, name, mimeType, encoded string) (protocol.ImageAttachment, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return protocol.ImageAttachment{}, errors.New("image data is not valid base64")
	}
	mime, err := validateImageBytes(raw, mimeType)
	if err != nil {
		return protocol.ImageAttachment{}, err
	}
	ext, _ := imageExtension(mime)
	tok := make([]byte, 12)
	if _, err := rand.Read(tok); err != nil {
		return protocol.ImageAttachment{}, err
	}
	id := hex.EncodeToString(tok)
	dir, err := s.sessionImagesDir(sessionID)
	if err != nil {
		return protocol.ImageAttachment{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, id+ext), raw, 0o644); err != nil {
		return protocol.ImageAttachment{}, err
	}
	clean := normalizeImageName(name, mime)
	return protocol.ImageAttachment{ID: id, Name: clean, MimeType: mime, Size: int64(len(raw))}, nil
}

func (s *Store) loadImage(sessionID, id string) (protocol.ImageAttachment, []byte, error) {
	if err := validID(sessionID); err != nil {
		return protocol.ImageAttachment{}, nil, err
	}
	if err := validID(id); err != nil {
		return protocol.ImageAttachment{}, nil, err
	}
	dir, err := s.sessionImagesDir(sessionID)
	if err != nil {
		return protocol.ImageAttachment{}, nil, err
	}
	matches, _ := filepath.Glob(filepath.Join(dir, id+".*"))
	for _, path := range matches {
		ext := filepath.Ext(path)
		mime := ""
		for _, m := range []string{"image/png", "image/jpeg", "image/gif", "image/webp"} {
			if e, _ := imageExtension(m); e == ext {
				mime = m
				break
			}
		}
		if mime == "" {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return protocol.ImageAttachment{}, nil, err
		}
		return protocol.ImageAttachment{ID: id, Name: "image" + ext, MimeType: mime, Size: int64(len(raw))}, raw, nil
	}
	return protocol.ImageAttachment{}, nil, os.ErrNotExist
}

func (s *Server) uploadImage(w http.ResponseWriter, r *http.Request) {
	var req protocol.ImageUploadRequest
	if err := s.decode(r, &req); err != nil {
		s.err(w, http.StatusBadRequest, "invalid image upload")
		return
	}
	att, err := s.mgr.UploadImage(r.PathValue("id"), req.Name, req.MimeType, req.Data)
	if err != nil {
		s.err(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, att)
}

func (s *Server) getImage(w http.ResponseWriter, r *http.Request) {
	att, raw, err := s.mgr.LoadImage(r.PathValue("id"), r.PathValue("imageID"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", att.MimeType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, att.Name, time.Time{}, bytes.NewReader(raw))
}

func (s *Store) imagePayload(sessionID string, att protocol.ImageAttachment) (protocol.ImageAttachment, error) {
	meta, raw, err := s.loadImage(sessionID, att.ID)
	if err != nil {
		return protocol.ImageAttachment{}, err
	}
	if att.Name != "" {
		meta.Name = att.Name
	}
	meta.Data = base64.StdEncoding.EncodeToString(raw)
	return meta, nil
}
