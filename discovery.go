package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

type greeting struct {
	Version  int    `json:"version,omitempty"`
	Protocol string `json:"protocol"`
	ID       string `json:"id"`
	Port     int    `json:"port"`
	Name     string `json:"name"`
	OS       string `json:"os"`
	Query    bool   `json:"query,omitempty"`
}

func (g greeting) valid() bool {
	_, err := hex.DecodeString(g.ID)
	return g.Protocol == protocol && len(g.ID) == 64 && err == nil && validName(g.Name) &&
		(g.OS == "linux" || g.OS == "windows") && g.Port >= 1024 && g.Port <= 65535
}
func formatAddr(ip string, port int) string {
	if port == defaultPort {
		return ip
	}
	return net.JoinHostPort(ip, strconv.Itoa(port))
}
func parseAddr(addr string) (net.IP, int, error) {
	host, raw, hasPort := strings.Cut(strings.TrimSpace(addr), ":")
	ip := net.ParseIP(host).To4()
	port := defaultPort
	if hasPort {
		port, _ = strconv.Atoi(raw)
	}
	if ip == nil || port < 1024 || port > 65535 {
		return nil, 0, errors.New("请输入正确的 IPv4 地址，可带端口号")
	}
	return ip, port, nil
}

type network struct {
	nic    net.Interface
	subnet *net.IPNet
}

func (a *app) updateNetworks() []network {
	var list []network
	interfaces, _ := net.Interfaces()
	for _, nic := range interfaces {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := nic.Addrs()
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil {
				continue
			}
			ipnet.IP = ipnet.IP.To4()
			list = append(list, network{nic, ipnet})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].subnet.IP.IsPrivate() && !list[j].subnet.IP.IsPrivate() })
	a.mu.Lock()
	a.nets = nil
	a.ips = nil
	for _, n := range list {
		a.nets = append(a.nets, n.subnet)
		a.ips = append(a.ips, n.subnet.IP.String())
	}
	a.mu.Unlock()
	return list
}
func (a *app) local(ip net.IP) bool {
	if ip.To4() == nil || ip.IsMulticast() || ip.IsUnspecified() || ip.Equal(net.IPv4bcast) {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, n := range a.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (a *app) remember(g greeting, ip net.IP, manual bool) bool {
	if !g.valid() || g.ID == a.id || !a.local(ip) {
		return false
	}
	p := peer{Version: g.Version, ID: g.ID, Name: g.Name, OS: g.OS, Addr: formatAddr(ip.String(), g.Port), seen: time.Now(), manual: manual}
	a.mu.Lock()
	defer a.mu.Unlock()
	old, exists := a.peers[p.ID]
	if !exists && len(a.peers) >= 128 {
		return false
	}
	if exists && !manual {
		if old.manual && old.Addr != p.Addr && time.Since(old.seen) < 6*time.Second {
			return false
		}
		p.manual = old.manual
		if p.Addr != old.Addr && time.Since(old.seen) < 5*time.Second {
			return false
		}
	}
	a.peers[p.ID] = p
	return !exists
}

func (a *app) search() {
	select {
	case a.refresh <- struct{}{}:
	default:
	}
}

var group = &net.UDPAddr{IP: net.IPv4(239, 255, 47, 83), Port: defaultPort}

// Listen for this app's beacons only. No polling of other LAN addresses.
func (a *app) listenBeacons(c *net.UDPConn) {
	var buf [1024]byte
	for {
		n, src, err := c.ReadFromUDP(buf[:])
		if err != nil {
			return
		}
		var g greeting
		if json.Unmarshal(buf[:n], &g) != nil || !g.valid() || g.ID == a.id || !a.local(src.IP) {
			continue
		}
		fresh := a.remember(g, src.IP, false)
		if fresh || g.Query {
			resp, _ := json.Marshal(a.identity())
			c.WriteToUDP(resp, &net.UDPAddr{IP: src.IP, Port: defaultPort})
		}
	}
}
func broadcastIP(n *net.IPNet) net.IP {
	ip := append(net.IP(nil), n.IP.To4()...)
	for i := range ip {
		ip[i] |= ^n.Mask[i]
	}
	return ip
}

func (a *app) discover() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var sockets []*net.UDPConn
	var last string
	closeAll := func() {
		for _, s := range sockets {
			s.Close()
		}
		sockets = nil
	}
	defer closeAll()
	query := true
	for {
		networks := a.updateNetworks()
		var key string
		for _, n := range networks {
			key += n.nic.Name + n.subnet.String()
		}
		if last != key || len(sockets) == 0 {
			closeAll()
			last = key
			for _, n := range networks {
				if c, err := net.ListenMulticastUDP("udp4", &n.nic, group); err == nil {
					sockets = append(sockets, c)
					go a.listenBeacons(c)
				}
			}
			if len(sockets) == 0 {
				if c, err := net.ListenUDP("udp4", &net.UDPAddr{Port: defaultPort}); err == nil {
					sockets = append(sockets, c)
					go a.listenBeacons(c)
				}
			}
			a.mu.Lock()
			a.discovery = len(sockets) > 0 && len(networks) > 0
			a.mu.Unlock()
			query = true
		}
		g := a.identity()
		g.Query = query
		b, _ := json.Marshal(g)
		for _, n := range networks {
			c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: n.subnet.IP})
			if err != nil {
				continue
			}
			if ones, _ := n.subnet.Mask.Size(); ones < 31 && n.nic.Flags&net.FlagBroadcast != 0 {
				c.WriteToUDP(b, &net.UDPAddr{IP: broadcastIP(n.subnet), Port: defaultPort})
			}
			c.WriteToUDP(b, group)
			c.Close()
		}
		a.checkManualPeers()
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
			query = false
		case <-a.refresh:
			query = true
		}
	}
}

func (a *app) checkManualPeers() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.peers {
		if !p.manual || time.Since(p.seen) < 12*time.Second {
			continue
		}
		select {
		case a.manualCheck <- struct{}{}:
			go func() { defer func() { <-a.manualCheck }(); a.addPeer(a.ctx, p.Addr, p.ID) }()
		default:
			return
		}
	}
}

func (a *app) addPeer(ctx context.Context, addr, pin string) (string, error) {
	c, err := a.dial(ctx, addr, pin)
	if err != nil {
		return "", fmt.Errorf("无法连接设备：%w", err)
	}
	defer c.Close()
	if err := writeFrame(c, request{Greeting: a.identity(), Type: "hello"}); err != nil {
		return "", err
	}
	var g greeting
	if err := readFrame(c, &g); err != nil || !g.valid() || g.ID != remoteID(c) {
		return "", errors.New("对方没有正确响应，请检查地址和轻传版本")
	}
	if g.ID == a.id {
		return "", errors.New("这是本机地址，请输入另一台电脑的地址")
	}
	ip, port, _ := parseAddr(addr)
	g.Port = port
	a.remember(g, ip, true)
	return g.ID, nil
}
