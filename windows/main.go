package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	localPort = "53317"
	tlsPort   = "53318"
	maxUpload = int64(20 << 30) // 20 GiB guard; streaming remains bounded.
)

type Device struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Token      string    `json:"-"`
	AutoAccept bool      `json:"autoAccept"`
	PairedAt   time.Time `json:"pairedAt"`
}
type PairRequest struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Code      string    `json:"code"`
	CreatedAt time.Time `json:"createdAt"`
}
type Transfer struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	DeviceID  string    `json:"deviceId"`
	Device    string    `json:"device"`
	Direction string    `json:"direction"`
	Status    string    `json:"status"`
	Path      string    `json:"-"`
	Created   time.Time `json:"created"`
}
type App struct {
	mu          sync.Mutex
	root        string
	downloadDir string
	fingerprint string
	certFile    string
	keyFile     string
	devices     map[string]*Device
	pairs       map[string]*PairRequest
	pairTokens  map[string]string
	transfers   map[string]*Transfer
	quit        chan struct{}
	quitOnce    sync.Once
}

func main() {
	root, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	root = filepath.Join(root, "Qareeb")
	if err = os.MkdirAll(root, 0700); err != nil {
		log.Fatal(err)
	}
	downloadDir := filepath.Join(os.Getenv("USERPROFILE"), "Downloads", "Qareeb")
	if runtime.GOOS != "windows" || os.Getenv("USERPROFILE") == "" {
		home, _ := os.UserHomeDir()
		downloadDir = filepath.Join(home, "Downloads", "Qareeb")
	}
	if err = os.MkdirAll(downloadDir, 0700); err != nil {
		log.Fatal(err)
	}
	certFile, keyFile := filepath.Join(root, "server.crt"), filepath.Join(root, "server.key")
	fingerprint, err := ensureCertificate(certFile, keyFile)
	if err != nil {
		log.Fatal(err)
	}
	app := &App{root: root, downloadDir: downloadDir, fingerprint: fingerprint, certFile: certFile, keyFile: keyFile, devices: map[string]*Device{}, pairs: map[string]*PairRequest{}, pairTokens: map[string]string{}, transfers: map[string]*Transfer{}, quit: make(chan struct{})}
	app.loadDevices()
	app.cleanupStaleFiles()
	mux := http.NewServeMux()
	mux.HandleFunc("/", app.handleUI)
	mux.HandleFunc("/api/info", app.handleInfo)
	mux.HandleFunc("/api/quit", app.handleQuit)
	mux.HandleFunc("/api/pair/request", app.handlePairRequest)
	mux.HandleFunc("/api/pair/status", app.handlePairStatus)
	mux.HandleFunc("/api/pair/requests", app.handlePairRequests)
	mux.HandleFunc("/api/pair/approve", app.handlePairApprove)
	mux.HandleFunc("/api/pair/reject", app.handlePairReject)
	mux.HandleFunc("/api/devices", app.handleDevices)
	mux.HandleFunc("/api/device/autoaccept", app.handleAutoAccept)
	mux.HandleFunc("/api/device/revoke", app.handleDeviceRevoke)
	mux.HandleFunc("/api/transfers", app.handleTransfers)
	mux.HandleFunc("/api/transfers/accept", app.handleTransferAccept)
	mux.HandleFunc("/api/transfers/reject", app.handleTransferReject)
	mux.HandleFunc("/api/send", app.handleDesktopSend)
	mux.HandleFunc("/api/mobile/offers", app.handleMobileOffers)
	mux.HandleFunc("/api/mobile/download", app.handleMobileDownload)
	mux.HandleFunc("/api/mobile/upload", app.handleMobileUpload)
	mux.HandleFunc("/api/mobile/reject", app.handleMobileReject)
	local := &http.Server{Addr: "127.0.0.1:" + localPort, Handler: limitBody(mux), ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 60 * time.Second}
	secure := &http.Server{Addr: ":" + tlsPort, Handler: limitBody(mux), ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		log.Printf("Qareeb local UI: http://127.0.0.1:%s", localPort)
		if e := local.ListenAndServe(); e != nil && !errors.Is(e, http.ErrServerClosed) {
			log.Printf("local UI: %v", e)
		}
	}()
	go func() {
		log.Printf("Qareeb secure LAN receiver: https://<PC-IP>:%s", tlsPort)
		if e := secure.ListenAndServeTLS(certFile, keyFile); e != nil && !errors.Is(e, http.ErrServerClosed) {
			log.Printf("TLS listener: %v", e)
		}
	}()
	log.Printf("Certificate check code: %s  |  Save folder: %s", fingerprint, downloadDir)
	if os.Getenv("QAREEB_NO_BROWSER") != "1" {
		time.Sleep(250 * time.Millisecond)
		openBrowser("http://127.0.0.1:" + localPort)
	}
	<-app.quit
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = local.Shutdown(ctx)
	_ = secure.Shutdown(ctx)
}

