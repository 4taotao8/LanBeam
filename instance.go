package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The per-user lock outlives window minimization. Another launch can show the
// first window, but the activation token cannot authorize any file operation.
func claimInstance(dir string, u *localUI, background bool) (*os.File, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "window.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	locked, err := lockWindow(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	if locked {
		_, port, _ := strings.Cut(u.host, ":")
		data := port + " " + u.activation
		if err = f.Truncate(0); err == nil {
			_, err = f.WriteAt([]byte(data), 0)
		}
		if err != nil {
			f.Close()
			return nil, err
		}
		return f, nil
	}
	defer f.Close()
	if background {
		return nil, nil
	}
	for range 10 {
		if activateInstance(f) {
			return nil, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New("轻传已在运行，请从系统托盘打开窗口")
}

func activateInstance(f *os.File) bool {
	data, err := io.ReadAll(io.NewSectionReader(f, 0, 128))
	if err != nil {
		return false
	}
	raw, key, _ := strings.Cut(string(data), " ")
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1024 || port > 65535 || len(key) != 32 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("http://127.0.0.1:%d/activate", port), nil)
	if err != nil {
		return false
	}
	req.Header.Set("X-LanBeam-Activate", key)
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent
}

func (a *app) requestWindow(show bool) {
	select {
	case a.window <- show:
	default:
	}
}

func (a *app) watchWindow(change func(show bool)) {
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				return
			case show := <-a.window:
				change(show)
			}
		}
	}()
}
