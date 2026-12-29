package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"amate/internal/client"
	"amate/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type transferOwner struct {
	backend    TransferBackend
	sessionID  string
	transferID string
}

// SetOnPickUploadFile registers the host-side local file picker.
func (a *App) SetOnPickUploadFile(fn func() (string, error)) { a.onPickUploadFile = fn }

// SetOnPickDownloadDest registers the host-side local save destination picker.
func (a *App) SetOnPickDownloadDest(fn func(string) (string, error)) { a.onPickDownloadDest = fn }

func (a *App) transferBackend() TransferBackend {
	b, _ := a.backend.(TransferBackend)
	return b
}

func (a *App) refreshTransfers(tv *ThreadView) {
	if tv == nil || a.backend == nil {
		return
	}
	b, ok := a.backend.(TransferBackend)
	if !ok {
		return
	}
	id := tv.Thread.Info.ID
	gen := a.connGen
	ctx := a.workCtxOrBG()
	var all []protocol.FileTransferInfo
	var err error
	a.guarded(gen, func() { all, err = b.ListFileTransfers(ctx, id) }, func() bool {
		return a.views[id] == tv
	}, func() {
		if err != nil && ctx.Err() == nil {
			tv.Files.TransferErr.Set(err.Error())
			return
		}
		tv.Files.TransferErr.Set("")
		tv.Files.Transfers.Set(all)
	})
}

func (a *App) startUploadTransfer(tv *ThreadView) {
	b := a.transferBackend()
	if b == nil || a.onPickUploadFile == nil || tv == nil {
		return
	}
	local, err := a.onPickUploadFile()
	if err != nil {
		tv.Files.TransferErr.Set(err.Error())
		return
	}
	if strings.TrimSpace(local) == "" {
		return
	}
	st, err := os.Stat(local)
	if err != nil || !st.Mode().IsRegular() {
		if err == nil {
			err = fmt.Errorf("selected upload is not a regular file")
		}
		tv.Files.TransferErr.Set(err.Error())
		return
	}
	if st.Size() > 512<<20 {
		tv.Files.TransferErr.Set("file exceeds the 512 MiB transfer limit")
		return
	}
	id := tv.Thread.Info.ID
	remote := filepath.Base(local)
	if cur := tv.Files.Path.Peek(); cur != "" {
		remote = strings.TrimSuffix(cur, "/") + "/" + remote
	}
	ctx, cancel := context.WithCancel(a.workCtxOrBG())
	key := id + ":" + local
	a.transferCancels[key] = cancel
	gen := a.connGen
	a.run(func() {
		info, createErr := b.CreateFileTransfer(ctx, id, protocol.FileTransferInitRequest{
			Direction: protocol.TransferUpload, Path: remote, Size: st.Size(),
		})
		if createErr != nil {
			a.post(func() {
				if a.live(gen) && a.views[id] == tv {
					tv.Files.TransferErr.Set(createErr.Error())
				}
			})
			cancel()
			return
		}
		a.post(func() {
			if a.live(gen) && a.views[id] == tv {
				a.transferLocal[info.ID] = local
				tv.Files.Transfers.Set(appendTransfer(tv.Files.Transfers.Peek(), info))
			}
		})
		a.post(func() {
			if a.live(gen) && a.views[id] == tv {
				delete(a.transferCancels, key)
				a.transferCancels[info.ID] = cancel
				a.transferOwners[info.ID] = transferOwner{backend: b, sessionID: id, transferID: info.ID}
				a.transferLocal[info.ID] = local
			}
		})
		if err := uploadTransferFile(ctx, b, id, info, local, func(updated protocol.FileTransferInfo) {
			a.post(func() {
				if a.live(gen) && a.views[id] == tv {
					tv.Files.Transfers.Set(appendTransfer(tv.Files.Transfers.Peek(), updated))
				}
			})
		}); err != nil && ctx.Err() == nil {
			a.post(func() {
				if a.live(gen) && a.views[id] == tv {
					tv.Files.TransferErr.Set(err.Error())
				}
			})
		}
		cancel()
		a.post(func() {
			delete(a.transferCancels, key)
			delete(a.transferCancels, info.ID)
		})
	})
}

