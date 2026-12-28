//go:build !android && !ios

package daemon

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"amate/internal/protocol"
)

// ErrFileConflict reports that a save's BaseVersion no longer matches
// the file on disk (another process or agent changed it).
var ErrFileConflict = errors.New("file changed on disk")

const maxWriteBytes = 8 << 20

func contentVersion(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// WriteFile saves a text file inside root with optional create-only
// and optimistic-concurrency checks.
func WriteFile(root, rel string, req protocol.FileWriteRequest) (protocol.FileWriteResponse, error) {
	var res protocol.FileWriteResponse
	if len(req.Content) > maxWriteBytes {
		return res, fmt.Errorf("content exceeds %d bytes", maxWriteBytes)
	}
	if strings.ContainsRune(req.Content, 0) {
		return res, errors.New("content contains NUL bytes")
	}
	_, relPath, realRel, err := resolveSafePath(root, rel)
	if err != nil {
		return res, err
	}
	if relPath == "" || realRel == "." {
		return res, fmt.Errorf("%q is a directory", rel)
	}
	_, resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return res, err
	}
	osRoot, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return res, err
	}
	defer func() { _ = osRoot.Close() }()
	st, statErr := osRoot.Lstat(realRel)
	exists := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return res, statErr
	}
	if exists {
		if req.Create {
			return res, fmt.Errorf("file %q already exists", relPath)
		}
		if !st.Mode().IsRegular() {
			return res, fmt.Errorf("%q is not a regular file", relPath)
		}
		if !req.Force {
			f, _, oerr := openRegularInRoot(osRoot, realRel)
			if oerr != nil {
				return res, oerr
			}
			data, rerr := io.ReadAll(io.LimitReader(f, maxWriteBytes+1))
			_ = f.Close()
			if rerr != nil {
				return res, rerr
			}
			if int64(len(data)) > maxWriteBytes {
				return res, errors.New("existing file too large to conflict-check")
			}
			cur := contentVersion(data)
			if req.BaseVersion == "" {
				return res, fmt.Errorf("%w: reload before saving", ErrFileConflict)
			}
			if req.BaseVersion != cur {
				return res, fmt.Errorf("%w: reload before saving", ErrFileConflict)
			}
		}
	} else if req.BaseVersion != "" {
		return res, fmt.Errorf("%w: file was removed", ErrFileConflict)
	}
	dir := filepath.Dir(realRel)
	if dir != "." && dir != "" {
		if derr := osRoot.MkdirAll(dir, 0o755); derr != nil {
			return res, derr
		}
	}
	tmp := filepath.Join(dir, ".amate-save-"+filepath.Base(realRel)+"-"+randomSuffix())
	f, err := osRoot.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return res, err
	}
	data := []byte(req.Content)
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = osRoot.Remove(tmp)
		return res, werr
	}
	if cerr := f.Close(); cerr != nil {
		_ = osRoot.Remove(tmp)
		return res, cerr
	}
	if rerr := osRoot.Rename(tmp, realRel); rerr != nil {
		_ = osRoot.Remove(tmp)
		return res, rerr
	}
	res.Path = relPath
	res.Size = int64(len(data))
	res.Version = contentVersion(data)
	return res, nil
}

func randomSuffix() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "tmp"
	}
	return hex.EncodeToString(buf[:])
}

func requireWorkspaceRel(root, rel string) (relPath, realRel string, err error) {
	_, relPath, realRel, err = resolveSafePath(root, rel)
	if err != nil {
		return "", "", err
	}
	if relPath == "" || realRel == "." {
		return "", "", errors.New("workspace root cannot be modified")
	}
	return relPath, realRel, nil
}

// FileMkdir creates one directory inside root (parents must exist).
func FileMkdir(root, rel string) error {
	relPath, realRel, err := requireWorkspaceRel(root, rel)
	if err != nil {
		return err
	}
	_, resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return err
	}
	osRoot, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return err
	}
	defer func() { _ = osRoot.Close() }()
	if _, err := osRoot.Lstat(filepath.Dir(realRel)); err != nil {
		return parentMissing(err, relPath)
	}
	if _, err := osRoot.Lstat(realRel); err == nil {
		return fmt.Errorf("%q already exists", relPath)
	}
	return osRoot.Mkdir(realRel, 0o755)
}

func parentMissing(err error, rel string) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("parent directory of %q does not exist", rel)
	}
	return err
}

// FileRename moves a file or directory inside root.
func FileRename(root, from, to string) error {
	fromPath, fromReal, err := requireWorkspaceRel(root, from)
	if err != nil {
		return err
	}
	toPath, toReal, err := requireWorkspaceRel(root, to)
	if err != nil {
		return err
	}
	_, resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return err
	}
	osRoot, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return err
	}
	defer func() { _ = osRoot.Close() }()
	if _, err := osRoot.Lstat(fromReal); err != nil {
		return err
	}
	if _, err := osRoot.Lstat(toReal); err == nil {
		return fmt.Errorf("%q already exists", toPath)
	}
	if _, err := osRoot.Lstat(filepath.Dir(toReal)); err != nil {
		return parentMissing(err, toPath)
	}
	if err := osRoot.Rename(fromReal, toReal); err != nil {
		return fmt.Errorf("rename %q to %q: %w", fromPath, toPath, err)
	}
	return nil
}

// FileDelete removes a file or directory tree inside root.
func FileDelete(root, rel string) error {
	relPath, realRel, err := requireWorkspaceRel(root, rel)
	if err != nil {
		return err
	}
	_, resolvedRoot, err := resolveRoot(root)
	if err != nil {
		return err
	}
	osRoot, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return err
	}
	defer func() { _ = osRoot.Close() }()
	st, err := osRoot.Lstat(realRel)
	if err != nil {
		return err
	}
	if st.IsDir() {
		if err := osRoot.RemoveAll(realRel); err != nil {
			return fmt.Errorf("delete %q: %w", relPath, err)
		}
		return nil
	}
	if err := osRoot.Remove(realRel); err != nil {
		return fmt.Errorf("delete %q: %w", relPath, err)
	}
	return nil
}
