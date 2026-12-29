package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"path/filepath"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	imageMaxConcurrentFetches = 4
	maxPickedImageBytes       = 8 << 20
	maxPickedImageDimension   = 8192
	maxPickedImagePixels      = 32 << 20
)

// PickedImage is one image chosen by the host file picker.
type PickedImage struct {
	Name     string
	MimeType string
	Data     string // base64
}

type imagePreviewState struct {
	Open   bool
	Name   string
	Bitmap *ui.Bitmap
}

// SetOnPickImages registers the host image picker (desktop dialog).
func (a *App) SetOnPickImages(fn func() ([]PickedImage, error)) { a.onPickImages = fn }

func (a *App) pickImages() {
	if a.onPickImages == nil {
		return
	}
	images, err := a.onPickImages()
	if err != nil {
		a.showActionError(T("Could not attach image")+": "+err.Error(), "image-pick", a.pickImages)
		return
	}
	if len(images) == 0 {
		return
	}
	for _, im := range images {
		if err := a.StagePickedImage(im); err != nil {
			a.showActionError(T("Could not attach image")+": "+err.Error(), "image-pick", a.pickImages)
			return
		}
	}
}

// NormalizePickedImage validates a picked or clipboard image and returns
// a canonical attachment: the detected MIME type is authoritative, the
// base filename extension matches the detected format, and corrupt or
// oversized payloads are rejected before upload.
func NormalizePickedImage(im PickedImage) (PickedImage, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(im.Data))
	if err != nil {
		return PickedImage{}, errors.New("image data is not valid base64")
	}
	if len(raw) == 0 {
		return PickedImage{}, errors.New("image is empty")
	}
	if len(raw) > maxPickedImageBytes {
		return PickedImage{}, fmt.Errorf("image exceeds %d MiB limit", maxPickedImageBytes>>20)
	}
	mime := detectPickedMime(raw)
	if mime == "" {
		return PickedImage{}, errors.New("unsupported image format (use PNG, JPEG, GIF or WebP)")
	}
	if im.MimeType != "" && im.MimeType != mime {
		return PickedImage{}, fmt.Errorf("image content is %s, not %s", mime, im.MimeType)
	}
	if err := validatePickedImage(mime, raw); err != nil {
		return PickedImage{}, err
	}
	ext, _ := pickedImageExtension(mime)
	base := strings.TrimSpace(strings.TrimSuffix(filepath.Base(strings.ReplaceAll(im.Name, "\\", "/")), filepath.Ext(im.Name)))
	if base == "" || base == "." || base == "/" {
		base = "image"
	}
	return PickedImage{
		Name: base + ext, MimeType: mime,
		Data: base64.StdEncoding.EncodeToString(raw),
	}, nil
}

func pickedImageExtension(mime string) (string, bool) {
	switch mime {
	case "image/png":
		return ".png", true
	case "image/jpeg":
		return ".jpg", true
	case "image/gif":
		return ".gif", true
	case "image/webp":
		return ".webp", true
	}
	return "", false
}

func detectPickedMime(data []byte) string {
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

func validatePickedImage(mime string, raw []byte) error {
	if mime == "image/webp" {
		return nil
	}
	if mime == "image/png" {
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return errors.New("invalid PNG image")
		}
		if err := validatePickedDims(cfg.Width, cfg.Height); err != nil {
			return err
		}
		if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
			return errors.New("invalid PNG image")
		}
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("invalid %s image", strings.TrimPrefix(mime, "image/"))
	}
	return validatePickedDims(cfg.Width, cfg.Height)
}

func validatePickedDims(w, h int) error {
	if w <= 0 || h <= 0 {
		return errors.New("image has invalid dimensions")
	}
	if w > maxPickedImageDimension || h > maxPickedImageDimension {
		return fmt.Errorf("image dimensions %dx%d exceed the %dpx limit", w, h, maxPickedImageDimension)
	}
	if int64(w)*int64(h) > maxPickedImagePixels {
		return fmt.Errorf("image dimensions %dx%d exceed the %d pixel limit", w, h, maxPickedImagePixels)
	}
	return nil
}

