package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// The certificate is the persistent identity. Neither addresses nor names
// participate in authorization. A second process must load the same key.
func deviceCertificate(dir string) (tls.Certificate, string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return tls.Certificate{}, "", err
	}
	path := filepath.Join(dir, "device.pem")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cert, id, err := newCertificate()
		if err != nil {
			return tls.Certificate{}, "", err
		}
		key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
		if err != nil {
			return tls.Certificate{}, "", err
		}
		b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})
		b = append(b, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})...)
		err = writePrivate(path, b, true)
		if err == nil {
			return cert, id, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return tls.Certificate{}, "", err
		}
		data, err = os.ReadFile(path)
		if err != nil {
			return tls.Certificate{}, "", err
		}
	} else if err != nil {
		return tls.Certificate{}, "", err
	}
	c, err := tls.X509KeyPair(data, data)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("设备身份无法加载：%w", err)
	}
	return c, fingerprint(c.Certificate[0]), nil
}

func writePrivate(path string, data []byte, exclusive bool) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".lanbeam-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if exclusive {
		return renameNew(f.Name(), path)
	}
	return os.Rename(f.Name(), path)
}

type grant struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Volume string `json:"volume,omitempty"`
}
type trustedDevice struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	CanSend bool    `json:"canSend"`
	Roots   []grant `json:"roots"`
}
type trustBook struct {
	Owner   string                   `json:"owner"`
	Devices map[string]trustedDevice `json:"devices"`
}

func (a *app) trustPath() string { return filepath.Join(filepath.Dir(a.config), "trusted.json") }
func (a *app) loadTrust() error {
	a.trusted = make(map[string]trustedDevice)
	b, err := os.ReadFile(a.trustPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var book trustBook
	if err = json.Unmarshal(b, &book); err != nil {
		return fmt.Errorf("设备授权信息无法读取：%w", err)
	}
	if book.Owner == a.id && book.Devices != nil {
		a.trusted = book.Devices
	}
	return nil
}

// Called with a.mu held. Publish permissions only after a successful write.
func (a *app) storeLocked(d trustedDevice) error {
	next := maps.Clone(a.trusted)
	if d.CanSend || len(d.Roots) > 0 {
		next[d.ID] = d
	} else {
		delete(next, d.ID)
	}
	b, err := json.MarshalIndent(trustBook{a.id, next}, "", "  ")
	if err != nil {
		return err
	}
	if err = writePrivate(a.trustPath(), b, false); err != nil {
		return err
	}
	if !slices.Equal(a.trusted[d.ID].Roots, d.Roots) {
		for _, j := range a.jobs {
			if j.active() && j.peerID == d.ID && j.target != nil && (j.Direction == "receive" || j.Pull) {
				j.State = "cancelled"
				j.Message = "目录授权已更新"
				j.cancel()
			}
		}
	}
	a.trusted = next
	return nil
}
func (a *app) rememberRecipient(p peer, allowed bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	d := a.trusted[p.ID]
	d.ID = p.ID
	d.Name = p.Name
	d.CanSend = allowed
	return a.storeLocked(d)
}

func canonicalDir(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

// Resolve the home path just like the grant, including when HOME is a symlink.
func linuxHome() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return canonicalDir(home)
}

func (a *app) makeGrants(paths []string) ([]grant, error) {
	if len(paths) > 16 {
		return nil, errors.New("每台设备最多开放 16 个接收目录")
	}
	seen := map[string]bool{}
	var roots []grant
	home := linuxHome()
	profile, _ := os.UserHomeDir()
	config, _ := filepath.Abs(filepath.Dir(a.config))
	config = canonicalDir(config)
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if home != "" && (path == "~" || path == "~/") {
			path = home
		}
		if drive := driveRoot(path); drive != "" {
			if seen[drive] {
				continue
			}
			volume, err := driveVolume(drive)
			if err != nil {
				return nil, err
			}
			roots = append(roots, grant{ID: randomID(), Path: drive, Volume: volume})
			seen[drive] = true
			continue
		}
		path = filepath.Clean(path)
		if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) || filepath.Dir(path) == path {
			return nil, errors.New("请选择本机接收目录，不能授权文件系统根目录或非本机路径")
		}
		if err := checkFolder(path); err != nil {
			return nil, err
		}
		path, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		if runtime.GOOS == "windows" && strings.EqualFold(path, profile) {
			return nil, errors.New("请选择 Windows 用户主目录下的接收文件夹")
		}
		// A home grant may contain the configuration directory, but must
		// never point at it or inside it. Folder traversal also excludes it.
		if filepath.Dir(path) == path || within(config, path) || (path != home && within(path, config)) {
			return nil, errors.New("请选择独立的接收目录，避免开放程序配置目录")
		}
		if !seen[path] {
			roots = append(roots, grant{ID: randomID(), Path: path})
			seen[path] = true
		}
	}
	return roots, nil
}
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && filepath.IsLocal(rel)
}