func uploadTransferFile(ctx context.Context, b TransferBackend, sessionID string, info protocol.FileTransferInfo, local string, progress func(protocol.FileTransferInfo)) error {
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // best-effort release
	if _, err := f.Seek(info.Offset, io.SeekStart); err != nil {
		return err
	}
	offset := info.Offset
	buf := make([]byte, 1<<20)
	for offset < info.Size {
		if err := ctx.Err(); err != nil {
			return err
		}
		want := min(int64(len(buf)), info.Size-offset)
		n, err := io.ReadFull(f, buf[:want])
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		if n == 0 {
			return io.ErrUnexpectedEOF
		}
		updated, uerr := b.UploadTransferChunk(ctx, sessionID, info.ID, offset, buf[:n])
		if uerr != nil {
			if client.IsFileConflict(uerr) {
				fresh, gerr := b.GetFileTransfer(ctx, sessionID, info.ID)
				if gerr != nil {
					return uerr
				}
				updated = fresh
			} else {
				return uerr
			}
		}
		if updated.Offset < offset || updated.Offset > offset+int64(n) {
			return fmt.Errorf("daemon returned invalid upload offset %d", updated.Offset)
		}
		if updated.Offset == offset {
			return errors.New("upload made no progress")
		}
		offset = updated.Offset
		if progress != nil {
			progress(updated)
		}
	}
	final, err := b.CommitFileTransfer(ctx, sessionID, info.ID, false)
	if err != nil {
		if client.IsFileConflict(err) && progress != nil {
			if fresh, getErr := b.GetFileTransfer(ctx, sessionID, info.ID); getErr == nil {
				progress(fresh)
			}
		}
		return err
	}
	if progress != nil {
		progress(final)
	}
	return nil
}

func (a *App) startDownloadTransfer(tv *ThreadView, remote string) {
	b := a.transferBackend()
	if b == nil || tv == nil {
		return
	}
	if a.onPickDownloadDest == nil {
		tv.Files.TransferErr.Set("download destination picker is unavailable")
		return
	}
	local, err := a.onPickDownloadDest(filepath.Base(remote))
	if err != nil || strings.TrimSpace(local) == "" {
		if err != nil {
			tv.Files.TransferErr.Set(err.Error())
		}
		return
	}
	id := tv.Thread.Info.ID
	ctx, cancel := context.WithCancel(a.workCtxOrBG())
	key := id + ":" + local
	a.transferCancels[key] = cancel
	gen := a.connGen
	a.run(func() {
		info, createErr := b.CreateFileTransfer(ctx, id, protocol.FileTransferInitRequest{
			Direction: protocol.TransferDownload, Path: remote,
		})
		if createErr == nil {
			a.post(func() {
				if a.live(gen) && a.views[id] == tv {
					delete(a.transferCancels, key)
					a.transferCancels[info.ID] = cancel
					a.transferOwners[info.ID] = transferOwner{backend: b, sessionID: id, transferID: info.ID}
					a.transferDest[info.ID] = local
					tv.Files.Transfers.Set(appendTransfer(tv.Files.Transfers.Peek(), info))
				}
			})
			createErr = downloadTransferFile(ctx, b, id, info, local, 0, func(updated protocol.FileTransferInfo) {
				a.post(func() {
					if a.live(gen) && a.views[id] == tv {
						tv.Files.Transfers.Set(appendTransfer(tv.Files.Transfers.Peek(), updated))
					}
				})
			})
		}
		if createErr != nil && ctx.Err() == nil {
			a.post(func() {
				if a.live(gen) && a.views[id] == tv {
					tv.Files.TransferErr.Set(createErr.Error())
				}
			})
		}
		cancel()
		a.post(func() {
			delete(a.transferCancels, key)
			if info.ID != "" {
				delete(a.transferCancels, info.ID)
			}
		})
	})
}

