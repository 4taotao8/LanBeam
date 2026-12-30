package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed web
var assets embed.FS

type localUI struct {
	app                     *app
	host, token, activation string
	heartbeat               atomic.Int64
	fallback                atomic.Bool
}

func newUI(a *app, host string) *localUI {
	u := &localUI{app: a, host: host, token: randomID(), activation: randomID()}
	u.touch()
	return u
}
func (u *localUI) touch()      { u.heartbeat.Store(time.Now().Unix()) }
func (u *localUI) url() string { return "http://" + u.host + "/#" + u.token }

func (u *localUI) handler() http.Handler {
	root, _ := fs.Sub(assets, "web")
	files := http.FileServer(http.FS(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != u.host {
			http.Error(w, "Forbidden", 403)
			return
		}
		if r.URL.Path == "/activate" {
			if r.Method != "POST" || r.Header.Get("X-LanBeam-Activate") != u.activation || r.Header.Get("Origin") != "" {
				http.Error(w, "Forbidden", 403)
				return
			}
			u.app.requestWindow(true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			files.ServeHTTP(w, r)
			return
		}
		if r.Method != "POST" || r.Header.Get("X-LanBeam") != u.token || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+u.host) {
			http.Error(w, "Forbidden", 403)
			return
		}
		u.touch()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		result, err := u.call(w, r)
		if err != nil {
			w.WriteHeader(400)
			result = map[string]string{"error": err.Error()}
		}
		if result == nil {
			result = struct{}{}
		}
		json.NewEncoder(w).Encode(result)
	})
}

func (u *localUI) call(w http.ResponseWriter, r *http.Request) (any, error) {
	a := u.app
	if r.URL.Path == "/api/offer" {
		return u.offer(r)
	}
	if r.URL.Path == "/api/send" {
		return u.upload(w, r)
	}
	var args struct {
		Startup                           *bool
		ID, Action, Name, Folder, Address string
		Known                             map[string]int
		Target                            *destination
		Paths                             []string
		Files                             []fileInfo
		Tokens                            []string
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&args); err != nil {
			return nil, err
		}
	}
	switch r.URL.Path {
	case "/api/state":
		return a.snapshotSince(args.Known), nil
	case "/api/action":
		return nil, a.action(args.ID, args.Action)
	case "/api/refresh":
		a.search()
		return nil, nil
	case "/api/manual":
		id, err := a.addPeer(r.Context(), args.Address, "")
		return map[string]string{"id": id}, err
	case "/api/pair", "/api/folders", "/api/shared", "/api/download":
		a.mu.Lock()
		p, ok := a.peers[args.ID]
		a.mu.Unlock()
		if !ok {
			return nil, errors.New("对方已离线")
		}
		if r.URL.Path == "/api/pair" {
			if err := a.requestPair(r.Context(), p); err != nil {
				return nil, err
			}
			a.mu.Lock()
			both := len(a.trusted[p.ID].Roots) > 0
			a.mu.Unlock()
			return map[string]bool{"both": both}, nil
		}
		if r.URL.Path == "/api/shared" {
			return a.queryFolders(r.Context(), p, args.Target, "shared")
		}
		if r.URL.Path == "/api/download" {
			return nil, a.download(r.Context(), p, args.Target, args.Files, args.Folder)
		}
		return a.remoteFolders(r.Context(), p, args.Target)
	case "/api/answer":
		return nil, a.answerPair(args.ID, args.Action == "allow", args.Paths)
	case "/api/access":
		return nil, a.editAccess(args.ID, args.Paths, args.Action == "forget")
	case "/api/pick-folder":
		path, err := chooseFolder()
		if err != nil || path == "" {
			return nil, err
		}
		return a.stage(path, false)
	case "/api/release":
		a.mu.Lock()
		for _, id := range args.Tokens {
			delete(a.sources, id)
		}
		a.mu.Unlock()
		return nil, nil
	case "/api/minimize":
		if !a.trayReady.Load() {
			return nil, errors.New("系统托盘暂不可用")
		}
		a.requestWindow(false)
		return nil, nil
	case "/api/startup":
		enabled, err := startupEnabled()
		return map[string]bool{"enabled": enabled}, err
	case "/api/settings":
		err := a.saveSettings(preferences{Name: args.Name, Folder: args.Folder}, args.Startup)
		if err == nil {
			a.search()
		}
		return nil, err
	case "/api/drives":
		return map[string]any{"drives": availableDrives()}, nil
	case "/api/browse":
		if args.Action == "home" {
			home := linuxHome()
			if home == "" || home == "/" {
				return nil, errors.New("无法获取当前用户的主目录，请手动选择接收目录")
			}
			return map[string]string{"folder": home}, nil
		}
		folder, err := chooseFolder()
		return map[string]string{"folder": folder}, err
	case "/api/open":
		a.mu.Lock()
		path := a.prefs.Folder
		for _, j := range a.jobs {
			if j.ID == args.ID && j.Folder != "" {
				path = j.Folder
				break
			}
		}
		a.mu.Unlock()
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
		return nil, openPath(path)
	case "/api/leave":
		if u.fallback.Load() {
			time.AfterFunc(3*time.Second, func() {
				if time.Now().Unix()-u.heartbeat.Load() >= 3 {
					a.stop()
				}
			})
		}
		return nil, nil
	}
	return nil, errors.New("未知操作")
}

func (u *localUI) offer(r *http.Request) (any, error) {
	a := u.app
	var m struct {
		Peer   string       `json:"peer"`
		Target *destination `json:"target"`
		Label  string       `json:"label"`
		Native []string     `json:"native"`
		Files  []fileInfo   `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, frameLimit)).Decode(&m); err != nil {
		return nil, fmt.Errorf("文件清单无效：%w", err)
	}
	a.mu.Lock()
	p, ok := a.peers[m.Peer]
	direct := a.trusted[m.Peer].CanSend
	a.mu.Unlock()
	if !ok {
		return nil, errors.New("设备已离线，请重新选择")
	}
	if m.Target != nil && (!direct || p.Version < 2) {
		return nil, errors.New("请重新配对后选择对方目录")
	}
	files, sources, err := a.expandSources(m.Files, m.Native)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if strings.Contains(f.Name, "/") && p.Version < 2 {
			return nil, errors.New("对方需要升级到轻传 2.0 才能接收文件夹")
		}
	}
	j, err := a.newJob("send", p, files)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	j.sources = sources
	j.target = m.Target
	j.Direct = m.Target != nil
	if j.Direct {
		j.Destination = truncate(cleanName(m.Label), 2048)
	}
	a.mu.Unlock()
	if !a.offer(j, p) {
		return nil, nil
	}
	return map[string]string{"id": j.ID}, nil
}

func (u *localUI) upload(w http.ResponseWriter, r *http.Request) (any, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	a := u.app
	j, c := a.claimUpload(r.URL.Query().Get("id"))
	if j == nil {
		return nil, nil
	}
	rc := http.NewResponseController(w)
	// Unblock a local file read if the user cancels or exits.
	a.send(j, c, reader, func() { rc.SetReadDeadline(time.Now()) })
	return map[string]string{"id": j.ID}, nil
}
