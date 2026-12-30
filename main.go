package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

const title = "轻传 · LanBeam"

func main() {
	runtime.LockOSThread()
	if err := run(); err != nil {
		showError("轻传启动失败\n" + err.Error())
	}
}
func run() error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	background := len(os.Args) > 1 && os.Args[1] == "--autostart"
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer local.Close()
	ui := newUI(nil, local.Addr().String())
	dir = filepath.Join(dir, "LanBeam")
	instance, err := claimInstance(dir, ui, background)
	if err != nil || instance == nil {
		return err
	}
	defer instance.Close()
	a, err := newApp(filepath.Join(dir, "settings.json"))
	if err != nil {
		return err
	}
	defer a.stop()
	listener, err := net.Listen("tcp4", fmt.Sprintf(":%d", defaultPort))
	if err != nil {
		listener, err = net.Listen("tcp4", ":0")
		if err != nil {
			return err
		}
	}
	defer listener.Close()
	a.port = listener.Addr().(*net.TCPAddr).Port
	ui.app = a
	srv := &http.Server{Handler: ui.handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 64 << 10}
	go srv.Serve(local)
	a.workers.Add(1)
	go func() { defer a.workers.Done(); a.serveLAN(listener) }()
	go a.discover()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		select {
		case <-signals:
			a.stop()
		case <-a.ctx.Done():
		}
	}()
	if !runWindow(ui.url(), a.ctx, a, background) {
		ui.fallback.Store(true)
		a.watchWindow(func(show bool) {
			if show {
				ui.touch()
				openPath(ui.url())
			}
		})
		if err = openPath(ui.url()); err != nil {
			return err
		}
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for a.ctx.Err() == nil {
			select {
			case <-a.ctx.Done():
			case <-ticker.C:
				if time.Now().Unix()-ui.heartbeat.Load() > 150 {
					a.stop()
				}
			}
		}
	}
	a.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	srv.Close()
	done := make(chan struct{})
	go func() { a.workers.Wait(); close(done) }()
	select {
	case <-ctx.Done():
	case <-done:
	}
	return nil
}