func downloadTransferFile(ctx context.Context, b TransferBackend, sessionID string, info protocol.FileTransferInfo, local string, offset int64, progress func(protocol.FileTransferInfo)) error {
	flags := os.O_CREATE | os.O_WRONLY
	if offset == 0 {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_APPEND
	}
	f, err := os.OpenFile(local, flags, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // best-effort release
	n, err := b.DownloadTransfer(ctx, sessionID, info.ID, offset, f)
	updated := info
	updated.Offset = offset + n
	if updated.Offset >= info.Size {
		updated.State = protocol.TransferCompleted
	} else {
		updated.State = protocol.TransferActive
	}
	updated.UpdatedAt = time.Now().UTC()
	if progress != nil {
		progress(updated)
	}
	if err != nil {
		return err
	}
	if updated.State != protocol.TransferCompleted {
		return fmt.Errorf("download interrupted at byte %d", updated.Offset)
	}
	return nil
}

func appendTransfer(in []protocol.FileTransferInfo, item protocol.FileTransferInfo) []protocol.FileTransferInfo {
	out := append([]protocol.FileTransferInfo(nil), in...)
	for i := range out {
		if out[i].ID == item.ID {
			out[i] = item
			return out
		}
	}
	return append(out, item)
}

func transferProgress(info protocol.FileTransferInfo) string {
	if info.Size <= 0 {
		return humanBytes(info.Offset)
	}
	pct := int(float64(info.Offset) * 100 / float64(info.Size))
	return fmt.Sprintf("%s / %s · %d%%", humanBytes(info.Offset), humanBytes(info.Size), pct)
}

func (a *App) cancelTransfer(tv *ThreadView, info protocol.FileTransferInfo) {
	if tv == nil {
		return
	}
	if cancel := a.transferCancels[info.ID]; cancel != nil {
		cancel()
		delete(a.transferCancels, info.ID)
	}
	b := a.transferBackend()
	if b == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	a.run(func() {
		updated, err := b.CancelFileTransfer(ctx, info.SessionID, info.ID)
		cancel()
		a.post(func() {
			if a.views[info.SessionID] != tv {
				return
			}
			if err != nil {
				tv.Files.TransferErr.Set(err.Error())
				return
			}
			delete(a.transferOwners, info.ID)
			tv.Files.Transfers.Set(appendTransfer(tv.Files.Transfers.Peek(), updated))
		})
	})
}

func retryTransferFile(ctx context.Context, b TransferBackend, info protocol.FileTransferInfo, local, dest string, progress func(protocol.FileTransferInfo)) error {
	fresh, err := b.GetFileTransfer(ctx, info.SessionID, info.ID)
	if err != nil {
		return err
	}
	switch fresh.Direction {
	case protocol.TransferUpload:
		if local == "" {
			return errors.New("local upload source is unavailable")
		}
		return uploadTransferFile(ctx, b, info.SessionID, fresh, local, progress)
	case protocol.TransferDownload:
		if dest == "" {
			return errors.New("local download destination is unavailable")
		}
		offset := fresh.Offset
		if st, statErr := os.Stat(dest); statErr == nil && st.Size() > offset {
			offset = min(st.Size(), fresh.Size)
		}
		return downloadTransferFile(ctx, b, info.SessionID, fresh, dest, offset, progress)
	default:
		return fmt.Errorf("unsupported transfer direction %q", fresh.Direction)
	}
}

func (a *App) retryTransfer(tv *ThreadView, info protocol.FileTransferInfo) {
	b := a.transferBackend()
	if b == nil || tv == nil {
		return
	}
	local := a.transferLocal[info.ID]
	dest := a.transferDest[info.ID]
	gen := a.connGen
	if prev := a.transferCancels[info.ID]; prev != nil {
		prev()
	}
	ctx, cancel := context.WithCancel(a.workCtxOrBG())
	a.transferCancels[info.ID] = cancel
	a.transferOwners[info.ID] = transferOwner{backend: b, sessionID: info.SessionID, transferID: info.ID}
	progress := func(updated protocol.FileTransferInfo) {
		a.post(func() {
			if a.live(gen) && a.views[info.SessionID] == tv {
				tv.Files.Transfers.Set(appendTransfer(tv.Files.Transfers.Peek(), updated))
			}
		})
	}
	a.run(func() {
		err := retryTransferFile(ctx, b, info, local, dest, progress)
		a.post(func() {
			canceled := ctx.Err() != nil
			cancel()
			if !canceled {
				delete(a.transferCancels, info.ID)
			}
			if err == nil {
				delete(a.transferOwners, info.ID)
			}
			if !a.live(gen) || a.views[info.SessionID] != tv {
				return
			}
			if err != nil && !canceled {
				tv.Files.TransferErr.Set(err.Error())
				return
			}
			a.refreshTransfers(tv)
		})
	})
}

func (a *App) cancelTransfersAndForwards() {
	for key, cancel := range a.transferCancels {
		cancel()
		delete(a.transferCancels, key)
	}
	owners := make([]transferOwner, 0, len(a.transferOwners))
	for id, owner := range a.transferOwners {
		owners = append(owners, owner)
		delete(a.transferOwners, id)
	}
	for _, owner := range owners {
		go func(owner transferOwner) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = owner.backend.CancelFileTransfer(ctx, owner.sessionID, owner.transferID)
		}(owner)
	}
	for id, f := range a.forwardControls {
		f.Cancel()
		delete(a.forwardControls, id)
	}
	a.forwards.Set([]protocol.LoopbackStatus(nil))
}