// StagePickedImage validates and appends one image to the pending
// composer attachments. Hosts may call it for clipboard images too.
func (a *App) StagePickedImage(im PickedImage) error {
	norm, err := NormalizePickedImage(im)
	if err != nil {
		return err
	}
	rawLen := base64.StdEncoding.DecodedLen(len(norm.Data))
	cur := append([]protocol.ImageAttachment(nil), a.pendingImages.Peek()...)
	cur = append(cur, protocol.ImageAttachment{
		Name: norm.Name, MimeType: norm.MimeType, Data: norm.Data,
		Size: int64(rawLen),
	})
	a.pendingImages.Set(cur)
	return nil
}

func (a *App) removePendingImage(idx int) {
	cur := a.pendingImages.Peek()
	if idx < 0 || idx >= len(cur) {
		return
	}
	next := append([]protocol.ImageAttachment(nil), cur[:idx]...)
	next = append(next, cur[idx+1:]...)
	a.pendingImages.Set(next)
}

func imageKey(sessionID string, im protocol.ImageAttachment) string {
	return sessionID + ":" + im.ID
}

// ensureImage starts an async fetch for a chat thumbnail/preview with
// a per-connection concurrency cap and bounded decoded-bitmap cache.
func (a *App) ensureImage(sessionID string, im protocol.ImageAttachment) {
	key := imageKey(sessionID, im)
	if im.ID == "" || a.backend == nil || a.ctx == nil || a.imageCache.get(key) != nil {
		return
	}
	if a.imageLoading[key] || a.imageErr[key] {
		return
	}
	a.imageSeq++
	token := a.imageSeq
	ctx, cancel := context.WithCancel(a.workCtxOrBG())
	a.imageLoading[key] = true
	a.imageToken[key] = token
	a.imageInflight[key] = cancel
	sem := a.imageSem
	if sem == nil {
		sem = make(chan struct{}, imageMaxConcurrentFetches)
		a.imageSem = sem
	}
	gen := a.connGen
	b := a.backend
	a.imageWG.Add(1)
	go func() {
		defer a.imageWG.Done()
		defer cancel()
		select {
		case <-ctx.Done():
			return
		case sem <- struct{}{}:
		}
		defer func() { <-sem }()
		raw, _, err := b.GetImage(ctx, sessionID, im.ID)
		if err == nil && ctx.Err() != nil {
			return
		}
		var bm *ui.Bitmap
		if err == nil {
			bm, err = ui.DecodeBitmap(raw)
		}
		if err != nil && ctx.Err() != nil {
			return
		}
		cost := imageCacheCost(raw)
		a.post(func() { a.finishImageFetch(key, token, gen, bm, err, cost) })
	}()
}

func (a *App) finishImageFetch(key string, token, gen int, bm *ui.Bitmap, err error, cost int64) {
	if a.imageToken[key] != token {
		return
	}
	delete(a.imageLoading, key)
	delete(a.imageToken, key)
	delete(a.imageInflight, key)
	if !a.live(gen) {
		return
	}
	if err == nil && a.imageCache.put(key, bm, cost) {
		delete(a.imageErr, key)
	} else {
		a.imageErr[key] = true
	}
	a.imageRev.Set(a.imageRev.Peek() + 1)
}

func (a *App) retryImage(sessionID string, im protocol.ImageAttachment) {
	key := imageKey(sessionID, im)
	delete(a.imageErr, key)
	a.imageRev.Set(a.imageRev.Peek() + 1)
	a.ensureImage(sessionID, im)
}

func (a *App) cancelImageFetches() {
	for _, cancel := range a.imageInflight {
		cancel()
	}
	a.imageSeq++
	a.imageInflight = map[string]context.CancelFunc{}
	a.imageLoading = map[string]bool{}
	a.imageToken = map[string]int{}
}

func (a *App) resetImageState() {
	a.cancelImageFetches()
	if a.imageCache == nil {
		a.imageCache = newImageCache(imageCacheDefaultEntries, imageCacheDefaultBytes)
	} else {
		a.imageCache.clear()
	}
	a.imageLoading = map[string]bool{}
	a.imageErr = map[string]bool{}
	a.imageToken = map[string]int{}
	a.imageSem = make(chan struct{}, imageMaxConcurrentFetches)
}

