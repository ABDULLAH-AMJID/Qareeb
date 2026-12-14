package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	downloads := filepath.Join(root, "Downloads")
	if err := os.MkdirAll(downloads, 0700); err != nil {
		t.Fatal(err)
	}
	return &App{root: root, downloadDir: downloads, devices: map[string]*Device{}, pairs: map[string]*PairRequest{}, pairTokens: map[string]string{}, transfers: map[string]*Transfer{}, quit: make(chan struct{})}
}
func localRequest(method, url string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, body)
	r.RemoteAddr = "127.0.0.1:44444"
	w := httptest.NewRecorder()
	return w
}

func TestPairingRequiresCodeAndWindowsApproval(t *testing.T) {
	a := testApp(t)
	req := `{"id":"phone-12345678","name":"My Android","code":"A2BC3DE4FGH5"}`
	w := httptest.NewRecorder()
	a.handlePairRequest(w, httptest.NewRequest("POST", "/api/pair/request", strings.NewReader(req)))
	if w.Code != 200 {
		t.Fatalf("pair request: %d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest("GET", "/api/pair/requests", nil)
	r.RemoteAddr = "127.0.0.1:44444"
	w = httptest.NewRecorder()
	a.handlePairRequests(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "A2BC3DE4FGH5") {
		t.Fatalf("pair request not shown to local owner: %d %s", w.Code, w.Body.String())
	}
	// Exercise approval with a loopback request (localOnly guard).
	r = httptest.NewRequest("POST", "/api/pair/approve", strings.NewReader(`{"id":"phone-12345678"}`))
	r.RemoteAddr = "127.0.0.1:44444"
	w = httptest.NewRecorder()
	a.handlePairApprove(w, r)
	if w.Code != 200 {
		t.Fatalf("approval: %d %s", w.Code, w.Body.String())
	}
	status := httptest.NewRequest("GET", "/api/pair/status?id=phone-12345678&code=A2BC3DE4FGH5", nil)
	w = httptest.NewRecorder()
	a.handlePairStatus(w, status)
	if w.Code != 200 {
		t.Fatalf("status: %d", w.Code)
	}
	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["state"] != "paired" || got["token"] == "" {
		t.Fatalf("unexpected pairing response: %#v", got)
	}
	if a.authDevice(httptest.NewRequest("GET", "/", nil)) != nil {
		t.Fatal("unauthenticated request accepted")
	}
	auth := httptest.NewRequest("GET", "/", nil)
	auth.Header.Set("Authorization", "Bearer "+got["token"])
	if a.authDevice(auth) == nil {
		t.Fatal("paired token rejected")
	}
}

func TestIncomingFileRequiresTrustedTokenAndManualApproval(t *testing.T) {
	a := testApp(t)
	d := &Device{ID: "phone", Name: "Pixel", Token: "secret-token", PairedAt: time.Now()}
	a.devices[d.ID] = d
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	part, err := mw.CreateFormFile("files", "../report.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("hello qareeb"))
	_ = mw.Close()
	r := httptest.NewRequest("POST", "/api/mobile/upload", bytes.NewReader(b.Bytes()))
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Authorization", "Bearer wrong")
	w := httptest.NewRecorder()
	a.handleMobileUpload(w, r)
	if w.Code != 401 {
		t.Fatalf("unknown sender status %d", w.Code)
	}
	r = httptest.NewRequest("POST", "/api/mobile/upload", bytes.NewReader(b.Bytes()))
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Authorization", "Bearer secret-token")
	w = httptest.NewRecorder()
	a.handleMobileUpload(w, r)
	if w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		Items []Transfer `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Status != "pending" {
		t.Fatalf("expected pending approval: %#v", res.Items)
	}
	if strings.Contains(res.Items[0].Name, "..") || strings.Contains(res.Items[0].Name, "/") {
		t.Fatalf("unsafe saved name: %q", res.Items[0].Name)
	}
	id := res.Items[0].ID
	body, _ := json.Marshal(map[string]string{"id": id})
	r = httptest.NewRequest("POST", "/api/transfers/accept", bytes.NewReader(body))
	r.RemoteAddr = "127.0.0.1:44444"
	w = httptest.NewRecorder()
	a.handleTransferAccept(w, r)
	if w.Code != 200 {
		t.Fatalf("accept: %d %s", w.Code, w.Body.String())
	}
	matches, err := filepath.Glob(filepath.Join(a.downloadDir, "*"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("saved files: %v, %v", matches, err)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil || string(data) != "hello qareeb" {
		t.Fatalf("saved content %q err=%v", data, err)
	}
}

func TestAutoAcceptOnlyForKnownDevice(t *testing.T) {
	a := testApp(t)
	d := &Device{ID: "known", Name: "Phone", Token: "token", AutoAccept: true}
	a.devices[d.ID] = d
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	p, _ := mw.CreateFormFile("files", "NUL.txt")
	_, _ = p.Write([]byte("data"))
	_ = mw.Close()
	r := httptest.NewRequest("POST", "/api/mobile/upload", bytes.NewReader(b.Bytes()))
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Authorization", "Bearer token")
	w := httptest.NewRecorder()
	a.handleMobileUpload(w, r)
	if w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		Items []Transfer `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if len(res.Items) != 1 || res.Items[0].Status != "saved" {
		t.Fatalf("auto-accept not applied to paired device: %#v", res.Items)
	}
	if strings.HasPrefix(filepath.Base(res.Items[0].Name), "NUL") {
		t.Fatalf("reserved Windows filename was not sanitized: %q", res.Items[0].Name)
	}
}

func TestCertPinCodeFormat(t *testing.T) {
	c, k := filepath.Join(t.TempDir(), "server.crt"), filepath.Join(t.TempDir(), "server.key")
	code, err := ensureCertificate(c, k)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 10 {
		t.Fatalf("expected 10 hex chars, got %q", code)
	}
	code2, err := ensureCertificate(c, k)
	if err != nil || code2 != code {
		t.Fatalf("pin changed on restart: %q %q %v", code, code2, err)
	}
}
