package ui

import (
	"encoding/base64"
	"path/filepath"
	"strings"

	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
	cur := append([]protocol.ImageAttachment(nil), a.pendingImages.Peek()...)
	for _, im := range images {
		cur = append(cur, protocol.ImageAttachment{
			Name: im.Name, MimeType: im.MimeType, Data: im.Data,
			Size: int64(base64.StdEncoding.DecodedLen(len(im.Data))),
		})
	}
	a.pendingImages.Set(cur)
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

// ensureImage starts an async fetch for a chat thumbnail/preview.
func (a *App) ensureImage(sessionID string, im protocol.ImageAttachment) {
	if im.ID == "" || a.backend == nil || a.imageCache[imageKey(sessionID, im)] != nil || a.ctx == nil {
		return
	}
	key := imageKey(sessionID, im)
	if a.imageLoading[key] || a.imageErr[key] {
		return
	}
	a.imageLoading[key] = true
	gen := a.connGen
	b := a.backend
	ctx := a.workCtxOrBG()
	go func() {
		raw, _, err := b.GetImage(ctx, sessionID, im.ID)
		var bm *ui.Bitmap
		if err == nil {
			bm, err = ui.DecodeBitmap(raw)
		}
		a.ctx.Post(func() {
			if !a.live(gen) {
				return
			}
			delete(a.imageLoading, key)
			if err != nil {
				a.imageErr[key] = true
			} else {
				delete(a.imageErr, key)
				a.imageCache[key] = bm
			}
			a.imageRev.Set(a.imageRev.Peek() + 1)
		})
	}()
}

func (a *App) openImagePreview(sessionID string, im protocol.ImageAttachment) {
	a.dismissTransientOverlays()
	key := imageKey(sessionID, im)
	bm := a.imageCache[key]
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
		bm := a.imageCache[key]
		if bm == nil {
			label := T("Loading image…")
			if a.imageErr[key] {
				label = T("Image unavailable")
			}
			ui.Row().Style(s.Width(maxW), s.Height(maxH), s.Radius(10),
				s.Background(selectedColor), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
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