func (a *App) startPortForward() {
	b, ok := a.backend.(LoopbackBackend)
	if !ok {
		a.forwardErr.Set("port forwarding is unavailable")
		return
	}
	remote, err := strconv.Atoi(strings.TrimSpace(a.forwardTargetIn.Peek()))
	if err != nil || remote < 1 || remote > 65535 {
		a.forwardErr.Set("target port must be between 1 and 65535")
		return
	}
	localText := strings.TrimSpace(a.forwardLocalIn.Peek())
	local := 0
	if localText != "" {
		local, err = strconv.Atoi(localText)
		if err != nil {
			a.forwardErr.Set("local port must be between 0 and 65535")
			return
		}
	}
	if local < 0 || local > 65535 {
		a.forwardErr.Set("local port must be between 0 and 65535")
		return
	}
	ctx, cancel := context.WithCancel(a.workCtxOrBG())
	gen := a.connGen
	control, err := b.StartLoopback(ctx, remote, client.LoopbackOptions{
		LocalPort: local,
		OnStatus: func(st protocol.LoopbackStatus) {
			a.post(func() {
				if a.live(gen) {
					a.forwardStatus(st)
				}
			})
		},
	})
	if err != nil {
		cancel()
		a.forwardErr.Set(err.Error())
		return
	}
	a.forwardControls[control.Status().ID] = control
	a.forwardStatus(control.Status())
	a.forwardErr.Set("")
	a.forwardTargetIn.Set("")
	if local == 0 {
		a.forwardLocalIn.Set("")
	}
	go func() {
		control.Wait()
		cancel()
	}()
}

func (a *App) forwardStatus(st protocol.LoopbackStatus) {
	cur := append([]protocol.LoopbackStatus(nil), a.forwards.Peek()...)
	for i := range cur {
		if cur[i].ID == st.ID {
			cur[i] = st
			a.forwards.Set(cur)
			return
		}
	}
	a.forwards.Set(append(cur, st))
}

func (a *App) stopPortForward(id string) {
	if f := a.forwardControls[id]; f != nil {
		f.Cancel()
	}
}