func (a *App) handleQuit(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	if r.Method != "POST" {
		http.Error(w, "method", 405)
		return
	}
	jsonOut(w, map[string]bool{"ok": true})
	a.quitOnce.Do(func() { go func() { time.Sleep(150 * time.Millisecond); close(a.quit) }() })
}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > maxUpload+(32<<20) {
			http.Error(w, "upload exceeds 20 GiB limit", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(32<<20))
		next.ServeHTTP(w, r)
	})
}
func jsonOut(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
func jsonIn(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}
func (a *App) handleUI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, uiHTML)
}
func (a *App) handleInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "method", 405)
		return
	}
	jsonOut(w, map[string]any{"name": "Qareeb Windows", "version": "0.1.0-alpha", "fingerprintCode": a.fingerprint, "fingerprint": a.fullFingerprint(), "port": tlsPort, "ips": lanIPs()})
}
func (a *App) fullFingerprint() string {
	b, e := os.ReadFile(a.certFile)
	if e != nil {
		return ""
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return ""
	}
	sum := sha256.Sum256(block.Bytes)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}
func (a *App) handlePairRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "method", 405)
		return
	}
	var in struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Code string `json:"code"`
	}
	if jsonIn(r, &in) != nil || !validID(in.ID) || len(in.Name) > 64 || len(in.Code) < 8 || len(in.Code) > 12 {
		http.Error(w, "invalid pairing request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if old := a.pairs[in.ID]; old != nil && time.Since(old.CreatedAt) < 2*time.Minute {
		jsonOut(w, map[string]string{"state": "pending"})
		return
	}
	if len(a.pairs) >= 32 {
		http.Error(w, "too many pending pairings", 429)
		return
	}
	a.pairs[in.ID] = &PairRequest{ID: in.ID, Name: cleanName(in.Name), Code: in.Code, CreatedAt: time.Now()}
	jsonOut(w, map[string]string{"state": "pending"})
}
func (a *App) handlePairStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "method", 405)
		return
	}
	id, code := r.URL.Query().Get("id"), r.URL.Query().Get("code")
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.pairs[id]
	if p == nil || p.Code != code || time.Since(p.CreatedAt) > 2*time.Minute {
		jsonOut(w, map[string]string{"state": "waiting"})
		return
	}
	if token := a.pairTokens[id]; token != "" {
		delete(a.pairTokens, id)
		delete(a.pairs, id)
		jsonOut(w, map[string]any{"state": "paired", "token": token, "deviceId": id})
		return
	}
	jsonOut(w, map[string]string{"state": "pending"})
}
func (a *App) handlePairRequests(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []PairRequest{}
	for id, p := range a.pairs {
		if a.pairTokens[id] == "" && time.Since(p.CreatedAt) < 2*time.Minute {
			out = append(out, *p)
		}
	}
	jsonOut(w, out)
}
func (a *App) handlePairApprove(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	if r.Method != "POST" {
		http.Error(w, "method", 405)
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if jsonIn(r, &in) != nil {
		http.Error(w, "bad request", 400)
		return
	}
	token, err := randomToken(32)
	if err != nil {
		http.Error(w, "random", 500)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.pairs[in.ID]
	if p == nil || time.Since(p.CreatedAt) > 2*time.Minute {
		http.Error(w, "pair request expired", 404)
		return
	}
	old := a.devices[in.ID]
	autoAccept := false
	if old != nil {
		autoAccept = old.AutoAccept
	}
	p.CreatedAt = time.Now()
	a.devices[in.ID] = &Device{ID: in.ID, Name: p.Name, Token: token, AutoAccept: autoAccept, PairedAt: time.Now()}
	a.pairTokens[in.ID] = token
	a.persistDevices()
	jsonOut(w, map[string]string{"state": "approved"})
}
func (a *App) handlePairReject(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if r.Method != "POST" || jsonIn(r, &in) != nil {
		http.Error(w, "bad request", 400)
		return
	}
	a.mu.Lock()
	delete(a.pairs, in.ID)
	a.mu.Unlock()
	jsonOut(w, map[string]bool{"ok": true})
}
func (a *App) handleDevices(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []Device{}
	for _, d := range a.devices {
		copy := *d
		copy.Token = ""
		out = append(out, copy)
	}
	jsonOut(w, out)
}
func (a *App) handleAutoAccept(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	var in struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if r.Method != "POST" || jsonIn(r, &in) != nil {
		http.Error(w, "bad request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	d := a.devices[in.ID]
	if d == nil {
		http.Error(w, "unknown device", 404)
		return
	}
	d.AutoAccept = in.Enabled
	a.persistDevices()
	jsonOut(w, map[string]bool{"ok": true})
}
func (a *App) handleDeviceRevoke(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if r.Method != "POST" || jsonIn(r, &in) != nil {
		http.Error(w, "bad request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.devices, in.ID)
	delete(a.pairs, in.ID)
	delete(a.pairTokens, in.ID)
	for _, t := range a.transfers {
		if t.DeviceID == in.ID && t.Direction == "outgoing" && t.Status == "queued" {
			_ = os.Remove(t.Path)
			t.Status = "revoked"
		}
	}
	a.persistDevices()
	jsonOut(w, map[string]bool{"ok": true})
}

func (a *App) handleTransfers(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	if r.Method != "GET" {
		http.Error(w, "method", 405)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []Transfer{}
	for _, t := range a.transfers {
		copy := *t
		copy.Path = ""
		out = append(out, copy)
	}
	jsonOut(w, out)
}
func (a *App) handleTransferAccept(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	if r.Method != "POST" {
		http.Error(w, "method", 405)
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if jsonIn(r, &in) != nil {
		http.Error(w, "bad request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.transfers[in.ID]
	if t == nil || t.Direction != "incoming" || t.Status != "pending" {
		http.Error(w, "not found", 404)
		return
	}
	dst := uniquePath(a.downloadDir, t.Name)
	if err := os.Rename(t.Path, dst); err != nil {
		http.Error(w, "save failed", 500)
		return
	}
	t.Path = dst
	t.Status = "saved"
	jsonOut(w, map[string]string{"state": "saved", "path": dst})
}
func (a *App) handleTransferReject(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if r.Method != "POST" || jsonIn(r, &in) != nil {
		http.Error(w, "bad request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if t := a.transfers[in.ID]; t != nil && t.Status == "pending" {
		_ = os.Remove(t.Path)
		t.Status = "rejected"
	}
	jsonOut(w, map[string]bool{"ok": true})
}
func (a *App) handleDesktopSend(w http.ResponseWriter, r *http.Request) {
	if !localOnly(w, r) {
		return
	}
	if r.Method != "POST" {
		http.Error(w, "method", 405)
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "multipart required", 400)
		return
	}
	deviceID := ""
	var saved []*Transfer
	for {
		part, e := mr.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			http.Error(w, "multipart error", 400)
			return
		}
		if part.FormName() == "deviceId" {
			b, _ := io.ReadAll(io.LimitReader(part, 256))
			deviceID = string(b)
			continue
		}
		if part.FileName() == "" {
			continue
		}
		d := a.getDevice(deviceID)
		if d == nil {
			http.Error(w, "pair with a phone first", 400)
			return
		}
		t, e := a.saveOutbound(part, d)
		if e != nil {
			http.Error(w, "save failed", 500)
			return
		}
		saved = append(saved, t)
	}
	jsonOut(w, map[string]any{"queued": len(saved)})
}
func (a *App) handleMobileOffers(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "method", 405)
		return
	}
	d := a.authDevice(r)
	if d == nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []Transfer{}
	for _, t := range a.transfers {
		if t.Direction == "outgoing" && t.DeviceID == d.ID && t.Status == "queued" {
			copy := *t
			copy.Path = ""
			out = append(out, copy)
		}
	}
	jsonOut(w, out)
}
func (a *App) handleMobileDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "method", 405)
		return
	}
	d := a.authDevice(r)
	if d == nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	id := r.URL.Query().Get("id")
	a.mu.Lock()
	t := a.transfers[id]
	if t == nil || t.DeviceID != d.ID || t.Direction != "outgoing" || t.Status != "queued" {
		a.mu.Unlock()
		http.Error(w, "not found", 404)
		return
	}
	t.Status = "downloading"
	path, name := t.Path, t.Name
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if t := a.transfers[id]; t != nil {
			t.Status = "sent"
			_ = os.Remove(path)
		}
		a.mu.Unlock()
	}()
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Type", "application/octet-stream")
	f, e := os.Open(path)
	if e != nil {
		http.Error(w, "file unavailable", 404)
		return
	}
	defer f.Close()
	_, _ = io.Copy(w, f)
}
func (a *App) handleMobileReject(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "method", 405)
		return
	}
	d := a.authDevice(r)
	if d == nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if jsonIn(r, &in) != nil {
		http.Error(w, "bad request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if t := a.transfers[in.ID]; t != nil && t.DeviceID == d.ID && t.Direction == "outgoing" && (t.Status == "queued" || t.Status == "downloading") {
		_ = os.Remove(t.Path)
		t.Status = "rejected"
	}
	jsonOut(w, map[string]bool{"ok": true})
}

func (a *App) handleMobileUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "method", 405)
		return
	}
	d := a.authDevice(r)
	if d == nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "multipart required", 400)
		return
	}
	var results []Transfer
	for {
		part, e := mr.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			http.Error(w, "bad multipart", 400)
			return
		}
		if part.FileName() == "" {
			continue
		}
		t, e := a.receiveIncoming(part, d)
		if e != nil {
			http.Error(w, "receive failed", 500)
			return
		}
		copy := *t
		copy.Path = ""
		results = append(results, copy)
	}
	jsonOut(w, map[string]any{"received": len(results), "items": results})
}
func (a *App) getDevice(id string) *Device { a.mu.Lock(); defer a.mu.Unlock(); return a.devices[id] }
func (a *App) authDevice(r *http.Request) *Device {
	tok := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if tok == "" {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.devices {
		if constantTimeEqual(tok, d.Token) {
			copy := *d
			return &copy
		}
	}
	return nil
}
func (a *App) saveOutbound(part *multipart.Part, d *Device) (*Transfer, error) {
	id, e := randomToken(16)
	if e != nil {
		return nil, e
	}
	name := safeName(part.FileName())
	path := filepath.Join(a.root, "out-"+id)
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	n, e := io.Copy(f, io.LimitReader(part, maxUpload+1))
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil || n > maxUpload {
		_ = os.Remove(path)
		if e == nil {
			e = fmt.Errorf("too large")
		}
		return nil, e
	}
	t := &Transfer{ID: id, Name: name, Size: n, DeviceID: d.ID, Device: d.Name, Direction: "outgoing", Status: "queued", Path: path, Created: time.Now()}
	a.mu.Lock()
	a.transfers[id] = t
	a.mu.Unlock()
	return t, nil
}
func (a *App) receiveIncoming(part *multipart.Part, d *Device) (*Transfer, error) {
	id, e := randomToken(16)
	if e != nil {
		return nil, e
	}
	name := safeName(part.FileName())
	temp := filepath.Join(a.root, "in-"+id)
	f, e := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	n, e := io.Copy(f, io.LimitReader(part, maxUpload+1))
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil || n > maxUpload {
		_ = os.Remove(temp)
		if e == nil {
			e = fmt.Errorf("too large")
		}
		return nil, e
	}
	t := &Transfer{ID: id, Name: name, Size: n, DeviceID: d.ID, Device: d.Name, Direction: "incoming", Status: "pending", Path: temp, Created: time.Now()}
	a.mu.Lock()
	a.transfers[id] = t
	if d.AutoAccept {
		dst := uniquePath(a.downloadDir, name)
		if er := os.Rename(temp, dst); er == nil {
			t.Path = dst
			t.Status = "saved"
		}
	}
	a.mu.Unlock()
	return t, nil
}
func (a *App) persistDevices() { // Small local config; tokens are restricted to the current OS user.
	type storedDevice struct {
		ID         string    `json:"id"`
		Name       string    `json:"name"`
		Token      string    `json:"token"`
		AutoAccept bool      `json:"autoAccept"`
		PairedAt   time.Time `json:"pairedAt"`
	}
	items := make([]storedDevice, 0, len(a.devices))
	for _, d := range a.devices {
		items = append(items, storedDevice{ID: d.ID, Name: d.Name, Token: d.Token, AutoAccept: d.AutoAccept, PairedAt: d.PairedAt})
	}
	b, e := json.MarshalIndent(items, "", "  ")
	if e != nil {
		return
	}
	tmp := filepath.Join(a.root, "devices.json.tmp")
	if os.WriteFile(tmp, b, 0600) == nil {
		_ = os.Rename(tmp, filepath.Join(a.root, "devices.json"))
	}
}
func (a *App) cleanupStaleFiles() {
	entries, err := os.ReadDir(a.root)
	if err != nil {
		return
	}
	// Transfer queues are intentionally in-memory only; remove orphaned temp files on restart.
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "in-") || strings.HasPrefix(name, "out-") {
			_ = os.Remove(filepath.Join(a.root, name))
		}
	}
}

