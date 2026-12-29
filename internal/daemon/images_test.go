//go:build !android && !ios

package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amate/internal/protocol"
)

const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func TestImageHTTPUploadGetAndImageOnlyPrompt(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSession(protocol.SessionInfo{ID: "s-1", Agent: protocol.AgentPi, Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(st, ManagerOptions{DaemonURL: "http://127.0.0.1", Token: "tok"})
	srv := httptest.NewServer(NewServer(mgr, "tok").Handler())
	defer srv.Close()
	body, _ := json.Marshal(protocol.ImageUploadRequest{Name: "dot.png", MimeType: "image/png", Data: tinyPNG})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/sessions/s-1/images", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var att protocol.ImageAttachment
	if err := json.NewDecoder(resp.Body).Decode(&att); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || att.ID == "" {
		t.Fatalf("upload status=%d att=%+v", resp.StatusCode, att)
	}
	getReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/sessions/s-1/images/"+att.ID, nil)
	getReq.Header.Set("Authorization", "Bearer tok")
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(getResp.Body)
	_ = getResp.Body.Close()
	if getResp.StatusCode != http.StatusOK || len(raw) == 0 || getResp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("get status=%d len=%d type=%s", getResp.StatusCode, len(raw), getResp.Header.Get("Content-Type"))
	}
	promptBody, _ := json.Marshal(protocol.SendPromptRequest{Images: []protocol.ImageAttachment{{ID: att.ID}}})
	pReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/sessions/s-1/prompt", bytes.NewReader(promptBody))
	pReq.Header.Set("Authorization", "Bearer tok")
	pReq.Header.Set("Content-Type", "application/json")
	pResp, err := http.DefaultClient.Do(pReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = pResp.Body.Close()
	if pResp.StatusCode == http.StatusBadRequest {
		t.Fatal("image-only prompt rejected as message required")
	}
	mgr.mu.Lock()
	mgr.sessions["s-1"] = &managedSession{info: protocol.SessionInfo{ID: "s-1", Agent: protocol.AgentAgy}, runtime: &stubRuntime{}}
	mgr.mu.Unlock()
	if err := mgr.SendPromptImages(context.Background(), "s-1", "", false, []protocol.ImageAttachment{{ID: att.ID}}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("non-pi images err = %v", err)
	}
}

func TestPiPromptPayloadAndLiveImageMessageMetadata(t *testing.T) {
	rec, meta := piPromptPayload("", false, "req-1", []protocol.ImageAttachment{
		{ID: "im-1", Name: "dot.png", MimeType: "image/png", Data: tinyPNG},
	})
	blocks, ok := rec["images"].([]map[string]string)
	if !ok || len(blocks) != 1 || blocks[0]["type"] != "image" || blocks[0]["data"] != tinyPNG || blocks[0]["mimeType"] != "image/png" {
		t.Fatalf("images blocks = %#v", rec["images"])
	}
	if len(meta) != 1 || meta[0].Data != "" || meta[0].ID != "im-1" {
		t.Fatalf("metadata leaked data or missing id: %+v", meta)
	}
	events := make(chan protocol.Event, 32)
	ad := NewPiAdapter("sess-img", fakePiConfig(t), func(ev protocol.Event) { events <- ev })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ad.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ad.Close(context.Background()) }()
	if err := ad.(ImagePromptRuntime).SendPromptImages(ctx, "", false, []protocol.ImageAttachment{
		{ID: "im-1", Name: "dot.png", MimeType: "image/png", Data: tinyPNG},
	}); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case ev := <-events:
			if ev.Type == protocol.EventUserMessage {
				if len(ev.Images) != 1 || ev.Images[0].ID != "im-1" || ev.Images[0].Data != "" {
					t.Fatalf("user.message images = %+v", ev.Images)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for user.message image metadata")
		}
	}
}

func TestStoreImageValidationAndRoundTrip(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	att, err := st.saveImage("s-1", "shot.png", "image/png", tinyPNG)
	if err != nil {
		t.Fatalf("save valid image: %v", err)
	}
	if att.ID == "" || att.Size == 0 || att.MimeType != "image/png" {
		t.Fatalf("attachment = %+v", att)
	}
	meta, raw, err := st.loadImage("s-1", att.ID)
	if err != nil || len(raw) == 0 || meta.MimeType != "image/png" {
		t.Fatalf("load = %+v len=%d err=%v", meta, len(raw), err)
	}
	payload, err := st.imagePayload("s-1", att)
	if err != nil || payload.Data != tinyPNG {
		t.Fatalf("payload data mismatch err=%v", err)
	}
	if _, err := st.saveImage("s-1", "bad.png", "image/png", base64.StdEncoding.EncodeToString([]byte("not an image"))); err == nil {
		t.Fatal("invalid image accepted")
	}
	if _, err := st.saveImage("s-1", "bad.png", "image/jpeg", tinyPNG); err == nil {
		t.Fatal("mismatched mime accepted")
	}
	if _, err := st.saveImage("../escape", "a.png", "image/png", tinyPNG); err == nil {
		t.Fatal("traversal session id accepted")
	}
	if _, _, err := st.loadImage("s-1", "../x"); err == nil {
		t.Fatal("traversal image id accepted")
	}
}

func TestImageValidationPNGNormalizationAndCorruption(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	// Truncated PNG rejected despite valid magic.
	if _, err := validateImageBytes(raw[:len(raw)-8], "image/png"); err == nil {
		t.Fatal("truncated PNG accepted")
	}
	// Forged IHDR dimensions rejected before decode allocates pixels.
	huge := append([]byte(nil), raw...)
	binary.BigEndian.PutUint32(huge[16:20], 9000)
	binary.BigEndian.PutUint32(huge[20:24], 1)
	crc := crc32.ChecksumIEEE(huge[12:29])
	binary.BigEndian.PutUint32(huge[29:33], crc)
	if _, err := validateImageBytes(huge, "image/png"); err == nil {
		t.Fatal("oversized-dimension PNG accepted")
	}
	// Name normalization: path stripped and extension matches detected format.
	if got := normalizeImageName("../../dir/photo.jpg", "image/png"); got != "photo.png" {
		t.Fatalf("normalized name = %q", got)
	}
	if got := normalizeImageName("   ", "image/jpeg"); got != "image.jpg" {
		t.Fatalf("empty name = %q", got)
	}
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	att, err := st.saveImage("s-1", "../shot.jpg", "image/png", tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	if att.Name != "shot.png" || att.MimeType != "image/png" {
		t.Fatalf("stored normalized attachment = %+v", att)
	}
	// Existing round-trip keeps the original payload bytes.
	_, loaded, err := st.loadImage("s-1", att.ID)
	if err != nil || len(loaded) != len(raw) {
		t.Fatalf("loaded len=%d err=%v", len(loaded), err)
	}
}
