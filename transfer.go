package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"strings"
	"time"
)

func (a *app) waitDecision(j *job, c *tls.Conn) (bool, error) {
	// A remote cancellation closes the socket before any payload is sent.
	// Short deadlines let us notice this even while the dialog is waiting.
	deadline := time.Now().Add(decisionTimeout)
	var preflight [1]byte
	for time.Now().Before(deadline) {
		select {
		case accept := <-j.decision:
			return accept, nil
		case <-j.ctx.Done():
			return false, j.ctx.Err()
		default:
			c.SetReadDeadline(time.Now().Add(180 * time.Millisecond))
			n, err := c.Read(preflight[:])
			if n != 0 {
				return false, errors.New("对方提前发送了数据")
			}
			if t, ok := err.(interface{ Timeout() bool }); ok && t.Timeout() {
				continue
			}
			return false, errors.New("对方取消了请求或连接已断开")
		}
	}
	return false, errors.New("接收确认已超时")
}

func (a *app) receive(c *tls.Conn, p peer, files []fileInfo, target *destination) {
	j, err := a.newJob("receive", p, files)
	if err != nil {
		writeFrame(c, reply{State: "failed", Message: err.Error()})
		return
	}
	defer j.cancel()
	defer context.AfterFunc(j.ctx, func() { c.NetConn().Close() })()
	var root *os.Root
	if target != nil {
		a.mu.Lock()
		j.target = target
		j.Direct = true
		a.mu.Unlock()
		root, err = a.openDestination(p.ID, *target)
		if err != nil {
			a.endReceive(j, c, "failed", err.Error(), err.Error())
			return
		}
		if root.Name() == linuxHome() {
			for _, f := range files {
				top, _, _ := strings.Cut(f.Name, "/")
				if strings.HasPrefix(safeName(top), ".") {
					root.Close()
					msg := "主目录顶层不接收隐藏文件或隐藏文件夹，请选择子文件夹"
					a.endReceive(j, c, "failed", msg, msg)
					return
				}
			}
		}
		a.mu.Lock()
		j.Folder = root.Name()
		j.Destination = root.Name()
		a.mu.Unlock()
	} else {
		code, err := sessionCode(c)
		if err != nil {
			a.endReceive(j, c, "failed", "无法生成核对码", "连接失败")
			return
		}
		a.pending(j, code)
		ok, err := a.waitDecision(j, c)
		if err != nil {
			a.endReceive(j, c, "cancelled", err.Error(), "接收超时或连接中断")
			return
		}
		if !ok {
			a.endReceive(j, c, "rejected", "已拒绝接收", "对方已拒绝接收")
			return
		}
		if err := checkFolder(j.Folder); err != nil {
			a.endReceive(j, c, "failed", err.Error(), "对方的接收目录不可写")
			return
		}
		root, err = os.OpenRoot(j.Folder)
		if err != nil {
			a.endReceive(j, c, "failed", err.Error(), "接收目录不可用")
			return
		}
	}
	defer root.Close()
	a.receivePayload(j, c, root)
}

func (a *app) endReceive(j *job, c *tls.Conn, state, local, remote string) {
	c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	writeFrame(c, reply{State: state, Message: remote})
	a.finish(j, state, local)
}

// Push and pull share the same streaming, integrity and collision handling.
func (a *app) receivePayload(j *job, c *tls.Conn, root *os.Root) {
	tree := receiveTree{root: root, dirs: make(map[string]string)}
	c.SetDeadline(time.Now().Add(idleTimeout))
	if writeFrame(c, reply{State: "ready"}) != nil {
		a.finish(j, "failed", "发送方已断开")
		return
	}
	a.setState(j, "running")
	buf := make([]byte, 128<<10)
	for i, f := range j.Files {
		a.mu.Lock()
		j.Index = i
		a.mu.Unlock()
		name, err := tree.save(j, c, f, buf)
		if err != nil {
			msg := "接收失败：" + err.Error()
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				msg = "对方已取消或连接中断"
			}
			a.endReceive(j, c, "failed", msg, "接收端已停止传输，请检查磁盘空间或网络")
			return
		}
		a.mu.Lock()
		j.Saved = append(j.Saved, name)
		a.mu.Unlock()
	}
	a.endReceive(j, c, "done", "", "")
}

func (a *app) readReply(j *job, c *tls.Conn, want string) bool {
	var r reply
	if err := readFrame(c, &r); err != nil {
		a.finish(j, "failed", "对方已断开连接或响应超时")
		return false
	}
	if r.State == want {
		return true
	}
	switch r.State {
	case "rejected", "cancelled", "failed":
		a.finish(j, r.State, truncate(cleanName(r.Message), 240))
	default:
		a.finish(j, "failed", "传输响应异常")
	}
	return false
}