func (a *App) removePortForward(id string) {
	if f := a.forwardControls[id]; f != nil {
		f.Cancel()
		delete(a.forwardControls, id)
	}
	cur := a.forwards.Peek()
	out := make([]protocol.LoopbackStatus, 0, len(cur))
	for _, st := range cur {
		if st.ID != id {
			out = append(out, st)
		}
	}
	a.forwards.Set(out)
}

func loopbackStateBadge(state string) s.Attr {
	switch state {
	case "active", "running":
		return softBadge(successColor)
	case "starting":
		return softBadge(warningColor)
	case "failed", "error":
		return softBadge(dangerColor)
	default:
		return neutralBadge()
	}
}

func loopbackStateLabel(state string) string {
	switch state {
	case "active", "running":
		return T("Forwarding")
	case "starting":
		return T("Starting")
	case "failed", "error":
		return T("Failed")
	default:
		return T("Stopped")
	}
}

func transferStateBadge(state protocol.TransferState) s.Attr {
	switch state {
	case protocol.TransferActive:
		return softBadge(s.Palette.Accent)
	case protocol.TransferConflict:
		return softBadge(warningColor)
	case protocol.TransferCompleted:
		return softBadge(successColor)
	case protocol.TransferFailed:
		return softBadge(dangerColor)
	default:
		return neutralBadge()
	}
}

func transferStateLabel(state protocol.TransferState) string {
	switch state {
	case protocol.TransferActive:
		return T("In progress")
	case protocol.TransferConflict:
		return T("Needs confirmation")
	case protocol.TransferCompleted:
		return T("Completed")
	case protocol.TransferFailed:
		return T("Failed")
	case protocol.TransferCancelled:
		return T("Canceled")
	default:
		return string(state)
	}
}

func transferFraction(item protocol.FileTransferInfo) float32 {
	if item.Size <= 0 {
		return 0
	}
	f := float32(item.Offset) / float32(item.Size)
	return max(0, min(1, f))
}

func (a *App) portForwardPanel() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(8, 0)).Children(func() {
		ui.Text(T("Loopback port forwards")).Style(s.FontWeight(s.Semibold), s.FontSize(13))
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.End)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(96), s.Gap(2)).Children(func() {
				fieldLabel("Remote port")
				remote := ui.TextInput(a.forwardTargetIn).Placeholder("7777")
				remote.Label(T("Remote port"))
				remote.Style(s.Width(s.Fill))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(96), s.Gap(2)).Children(func() {
				fieldLabel("Local port")
				local := ui.TextInput(a.forwardLocalIn).Placeholder(T("0 = automatic"))
				local.Label(T("Local port (0 = automatic)"))
				local.Style(s.Width(s.Fill))
			})
			primaryButton("Start forward").Style(s.MinHeight(32), s.Padding(6, 12)).OnClick(a.startPortForward)
		})
		ui.Show(func() bool { return a.forwardErr.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(5, 8),
				s.Radius(8), s.Background(dangerSoftColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(11), s.Height(11), s.TextColor(dangerColor))
				ui.Text(a.forwardErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
		ui.Dynamic(func() {
			for _, st := range a.forwards.Get() {
				item := st
				ui.Column().Style(s.Width(s.Fill), s.Gap(3), s.Padding(7, 9), s.Radius(9),
					s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(item.LocalAddr+" → 127.0.0.1:"+strconv.Itoa(item.TargetPort)).Style(s.Font("monospace"), s.FontSize(11), s.Grow(1), s.MinWidth(0), s.Wrap(true))
						ui.Text(loopbackStateLabel(item.State)).Style(loopbackStateBadge(item.State))
					})
					if item.LastError != "" {
						ui.Text(item.LastError).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Wrap(true))
					}
					if item.State == "stopped" {
						ghostPillButton("Remove forward").Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10), s.AlignSelf(s.Start))).
							OnClick(func() { a.removePortForward(item.ID) })
					} else {
						ghostPillButton("Stop forward").Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10), s.AlignSelf(s.Start))).
							OnClick(func() { a.stopPortForward(item.ID) })
					}
				})
			}
		})
	})
}

