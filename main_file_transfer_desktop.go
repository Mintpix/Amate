//go:build !android && !ios

package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	amateui "amate/internal/ui"
)

func configureFileTransferPickers(a *amateui.App) {
	a.SetOnPickUploadFile(func() (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "Upload file", Multiple: false})
		if err != nil {
			return "", err
		}
		if len(paths) == 0 {
			return "", nil
		}
		info, err := os.Stat(paths[0])
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("selected path is not a regular file")
		}
		if info.Size() > 512<<20 {
			return "", errors.New("file exceeds the 512 MiB transfer limit")
		}
		return paths[0], nil
	})
	a.SetOnPickDownloadDest(func(name string) (string, error) {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title: "Download file", DefaultPath: filepath.Base(name),
		})
		return path, err
	})
}