// Only metadata crosses the network until the recipient agrees. A separate
// upload request consumes the approved connection exactly once.
func (a *app) offer(j *job, p peer) (ready bool) {
	c, err := a.dial(j.ctx, p.Addr, p.ID)
	if err != nil {
		a.finish(j, "failed", "连接失败，请刷新设备并检查防火墙。"+err.Error())
		j.cancel()
		return false
	}
	defer func() {
		if !ready {
			j.sources = nil
			c.Close()
			j.cancel()
		}
	}()
	defer context.AfterFunc(j.ctx, func() { c.NetConn().Close() })()
	code, err := sessionCode(c)
	if err != nil {
		a.finish(j, "failed", "无法生成核对码")
		return false
	}
	kind := "offer"
	for _, f := range j.Files {
		if strings.Contains(f.Name, "/") {
			kind = "deliver"
			break
		}
	}
	if j.target != nil {
		kind = "deliver"
	}
	if err = writeFrame(c, request{Greeting: a.identity(), Type: kind, Files: j.Files, Target: j.target}); err != nil {
		a.finish(j, "failed", "无法发送文件清单："+err.Error())
		return false
	}
	if j.target == nil {
		a.pending(j, code)
	}
	c.SetDeadline(time.Now().Add(decisionTimeout + 10*time.Second))
	if !a.readReply(j, c, "ready") {
		return false
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if !j.active() {
		return false
	}
	wait, cancel := context.WithTimeout(j.ctx, 30*time.Second)
	j.State, j.upload, j.release = "ready", c, cancel
	context.AfterFunc(wait, func() {
		a.mu.Lock()
		waiting := j.upload != nil
		j.upload = nil
		a.mu.Unlock()
		if waiting {
			c.Close()
			a.finish(j, "failed", "等待本机读取文件超时，请重新选择文件")
			j.cancel()
		}
	})
	return true
}

func (a *app) claimUpload(id string) (*job, *tls.Conn) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, j := range a.jobs {
		if j.ID == id && j.State == "ready" && j.upload != nil {
			c := j.upload
			j.upload = nil
			j.release()
			return j, c
		}
	}
	return nil, nil
}

func (a *app) send(j *job, c *tls.Conn, parts *multipart.Reader, stopBody func()) {
	defer j.cancel()
	defer func() { j.sources = nil }()
	defer c.Close()
	// Never access the HTTP request after its handler has returned.
	interrupted := make(chan struct{})
	stop := context.AfterFunc(j.ctx, func() {
		c.NetConn().Close()
		if stopBody != nil {
			stopBody()
		}
		close(interrupted)
	})
	defer func() {
		if !stop() {
			<-interrupted
		}
	}()
	c.SetDeadline(time.Now().Add(idleTimeout))
	a.setState(j, "running")
	buf := make([]byte, 128<<10)
	for i, f := range j.Files {
		a.mu.Lock()
		j.Index = i
		a.mu.Unlock()
		if f.dir() {
			continue
		}
		var err error
		if ref, ok := j.sources[i]; ok {
			err = sendLocal(j, c, ref, f, buf)
		} else if parts != nil {
			err = sendPart(j, c, parts, f, buf)
		} else {
			err = errors.New("无法读取共享文件")
		}
		if err != nil {
			a.finish(j, "failed", "传输中断，请确认源文件仍可读取、对方未取消且网络正常。")
			return
		}
	}
	a.setState(j, "checking")
	c.SetDeadline(time.Now().Add(idleTimeout))
	if a.readReply(j, c, "done") {
		a.finish(j, "done", "")
	}
}

func sendPart(j *job, c stream, parts *multipart.Reader, f fileInfo, buf []byte) error {
	part, err := parts.NextRawPart()
	if err != nil {
		return err
	}
	if part.FormName() != "file" {
		return fmt.Errorf("缺少文件 %s", f.Name)
	}
	sum, err := copyData(j, c, c, part, f.Size, buf)
	if err != nil {
		return err
	}
	var extra [1]byte
	if n, err := part.Read(extra[:]); n != 0 || err != io.EOF {
		return errors.New("文件大小已变化，请重新选择文件")
	}
	_, err = c.Write(sum)
	return err
}

func sendLocal(j *job, c stream, ref localFile, f fileInfo, buf []byte) error {
	file, err := ref.open()
	if err != nil {
		return err
	}
	defer file.Close()
	sum, err := copyData(j, c, c, file, f.Size, buf)
	if err != nil {
		return err
	}
	s, err := file.Stat()
	if err != nil || s.Size() != ref.info.Size() || !s.ModTime().Equal(ref.info.ModTime()) {
		return errors.New("源文件已更改")
	}
	_, err = c.Write(sum)
	return err
}
