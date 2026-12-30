package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strconv"
	"time"
)

const (
	frameLimit      = 16 << 20
	idleTimeout     = 45 * time.Second
	decisionTimeout = 2 * time.Minute
)

type request struct {
	Target   *destination `json:"target,omitempty"`
	Greeting greeting     `json:"device"`
	Type     string       `json:"type"`
	Files    []fileInfo   `json:"files,omitempty"`
}
type reply struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}
func newCertificate() (tls.Certificate, string, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(20, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, fingerprint(der), nil
}
func remoteID(c *tls.Conn) string {
	return fingerprint(c.ConnectionState().PeerCertificates[0].Raw)
}

// Both screens display the same code for this TLS session so people can
// compare it before accepting a transfer, including on first contact.
func sessionCode(c *tls.Conn) (string, error) {
	s := c.ConnectionState()
	data, err := s.ExportKeyingMaterial("EXPORTER-LanBeam-code-v1", nil, 4)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(data)%1000000), nil
}
func (a *app) dial(ctx context.Context, addr, pin string) (*tls.Conn, error) {
	ip, port, err := parseAddr(addr)
	if err != nil {
		return nil, err
	}
	if !a.local(ip) {
		return nil, errors.New("只能连接本机所在网段的设备")
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{a.cert},
		// Devices use per-installation self-signed certificates. Check the advertised
		// fingerprint here. Only the manual hello has no prior fingerprint.
		InsecureSkipVerify: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) != 1 || (pin != "" && fingerprint(s.PeerCertificates[0].Raw) != pin) {
				return errors.New("对方设备标识已变化，请刷新后重试")
			}
			return nil
		},
	}
	d := tls.Dialer{Config: cfg}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	return conn.(*tls.Conn), nil
}

func writeFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > frameLimit {
		return errors.New("传输清单过长，请分批发送")
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(b)))
	if _, err = w.Write(size[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}
func readFrame(r io.Reader, v any) error {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > frameLimit {
		return errors.New("无效的数据帧")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func (a *app) serveLAN(l net.Listener) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{a.cert}, ClientAuth: tls.RequireAnyClientCert}
	context.AfterFunc(a.ctx, func() { l.Close() })
	for {
		raw, err := l.Accept()
		if err != nil {
			return
		}
		ip := raw.RemoteAddr().(*net.TCPAddr).IP
		if !a.local(ip) {
			raw.Close()
			continue
		}
		select {
		case a.incoming <- struct{}{}:
			a.workers.Add(1)
			go func() {
				defer a.workers.Done()
				defer func() { <-a.incoming }()
				c := tls.Server(raw, cfg)
				defer c.Close()
				defer context.AfterFunc(a.ctx, func() { raw.Close() })()
				c.SetDeadline(time.Now().Add(8 * time.Second))
				if err := c.HandshakeContext(a.ctx); err != nil {
					return
				}
				var r request
				if err := readFrame(c, &r); err != nil || !r.Greeting.valid() || r.Greeting.ID != remoteID(c) {
					return
				}
				g := r.Greeting
				p := peer{ID: g.ID, Name: g.Name, OS: g.OS, Version: g.Version, Addr: formatAddr(ip.String(), g.Port)}
				switch r.Type {
				case "hello":
					a.remember(g, ip, true)
					writeFrame(c, a.identity())
				case "pair", "pair-both", "folders", "shared", "pull", "offer", "deliver":
					if g.ID == a.id {
						return
					}
					a.remember(g, ip, false)
					switch r.Type {
					case "pair":
						a.incomingPair(c, p)
					case "pair-both":
						a.exchangePair(c, p, true)
					case "shared":
						writeFrame(c, a.sharedFiles(p.ID, r.Target))
					case "pull":
						a.serveDownload(c, p, r.Target, r.Files)
					case "folders":
						writeFrame(c, a.listFolders(p.ID, r.Target))
					default:
						a.receive(c, p, r.Files, r.Target)
					}
				}
			}()
		default:
			raw.Close()
		}
	}
}