// transferControls is the standalone transfers section used by tests
// and panels that own the upload entry point themselves.
func (a *App) transferControls(tv *ThreadView) {
	a.transferSection(tv, true)
}

// transferList renders only existing transfer activity for the Files
// inspector; the upload action lives in the tree toolbar so an empty
// transfer section never takes vertical space above the file list.
func (a *App) transferList(tv *ThreadView) {
	a.transferSection(tv, false)
}

func (a *App) transferSection(tv *ThreadView, withUpload bool) {
	b := a.transferBackend()
	if b == nil {
		return
	}
	hasActivity := func() bool {
		return len(tv.Files.Transfers.Get()) > 0 || tv.Files.TransferErr.Get() != ""
	}
	ui.Show(hasActivity, func() {
		a.transferActivity(tv, b)
	})
	if withUpload && a.onPickUploadFile != nil {
		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ghostPillButton("Upload file").Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10))).
				OnClick(func() { a.startUploadTransfer(tv) })
		})
	}
}

func (a *App) transferActivity(tv *ThreadView, b TransferBackend) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(4, 0)).Children(func() {
		ui.Show(func() bool { return tv.Files.TransferErr.Get() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(5, 8),
				s.Radius(8), s.Background(dangerSoftColor)).Children(func() {
				ui.Icon(iconAlert).Style(s.Width(11), s.Height(11), s.TextColor(dangerColor))
				ui.Text(tv.Files.TransferErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0), s.Wrap(true))
			})
		})
		ui.Dynamic(func() {
			for _, tr := range tv.Files.Transfers.Get() {
				item := tr
				ui.Column().Style(s.Width(s.Fill), s.Gap(5), s.Padding(8, 10), s.Radius(10),
					s.Background(raisedColor), s.BorderWidth(1), s.BorderColor(borderColor)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(item.Path).Style(s.FontWeight(s.Semibold), s.FontSize(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						ui.Text(transferStateLabel(item.State)).Style(transferStateBadge(item.State))
					})
					if item.Size > 0 {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.ProgressBar(transferFraction(item)).Style(s.Grow(1), s.MinWidth(40), s.Height(5))
							ui.Text(transferProgress(item)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						})
					}
					switch item.State {
					case protocol.TransferConflict:
						ui.Text(T("File changed; confirm replacement to finish upload.")).Style(smallMuted)
						ui.Row().Style(s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
							primaryButton("Replace").Style(s.MinHeight(32), s.Padding(5, 12)).OnClick(func() {
								gen := a.connGen
								id := item.SessionID
								ctx := a.workCtxOrBG()
								a.run(func() {
									updated, err := b.CommitFileTransfer(ctx, id, item.ID, true)
									a.post(func() {
										if a.live(gen) && a.views[id] == tv {
											if err != nil {
												tv.Files.TransferErr.Set(err.Error())
											} else {
												delete(a.transferOwners, item.ID)
												tv.Files.Transfers.Set(appendTransfer(tv.Files.Transfers.Peek(), updated))
											}
										}
									})
								})
							})
							ghostPillButton("Cancel transfer").Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10))).
								OnClick(func() { a.cancelTransfer(tv, item) })
						})
					case protocol.TransferActive, protocol.TransferFailed:
						ui.Row().Style(s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
							if item.Offset < item.Size {
								ghostPillButton("Retry / resume").Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10))).
									OnClick(func() { a.retryTransfer(tv, item) })
							}
							ghostPillButton("Cancel transfer").Style(s.Of(ghostPillStyle, s.MinHeight(32), s.Padding(4, 10))).
								OnClick(func() { a.cancelTransfer(tv, item) })
						})
					}
				})
			}
		})
	})
}