func (a *App) openImagePreview(sessionID string, im protocol.ImageAttachment) {
	a.dismissTransientOverlays()
	key := imageKey(sessionID, im)
	bm := a.imageCache.get(key)
	if bm == nil {
		return
	}
	name := im.Name
	if name == "" {
		name = "image"
	}
	a.imagePreview.Set(imagePreviewState{Open: true, Name: name, Bitmap: bm})
	a.imagePreviewOpen.Set(true)
}

func (a *App) closeImagePreview() {
	a.imagePreview.Set(imagePreviewState{})
	a.imagePreviewOpen.Set(false)
}

func (a *App) imagePreviewDialog() {
	ui.Dialog(a.imagePreviewOpen, func(panel ui.Element) {
		panel.Label(T("Image preview")).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Background(popoverColor), dialogWidthAttrs(640), s.Shadow(shadowFloating))
		}))
		dialogHeader(T("Image preview"), T("Close image preview"), a.closeImagePreview)
		ui.DynamicOn(a.imagePreview.Get, func(st imagePreviewState) {
			if st.Bitmap == nil {
				return
			}
			ui.Text(st.Name).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			ui.Image(st.Bitmap).Style(s.MaxWidth(s.Fill), s.MaxHeight(520), s.Radius(10))
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			primaryButton(T("Close")).Style(s.MinHeight(32)).OnClick(a.closeImagePreview)
		})
	})
}

// imageThumb renders an attachment thumbnail or a loading placeholder.
func (a *App) imageThumb(sessionID string, im protocol.ImageAttachment, maxW, maxH float32) {
	a.ensureImage(sessionID, im)
	key := imageKey(sessionID, im)
	ui.DynamicOn(a.imageRev.Get, func(_ int) {
		bm := a.imageCache.get(key)
		if bm == nil {
			label := T("Loading image…")
			if a.imageErr[key] {
				label = T("Image unavailable")
			}
			ui.Row().Style(s.Width(maxW), s.Height(maxH), s.Radius(10),
				s.Background(selectedColor), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				if a.imageErr[key] {
					ghostPillButton("Retry image").Style(s.MinHeight(28)).
						OnClick(func() { a.retryImage(sessionID, im) })
				}
			})
			return
		}
		ui.ButtonBase().Style(s.Radius(10), s.Padding(0), s.Background(selectedColor)).Label(T("Preview image")).
			OnClick(func() { a.openImagePreview(sessionID, im) }).Children(func() {
			ui.Image(bm).Style(s.Width(maxW), s.Height(maxH), s.Radius(10))
		})
	})
}

func (a *App) pendingImagesBar() {
	ui.Dynamic(func() {
		imgs := a.pendingImages.Get()
		if len(imgs) == 0 {
			return
		}
		ui.Row().Style(s.MaxWidth(820), s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
			for i, im := range imgs {
				idx := i
				ui.Row().Style(s.Padding(5, 8), s.Gap(6), s.Align(s.Center), s.Radius(10),
					s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
					ui.Text(im.Name).Style(s.FontSize(11), s.MaxWidth(180), s.SingleLine(true), s.Ellipsis("…"))
					ghostPillButtonNamed("Remove image", T("Remove")).OnClick(func() { a.removePendingImage(idx) })
				})
			}
		})
	})
}

func (a *App) attachImageButton() {
	ui.Show(func() bool {
		if a.onPickImages == nil {
			return false
		}
		th := a.activeThread()
		return th != nil && th.Info.Agent == protocol.AgentPi
	}, func() {
		ui.ButtonBase().Label(T("Attach image")).Style(s.Of(s.Width(32), s.Height(32), s.Radius(16),
			s.Align(s.Center), s.Justify(s.Center), s.Background(selectedColor))).
			Tooltip(T("Attach image")).OnClick(a.pickImages).Children(func() {
			ui.Text("+").Style(s.FontSize(18), s.FontWeight(s.Semibold))
		})
	})
}

// ImageMimeFromName maps an image filename extension to its MIME type.
func ImageMimeFromName(name string) string { return imageMimeFromName(name) }

func imageMimeFromName(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return ""
}
