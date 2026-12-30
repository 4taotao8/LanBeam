package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

func truncate(s string, n int) string {
	for len(s) > n {
		_, w := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-w]
	}
	return s
}

// Treat paths, drive prefixes and special Windows device names as plain names.
func safeName(name string) string {
	s := cleanName(strings.ReplaceAll(name, `\`, "/"))
	s = s[strings.LastIndex(s, "/")+1:]
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, s)
	s = strings.TrimRight(s, " .")
	if s == "" {
		return "未命名文件"
	}
	device := strings.TrimSpace(strings.ToUpper(strings.SplitN(s, ".", 2)[0]))
	if device == "CON" || device == "PRN" || device == "AUX" || device == "NUL" || device == "CONOUT$" || device == "CONIN$" ||
		((strings.HasPrefix(device, "COM") || strings.HasPrefix(device, "LPT")) && len([]rune(device)) == 4 && strings.ContainsAny(device[3:], "0123456789¹²³")) {
		s = "_" + s
	}
	ext := filepath.Ext(s)
	if len(ext) > 48 {
		ext = ""
	}
	return strings.TrimRight(truncate(strings.TrimSuffix(s, ext), 230-len(ext))+ext, " .")
}

func commitFile(root *os.Root, temp, name string) (string, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 0; i < 10000; i++ {
		candidate := name
		if i > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		err := publish(root, temp, candidate)
		if err == nil {
			return candidate, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("同名文件过多，请更换接收目录")
}

type stream interface {
	io.ReadWriter
	SetDeadline(time.Time) error
}

// A single reusable buffer bounds memory even with multi-gigabyte files.
func copyData(j *job, conn stream, dst io.Writer, src io.Reader, n int64, buf []byte) ([]byte, error) {
	digest := sha256.New()
	next := time.Time{}
	for n > 0 {
		if err := j.ctx.Err(); err != nil {
			return nil, err
		}
		if now := time.Now(); now.After(next) {
			conn.SetDeadline(now.Add(idleTimeout))
			next = now.Add(2 * time.Second)
		}
		size := int(min(n, int64(len(buf))))
		if _, err := io.ReadFull(src, buf[:size]); err != nil {
			return nil, err
		}
		if _, err := dst.Write(buf[:size]); err != nil {
			return nil, err
		}
		digest.Write(buf[:size])
		j.bytes.Add(int64(size))
		n -= int64(size)
	}
	return digest.Sum(nil), nil
}

func saveFile(j *job, root *os.Root, c stream, f fileInfo, buf []byte) (string, error) {
	tmpName := ".lanbeam-" + randomID() + ".part"
	tmp, err := root.OpenFile(tmpName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer root.Remove(tmpName)
	defer tmp.Close()
	sum, err := copyData(j, c, tmp, c, f.Size, buf)
	if err != nil {
		return "", err
	}
	var expected [sha256.Size]byte
	if _, err := io.ReadFull(c, expected[:]); err != nil {
		return "", err
	}
	if subtle.ConstantTimeCompare(expected[:], sum) != 1 {
		return "", errors.New("文件校验失败，已丢弃未完成的文件")
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := j.ctx.Err(); err != nil {
		return "", err
	}
	return commitFile(root, tmpName, f.Name)
}

// Folder entries end in "/" and precede their children. The receiver
// reconstructs every parent from directories it created for this batch.
func (f fileInfo) dir() bool { return strings.HasSuffix(f.Name, "/") }

func validateManifest(files []fileInfo) (int64, error) {
	if len(files) == 0 || len(files) > maxFiles {
		return 0, fmt.Errorf("请一次选择 1 到 %d 个文件或目录", maxFiles)
	}
	var total int64
	dirs := map[string]bool{".": true}
	length := 0
	for _, f := range files {
		name := strings.TrimSuffix(f.Name, "/")
		length += len(f.Name)
		if len(name) > 2048 || length > 6<<20 || name == "." || !fs.ValidPath(name) || strings.Contains(name, `\`) || !dirs[path.Dir(name)] || strings.Count(name, "/") > 100 || f.Size < 0 || f.Size > 1<<60-total {
			return 0, errors.New("文件清单包含无效、缺少父目录或过长的路径")
		}
		if f.dir() {
			if f.Size != 0 {
				return 0, errors.New("目录大小无效")
			}
			dirs[name] = true
		}
		total += f.Size
	}
	return total, nil
}

type receiveTree struct {
	root *os.Root
	dirs map[string]string
}

func (t *receiveTree) save(j *job, c stream, f fileInfo, buf []byte) (string, error) {
	if err := j.ctx.Err(); err != nil {
		return "", err
	}
	key := strings.TrimSuffix(f.Name, "/")
	parent := t.dirs[path.Dir(key)]
	dir := t.root
	if parent != "" {
		d, err := t.root.OpenRoot(parent)
		if err != nil {
			return "", err
		}
		defer d.Close()
		dir = d
	}
	leaf := safeName(path.Base(key))
	if f.dir() {
		for n := 0; n < 10000; n++ {
			name := leaf
			if n > 0 {
				name = fmt.Sprintf("%s (%d)", leaf, n)
			}
			err := dir.Mkdir(name, 0700)
			if errors.Is(err, os.ErrExist) {
				continue
			}
			if err != nil {
				return "", err
			}
			t.dirs[key] = filepath.Join(parent, name)
			return filepath.ToSlash(t.dirs[key]) + "/", nil
		}
		return "", errors.New("同名文件夹过多")
	}
	name, err := saveFile(j, dir, c, fileInfo{leaf, f.Size}, buf)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join(parent, name)), nil
}
