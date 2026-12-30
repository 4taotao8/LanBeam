package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const defaultPort = 47832
const maxFiles = 10000
const protocol = "lanbeam/1"

func randomID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type preferences struct {
	Name   string `json:"name"`
	Folder string `json:"folder"`
}

func cleanName(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return -1
		}
		return r
	}, s))
}
func validName(s string) bool {
	return s != "" && len([]rune(s)) <= 40 && cleanName(s) == s
}

func loadPrefs(path string) preferences {
	name, _ := os.Hostname()
	if !validName(name) {
		name = "我的电脑"
	}
	p := preferences{Name: name, Folder: filepath.Join(downloadFolder(), "LanBeam")}
	if b, err := os.ReadFile(path); err == nil {
		var saved preferences
		if json.Unmarshal(b, &saved) == nil {
			if validName(saved.Name) {
				p.Name = saved.Name
			}
			if filepath.IsAbs(saved.Folder) {
				p.Folder = saved.Folder
			}
		}
	}
	return p
}

func (a *app) savePrefs(p preferences) error {
	return a.saveSettings(p, nil)
}

func (a *app) saveSettings(p preferences, startup *bool) error {
	p.Name = cleanName(p.Name)
	p.Folder = strings.TrimSpace(p.Folder)
	if !validName(p.Name) {
		return errors.New("请输入 1 到 40 个字的设备名称")
	}
	if !filepath.IsAbs(p.Folder) || strings.HasPrefix(p.Folder, `\\`) {
		return errors.New("请填写本机的完整文件夹路径")
	}
	p.Folder = filepath.Clean(p.Folder)
	if err := checkFolder(p.Folder); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	var previous bool
	if startup != nil {
		previous, err = startupEnabled()
		if err != nil {
			return fmt.Errorf("无法读取开机启动设置：%w", err)
		}
		if err = setStartup(*startup); err != nil {
			return fmt.Errorf("无法更改开机启动设置：%w", err)
		}
	}
	if err = writePrivate(a.config, b, false); err != nil {
		if startup != nil && previous != *startup {
			if rollback := setStartup(previous); rollback != nil {
				return fmt.Errorf("保存失败，请检查开机启动状态：%w", rollback)
			}
		}
		return err
	}
	a.prefs = p
	return nil
}
func checkFolder(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("无法创建接收目录，请在设置中更换目录：%w", err)
	}
	f, err := os.CreateTemp(dir, ".lanbeam-check-*")
	if err != nil {
		return fmt.Errorf("接收目录不可写，请在设置中更换目录：%w", err)
	}
	f.Close()
	return os.Remove(f.Name())
}

type peer struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	OS      string `json:"os"`
	Addr    string `json:"addr"`
	seen    time.Time
	manual  bool
}

type fileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type transfer struct {
	Pull        bool       `json:"pull,omitempty"`
	Skipped     int        `json:"skipped,omitempty"`
	Direct      bool       `json:"direct"`
	Destination string     `json:"destination,omitempty"`
	ID          string     `json:"id"`
	Direction   string     `json:"direction"`
	Name        string     `json:"name"`
	Addr        string     `json:"addr"`
	Code        string     `json:"code"`
	Files       []fileInfo `json:"files"`
	Total       int64      `json:"total"`
	Done        int64      `json:"done"`
	Speed       int64      `json:"speed"`
	Duration    float64    `json:"duration"`
	Average     int64      `json:"average"`
	State       string     `json:"state"`
	Message     string     `json:"message"`
	Folder      string     `json:"folder"`
	Index       int        `json:"index"`
	Saved       []string   `json:"saved"`
	Started     int64      `json:"started"`
}
type job struct {
	peerID  string
	target  *destination
	sources map[int]localFile
	transfer
	ctx         context.Context
	cancel      context.CancelFunc
	decision    chan bool
	bytes       atomic.Int64
	started     time.Time
	sampled     time.Time
	sampleBytes int64
	upload      *tls.Conn // only available once after the recipient accepts
	release     context.CancelFunc
}

func (t transfer) active() bool {
	switch t.State {
	case "connecting", "pending", "accepting", "ready", "running", "checking":
		return true
	}
	return false
}

type app struct {
	window      chan bool
	trayReady   atomic.Bool
	trusted     map[string]trustedDevice
	pairing     *pairing
	pairNotice  string
	sources     map[string]sourceItem
	drops       []sourceItem
	dropError   string
	ctx         context.Context
	stop        context.CancelFunc
	config      string
	cert        tls.Certificate
	id          string
	port        int
	mu          sync.Mutex
	prefs       preferences
	peers       map[string]peer
	jobs        []*job
	ips         []string
	nets        []*net.IPNet
	discovery   bool
	refresh     chan struct{}
	incoming    chan struct{}
	manualCheck chan struct{}
	workers     sync.WaitGroup
}