func (a *app) editAccess(id string, paths []string, forget bool) error {
	var roots []grant
	var err error
	if !forget {
		roots, err = a.makeGrants(paths)
		if err != nil {
			return err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.trusted[id]
	if !ok {
		return errors.New("未找到已配对设备")
	}
	d.Roots = roots
	if forget {
		d.CanSend = false
	}
	return a.storeLocked(d)
}

type pairing struct {
	ID       string `json:"id"`
	Peer     string `json:"peer"`
	Name     string `json:"name"`
	Code     string `json:"code"`
	Incoming bool   `json:"incoming"`
	Duplex   bool   `json:"duplex"`
	Waiting  bool   `json:"waiting"`
	grants   []grant
	answer   chan bool
	cancel   context.CancelFunc
}

func (a *app) beginPair(p peer, c *tls.Conn, incoming, duplex bool) (*pairing, error) {
	code, err := sessionCode(c)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pairing != nil {
		return nil, errors.New("请先完成当前配对")
	}
	req := &pairing{
		ID: randomID(), Peer: p.ID, Name: p.Name, Code: code, Incoming: incoming, Duplex: duplex,
		answer: make(chan bool, 1), cancel: func() { c.NetConn().Close() },
	}
	a.pairing = req
	return req, nil
}
func (a *app) endPair(req *pairing) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pairing == req {
		a.pairing = nil
		if req.Incoming && req.Duplex {
			a.pairNotice = "配对已取消、超时或连接中断"
		}
	}
}

func (a *app) requestPair(ctx context.Context, p peer) error {
	if p.Version < 2 {
		return errors.New("请先在对方电脑上升级轻传至 2.0")
	}
	c, err := a.dial(ctx, p.Addr, p.ID)
	if err != nil {
		return err
	}
	defer c.Close()
	defer context.AfterFunc(a.ctx, func() { c.NetConn().Close() })()
	defer context.AfterFunc(ctx, func() { c.NetConn().Close() })()
	if p.Version >= 3 {
		return a.exchangePair(c, p, false)
	}
	req, err := a.beginPair(p, c, false, false)
	if err != nil {
		return err
	}
	defer a.endPair(req)
	if err = writeFrame(c, request{Greeting: a.identity(), Type: "pair"}); err != nil {
		return err
	}
	c.SetReadDeadline(time.Now().Add(decisionTimeout + 5*time.Second))
	var result reply
	if err = readFrame(c, &result); err != nil {
		return errors.New("配对已取消或连接中断")
	}
	if result.State != "approved" {
		return errors.New("对方未同意配对，或请求已超时")
	}
	return a.rememberRecipient(p, true)
}

// Both sides choose independently on the same authenticated connection.
// Only the decision travels over the wire. Each side keeps its own paths.
func (a *app) exchangePair(c *tls.Conn, p peer, incoming bool) error {
	req, err := a.beginPair(p, c, incoming, true)
	if err != nil {
		return err
	}
	defer a.endPair(req)
	if !incoming {
		if err := writeFrame(c, request{Greeting: a.identity(), Type: "pair-both"}); err != nil {
			return err
		}
	}
	c.SetDeadline(time.Now().Add(decisionTimeout))
	// Keep watching for a disconnect even if the other user confirmed
	// first. Closing the connection cancels any uncommitted choices.
	events := make(chan string, 2)
	go func() {
		defer close(events)
		for range 2 {
			var msg reply
			if readFrame(c, &msg) != nil {
				return
			}
			events <- msg.State
		}
	}()
	stopped := errors.New("配对已取消、超时或连接中断")
	var local, remote bool
	var sharing bool
	for !local || !remote {
		select {
		case <-req.answer:
			choice := "accept"
			if len(req.grants) > 0 {
				choice = "share"
			}
			if writeFrame(c, reply{State: choice}) != nil {
				return stopped
			}
			local = true
		case choice := <-events:
			if remote || (choice != "share" && !(incoming && choice == "accept")) {
				return stopped
			}
			sharing = choice == "share"
			remote = true
		}
	}
	// The initiator only marks the recipient writable after the recipient
	// has saved the grant. A refusal or timeout never reaches this step.
	c.SetDeadline(time.Now().Add(8 * time.Second))
	if incoming {
		if <-events != "commit" {
			return stopped
		}
	} else if writeFrame(c, reply{State: "commit"}) != nil || <-events != "approved" {
		return stopped
	}
	a.mu.Lock()
	if a.pairing != req {
		a.mu.Unlock()
		return stopped
	}
	d := a.trusted[p.ID]
	d.ID, d.Name = p.ID, p.Name
	d.CanSend = d.CanSend || sharing
	if len(req.grants) > 0 {
		d.Roots = req.grants
	}
	err = a.storeLocked(d)
	a.pairing = nil
	if incoming {
		switch {
		case err != nil:
			a.pairNotice = "未能保存配对，请检查本机配置目录的写入权限"
		case d.CanSend:
			a.pairNotice = "双向配对完成，双方均可访问共享目录"
		default:
			a.pairNotice = "配对完成，已向对方开放共享目录"
		}
	}
	a.mu.Unlock()
	if err == nil && incoming {
		err = writeFrame(c, reply{State: "approved"})
	}
	return err
}

func (a *app) incomingPair(c *tls.Conn, p peer) {
	req, err := a.beginPair(p, c, true, false)
	if err != nil {
		writeFrame(c, reply{State: "rejected"})
		return
	}
	defer a.endPair(req)
	deadline := time.Now().Add(decisionTimeout)
	for time.Now().Before(deadline) {
		select {
		case accept := <-req.answer:
			result := "rejected"
			if accept {
				result = "approved"
			}
			c.SetWriteDeadline(time.Now().Add(4 * time.Second))
			writeFrame(c, reply{State: result})
			return
		default:
			c.SetReadDeadline(time.Now().Add(160 * time.Millisecond))
			var b [1]byte
			n, err := c.Read(b[:])
			if t, ok := err.(interface{ Timeout() bool }); n == 0 && ok && t.Timeout() {
				continue
			}
			return
		}
	}
}

func (a *app) answerPair(id string, allow bool, paths []string) error {
	var roots []grant
	var err error
	if allow {
		roots, err = a.makeGrants(paths)
		if err != nil {
			return err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	req := a.pairing
	if req == nil || req.ID != id {
		return errors.New("配对请求已结束")
	}
	if allow && req.Incoming && len(roots) == 0 {
		return errors.New("至少选择一个接收目录")
	}
	if req.Duplex {
		if !allow {
			a.pairing = nil
			req.cancel()
			return nil
		}
		if req.Waiting {
			return errors.New("已确认，正在等待对方")
		}
		req.Waiting = true
		req.grants = roots
		req.answer <- true
		return nil
	}
	if !req.Incoming {
		if allow {
			return errors.New("请由接收方授权")
		}
		req.cancel()
	} else {
		if allow {
			d := a.trusted[req.Peer]
			d.ID = req.Peer
			d.Name = req.Name
			d.Roots = roots
			if err = a.storeLocked(d); err != nil {
				return err
			}
		}
		req.answer <- allow
	}
	a.pairing = nil
	return nil
}