func (a *App) loadDevices() {
	b, e := os.ReadFile(filepath.Join(a.root, "devices.json"))
	if e != nil {
		return
	}
	var ds []struct {
		ID         string    `json:"id"`
		Name       string    `json:"name"`
		Token      string    `json:"token"`
		AutoAccept bool      `json:"autoAccept"`
		PairedAt   time.Time `json:"pairedAt"`
	}
	if json.Unmarshal(b, &ds) == nil {
		for _, stored := range ds {
			d := &Device{ID: stored.ID, Name: stored.Name, Token: stored.Token, AutoAccept: stored.AutoAccept, PairedAt: stored.PairedAt}
			if d.ID != "" && d.Token != "" {
				a.devices[d.ID] = d
			}
		}
	}
}
func localOnly(w http.ResponseWriter, r *http.Request) bool {
	host, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		http.Error(w, "invalid remote", 403)
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		http.Error(w, "local UI only", 403)
		return false
	}
	return true
}
func validID(s string) bool {
	if len(s) < 8 || len(s) > 80 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > 64 {
		s = s[:64]
	}
	if s == "" {
		s = "Android phone"
	}
	return s
}
func safeName(s string) string {
	s = filepath.Base(strings.ReplaceAll(s, "\\", "/"))
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	if s == "" || s == "." || s == ".." {
		s = "received-file"
	}
	stem := strings.ToUpper(strings.TrimSuffix(s, filepath.Ext(s)))
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || (len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9') {
		s = "_" + s
	}
	if len(s) > 180 {
		s = s[:180]
	}
	return s
}
func uniquePath(dir, name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	p := filepath.Join(dir, name)
	for i := 1; ; i++ {
		if _, e := os.Stat(p); os.IsNotExist(e) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
	}
}
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}
func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func ensureCertificate(certPath, keyPath string) (string, error) {
	if _, e := os.Stat(certPath); e == nil {
		b, e := os.ReadFile(certPath)
		if e != nil {
			return "", e
		}
		block, _ := pem.Decode(b)
		if block == nil {
			return "", fmt.Errorf("invalid certificate")
		}
		sum := sha256.Sum256(block.Bytes)
		return strings.ToUpper(hex.EncodeToString(sum[:])[:10]), nil
	}
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return "", e
	}
	serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if e != nil {
		return "", e
	}
	tpl := x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Qareeb local device"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(5, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}}
	der, e := x509.CreateCertificate(rand.Reader, &tpl, &tpl, &key.PublicKey, key)
	if e != nil {
		return "", e
	}
	kb, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		return "", e
	}
	if e = os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
		return "", e
	}
	if e = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0600); e != nil {
		return "", e
	}
	sum := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(sum[:])[:10]), nil
}
func lanIPs() []string {
	var out []string
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip != nil && ip.To4() != nil && !ip.IsLoopback() {
				out = append(out, ip.String())
			}
		}
	}
	return out
}
func urlEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, " ", "%20"), "'", "%27")
}
func openBrowser(url string) {
	var c *exec.Cmd
	if runtime.GOOS == "windows" {
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	} else if runtime.GOOS == "darwin" {
		c = exec.Command("open", url)
	} else {
		c = exec.Command("xdg-open", url)
	}
	_ = c.Start()
}