func newApp(config string) (*app, error) {
	cert, id, err := deviceCertificate(filepath.Dir(config))
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(context.Background())
	a := &app{window: make(chan bool, 4),
		config: config, prefs: loadPrefs(config), sources: make(map[string]sourceItem),
		cert: cert, id: id, ctx: ctx, stop: stop,
		peers: make(map[string]peer), refresh: make(chan struct{}, 1),
		incoming: make(chan struct{}, 16), manualCheck: make(chan struct{}, 4),
	}
	if err := a.loadTrust(); err != nil {
		stop()
		return nil, err
	}
	a.updateNetworks()
	return a, nil
}
func (a *app) identity() greeting {
	a.mu.Lock()
	defer a.mu.Unlock()
	return greeting{Version: 4, Protocol: protocol, ID: a.id, Port: a.port, OS: runtime.GOOS, Name: a.prefs.Name}
}
func (a *app) newJob(direction string, p peer, files []fileInfo) (*job, error) {
	total, err := validateManifest(files)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	active, sending := 0, 0
	for _, j := range a.jobs {
		if j.active() {
			active++
			if j.Direction == "send" {
				sending++
			}
		}
	}
	if direction == "send" && sending >= 3 {
		return nil, errors.New("最多同时发送 3 批文件，请稍后再试")
	}
	if active >= 12 {
		return nil, errors.New("同时传输的任务过多，请稍后再试")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	j := &job{peerID: p.ID,
		transfer: transfer{
			ID: randomID(), Direction: direction, Name: p.Name, Addr: p.Addr,
			Files: files, Total: total, State: "connecting", Started: time.Now().UnixMilli(),
		},
		ctx: ctx, cancel: cancel, decision: make(chan bool, 1),
	}
	if direction == "receive" {
		j.Folder = a.prefs.Folder
	}
	if len(a.jobs) >= 100 {
		for i := len(a.jobs) - 1; i >= 0; i-- {
			if !a.jobs[i].active() {
				a.jobs = append(a.jobs[:i], a.jobs[i+1:]...)
				break
			}
		}
	}
	a.jobs = append([]*job{j}, a.jobs...)
	return j, nil
}
func (a *app) setState(j *job, state string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !j.active() {
		return
	}
	j.State = state
	if state == "running" {
		j.sampled = time.Now()
		j.started = j.sampled
	}
}
func (a *app) pending(j *job, code string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.active() {
		j.State = "pending"
		j.Code = code
	}
}
func (a *app) finish(j *job, state, msg string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.active() {
		j.State = state
		j.Message = msg
		if state == "done" && !j.started.IsZero() {
			j.Duration = time.Since(j.started).Seconds()
			if j.Duration > 0 {
				j.Average = int64(float64(j.Total) / j.Duration)
			}
		}
	}
}
func (a *app) action(id, act string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if act == "clear" {
		keep := []*job{}
		for _, j := range a.jobs {
			if j.active() {
				keep = append(keep, j)
			}
		}
		a.jobs = keep
		return nil
	}
	for _, j := range a.jobs {
		if j.ID != id || !j.active() {
			continue
		}
		switch act {
		case "cancel":
			j.State = "cancelled"
			j.Message = "已取消传输"
			j.cancel()
			return nil
		case "accept", "reject":
			if j.State == "pending" && j.Direction == "receive" {
				j.State = "accepting"
				j.decision <- act == "accept"
				return nil
			}
		}
	}
	return errors.New("任务状态已更新")
}

type snapshot struct {
	TrayReady  bool                     `json:"trayReady"`
	Pair       *pairing                 `json:"pair"`
	PairNotice string                   `json:"pairNotice,omitempty"`
	Trusted    map[string]trustedDevice `json:"trusted"`
	MyID       string                   `json:"myID"`
	Drops      []sourceItem             `json:"drops,omitempty"`
	DropError  string                   `json:"dropError,omitempty"`
	preferences
	OS        string     `json:"os"`
	Arch      string     `json:"arch"`
	Addresses []string   `json:"addresses"`
	Discovery bool       `json:"discovery"`
	Peers     []peer     `json:"peers"`
	Jobs      []transfer `json:"jobs"`
}

func (a *app) snapshot() snapshot { return a.snapshotSince(nil) }

// A large folder manifest is immutable. Send it once per window, then only
// the new saved names and the current progress on subsequent heartbeats.
func (a *app) snapshotSince(known map[string]int) snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := snapshot{TrayReady: a.trayReady.Load(), Trusted: a.trusted, MyID: a.id, Drops: a.drops, DropError: a.dropError, preferences: a.prefs, OS: runtime.GOOS, Arch: runtime.GOARCH, Discovery: a.discovery, Addresses: []string{}, Peers: []peer{}, Jobs: []transfer{}}
	if a.pairing != nil {
		view := *a.pairing
		s.Pair = &view
	}
	s.PairNotice, a.pairNotice = a.pairNotice, ""
	a.drops = nil
	a.dropError = ""
	for _, ip := range a.ips {
		s.Addresses = append(s.Addresses, formatAddr(ip, a.port))
	}
	now := time.Now()
	for id, p := range a.peers {
		if (!p.manual && now.Sub(p.seen) > 13*time.Second) || now.Sub(p.seen) > 45*time.Second {
			delete(a.peers, id)
			continue
		}
		s.Peers = append(s.Peers, p)
	}
	for _, j := range a.jobs {
		t := j.transfer
		t.Done = j.bytes.Load()
		if t.State == "running" {
			if d := now.Sub(j.sampled).Seconds(); d >= 0.35 {
				v := float64(t.Done-j.sampleBytes) / d
				if j.Speed > 0 && v > 0 {
					v = v*0.55 + float64(j.Speed)*0.45
				}
				j.Speed = int64(v)
				j.sampled = now
				j.sampleBytes = t.Done
			}
			t.Speed = j.Speed
		} else {
			t.Speed = 0
		}
		if count, ok := known[t.ID]; ok && count >= 0 && count <= len(t.Saved) {
			t.Files = nil
			t.Saved = t.Saved[count:]
		}
		t.Saved = append([]string{}, t.Saved...)
		s.Jobs = append(s.Jobs, t)
	}
	return s
}
