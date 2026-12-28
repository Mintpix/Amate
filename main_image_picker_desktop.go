//go:build !android && !ios

package main

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	amateui "amate/internal/ui"
)

func configureImagePicker(a *amateui.App) {
	a.SetOnPickImages(func() ([]amateui.PickedImage, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title: "Attach images",
			Filters: []mygo.FileFilter{{
				Name: "Images", Extensions: []string{"png", "jpg", "jpeg", "gif", "webp"},
			}},
			Multiple: true,
		})
		if err != nil {
			return nil, err
		}
		out := make([]amateui.PickedImage, 0, len(paths))
		for _, path := range paths {
			info, err := os.Stat(path)
			if err != nil {
				return nil, err
			}
			if info.Size() > 8<<20 {
				return nil, errors.New(filepath.Base(path) + " exceeds the 8 MiB image limit")
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			mime := amateui.ImageMimeFromName(path)
			if mime == "" {
				return nil, errors.New(filepath.Base(path) + " is not PNG, JPEG, GIF or WebP")
			}
			out = append(out, amateui.PickedImage{
				Name: filepath.Base(path), MimeType: mime,
				Data: base64.StdEncoding.EncodeToString(raw),
			})
		}
		return out, nil
	})
}
