// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package net

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	stdnet "net"
)

// Counters are the byte counters of one interface from /proc/net/dev.
type Counters struct{ Rx, Tx uint64 }

// ParseNetDev parses /proc/net/dev into counters, keeping file order.
func ParseNetDev(b []byte) (names []string, c map[string]Counters) {
	c = map[string]Counters{}
	for _, line := range bytes.Split(b, []byte("\n")) {
		name, rest, ok := bytes.Cut(line, []byte(":"))
		if !ok {
			continue
		}
		n := string(bytes.TrimSpace(name))
		f := bytes.Fields(rest)
		if n == "" || len(f) < 9 || bytes.Contains(name, []byte("|")) {
			continue
		}
		rx, err1 := strconv.ParseUint(string(f[0]), 10, 64)
		tx, err2 := strconv.ParseUint(string(f[8]), 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		names = append(names, n)
		c[n] = Counters{rx, tx}
	}
	return names, c
}

// Rate returns bytes/s between two counter values; a reset gives 0.
func Rate(prev, cur uint64, elapsed float64) float64 {
	if cur < prev || elapsed <= 0 {
		return 0
	}
	return float64(cur-prev) / elapsed
}

// IfaceInfo is interface metadata (link state and addresses).
type IfaceInfo struct {
	Name          string
	Up, Running   bool
	MTU           int
	MAC           string
	V4, V6        []string
	Loopback, P2P bool
}

// ListIfaces reads interface metadata via the stdlib (netlink).
func ListIfaces() ([]IfaceInfo, error) {
	ifs, err := stdnet.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]IfaceInfo, 0, len(ifs))
	for _, ifc := range ifs {
		info := IfaceInfo{
			Name: ifc.Name, MTU: ifc.MTU, MAC: ifc.HardwareAddr.String(),
			Up: ifc.Flags&stdnet.FlagUp != 0, Running: ifc.Flags&stdnet.FlagRunning != 0,
			Loopback: ifc.Flags&stdnet.FlagLoopback != 0, P2P: ifc.Flags&stdnet.FlagPointToPoint != 0,
		}
		if addrs, err := ifc.Addrs(); err == nil {
			for _, a := range addrs {
				ipn, ok := a.(*stdnet.IPNet)
				if !ok {
					continue
				}
				if ipn.IP.To4() != nil {
					info.V4 = append(info.V4, ipn.String())
				} else {
					info.V6 = append(info.V6, ipn.String())
				}
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// State turns link flags into "up", "no-carrier" or "down".
func (i IfaceInfo) State() string {
	switch {
	case i.Up && i.Running:
		return "up"
	case i.Up:
		return "no-carrier"
	}
	return "down"
}

var virtualPrefixes = []string{"lo", "veth", "podman", "cni", "docker", "br-", "virbr", "vnet", "tun", "tap", "wg", "vxlan", "flannel", "dummy"}

// IsVirtual reports whether an interface is virtual: sysfs places those
// under /devices/virtual/; name prefixes are the fallback.
func IsVirtual(sysRoot, name string) bool {
	if l, err := os.Readlink(filepath.Join(sysRoot, "class", "net", name)); err == nil {
		return strings.Contains(l, "/virtual/")
	}
	for _, p := range virtualPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// Route is one default route.
type Route struct {
	Iface   string
	Gateway string
	Metric  int
	V6      bool
}

const (
	rtfUp     = 0x0001
	rtfReject = 0x0200
)

// DefaultRoutes parses /proc/net/route and /proc/net/ipv6_route for usable
// default routes, best (lowest metric) first.
func DefaultRoutes(procRoot string) (v4, v6 []Route) {
	if b, err := os.ReadFile(filepath.Join(procRoot, "net", "route")); err == nil {
		v4 = parseRoute4(b)
	}
	if b, err := os.ReadFile(filepath.Join(procRoot, "net", "ipv6_route")); err == nil {
		v6 = parseRoute6(b)
	}
	return v4, v6
}

func parseRoute4(b []byte) []Route {
	var out []Route
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[0] == "Iface" || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, _ := strconv.ParseUint(f[3], 16, 32)
		if flags&rtfUp == 0 || flags&rtfReject != 0 {
			continue
		}
		metric, _ := strconv.Atoi(f[6])
		gw := ""
		if ip := hexIP(f[2]); ip != nil && !ip.IsUnspecified() {
			gw = ip.String()
		}
		out = append(out, Route{Iface: f[0], Gateway: gw, Metric: metric})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Metric < out[j].Metric })
	return out
}

func parseRoute6(b []byte) []Route {
	var out []Route
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || f[0] != strings.Repeat("0", 32) || f[1] != "00" || f[9] == "lo" {
			continue
		}
		flags, _ := strconv.ParseUint(f[8], 16, 32)
		if flags&rtfUp == 0 || flags&rtfReject != 0 {
			continue
		}
		metric, _ := strconv.ParseUint(f[5], 16, 32)
		gw := ""
		if raw, err := hex.DecodeString(f[4]); err == nil && len(raw) == 16 {
			if ip := stdnet.IP(raw); !ip.IsUnspecified() {
				gw = ip.String()
			}
		}
		out = append(out, Route{Iface: f[9], Gateway: gw, Metric: int(metric), V6: true})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Metric < out[j].Metric })
	return out
}

// hexIP decodes the little-endian hex IPv4 (8 chars) or IPv6 (32 chars, four
// host-order 32-bit words) used in /proc/net files.
func hexIP(s string) stdnet.IP {
	raw, err := hex.DecodeString(s)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil
	}
	ip := make(stdnet.IP, len(raw))
	for w := 0; w < len(raw); w += 4 {
		ip[w], ip[w+1], ip[w+2], ip[w+3] = raw[w+3], raw[w+2], raw[w+1], raw[w]
	}
	return ip
}

// Sampler computes interface rates from /proc/net/dev deltas. It is used
// from one goroutine at a time.
type Sampler struct {
	ProcRoot  string                      // default /proc
	SysRoot   string                      // default /sys
	List      func() ([]IfaceInfo, error) // default ListIfaces
	MetaEvery time.Duration               // metadata refresh, default 5s

	prev   map[string]Counters
	prevAt time.Time
	hist   map[string]*[2][]float64
	totRx  []float64
	totTx  []float64
	meta   map[string]IfaceInfo
	virt   map[string]bool
	metaAt time.Time
}

// NewSampler returns a sampler reading the real /proc and /sys.
func NewSampler() *Sampler { return &Sampler{} }

// Sample implements a Poller Fn.
func (s *Sampler) Sample(context.Context) (Snapshot, error) { return s.collect(time.Now()) }

func (s *Sampler) init() {
	if s.ProcRoot == "" {
		s.ProcRoot = "/proc"
	}
	if s.SysRoot == "" {
		s.SysRoot = "/sys"
	}
	if s.List == nil {
		s.List = ListIfaces
	}
	if s.MetaEvery <= 0 {
		s.MetaEvery = 5 * time.Second
	}
	if s.hist == nil {
		s.hist = map[string]*[2][]float64{}
		s.virt = map[string]bool{}
	}
}

func pushHist(h []float64, v float64) []float64 {
	h = append(h, v)
	if len(h) > HistoryLen {
		h = h[len(h)-HistoryLen:]
	}
	return h
}

func (s *Sampler) collect(now time.Time) (Snapshot, error) {
	s.init()
	b, err := os.ReadFile(filepath.Join(s.ProcRoot, "net", "dev"))
	if err != nil {
		return Snapshot{}, err
	}
	names, cur := ParseNetDev(b)

	changed := false // a new interface appeared
	for _, n := range names {
		if _, ok := s.meta[n]; !ok {
			changed = true
		}
	}
	if changed || now.Sub(s.metaAt) >= s.MetaEvery || s.meta == nil {
		if list, err := s.List(); err == nil {
			s.meta = make(map[string]IfaceInfo, len(list))
			for _, i := range list {
				s.meta[i.Name] = i
			}
			s.metaAt = now
		} else if s.meta == nil {
			s.meta = map[string]IfaceInfo{}
		}
	}

	have := s.prev != nil
	elapsed := now.Sub(s.prevAt).Seconds()
	snap := Snapshot{At: now}
	var totRx, totTx float64
	for _, n := range names {
		v, ok := s.virt[n]
		if !ok {
			v = IsVirtual(s.SysRoot, n)
			if m, ok := s.meta[n]; ok && m.Loopback {
				v = true
			}
			s.virt[n] = v
		}
		ifc := Iface{Name: n, State: "down", Virtual: v, RxBytes: cur[n].Rx, TxBytes: cur[n].Tx}
		if m, ok := s.meta[n]; ok {
			ifc.State, ifc.MTU, ifc.MAC = m.State(), m.MTU, m.MAC
			ifc.V4, ifc.V6 = m.V4, m.V6
		}
		h := s.hist[n]
		if h == nil {
			h = &[2][]float64{}
			s.hist[n] = h
		}
		if p, ok := s.prev[n]; ok && have {
			ifc.RxRate = Rate(p.Rx, cur[n].Rx, elapsed)
			ifc.TxRate = Rate(p.Tx, cur[n].Tx, elapsed)
			h[0], h[1] = pushHist(h[0], ifc.RxRate), pushHist(h[1], ifc.TxRate)
		}
		ifc.RxHist, ifc.TxHist = append([]float64(nil), h[0]...), append([]float64(nil), h[1]...)
		if !v {
			totRx += ifc.RxRate
			totTx += ifc.TxRate
		}
		snap.Ifaces = append(snap.Ifaces, ifc)
	}
	for n := range s.hist {
		if _, ok := cur[n]; !ok {
			delete(s.hist, n)
			delete(s.virt, n)
		}
	}
	if have {
		s.totRx, s.totTx = pushHist(s.totRx, totRx), pushHist(s.totTx, totTx)
	}
	snap.RxRate, snap.TxRate = totRx, totTx
	snap.RxHist, snap.TxHist = append([]float64(nil), s.totRx...), append([]float64(nil), s.totTx...)
	sort.SliceStable(snap.Ifaces, func(i, j int) bool {
		a, b := snap.Ifaces[i], snap.Ifaces[j]
		if a.Virtual != b.Virtual {
			return !a.Virtual
		}
		return a.Name < b.Name
	})

	v4, v6 := DefaultRoutes(s.ProcRoot)
	snap.Primary, snap.Gateway, snap.PrimaryIP = primary(v4, v6, snap.Ifaces)
	s.prev, s.prevAt = cur, now
	return snap, nil
}

// primary picks the best default route's interface and its first address.
func primary(v4, v6 []Route, ifs []Iface) (name, gw, ip string) {
	var r *Route
	if len(v4) > 0 {
		r = &v4[0]
	} else if len(v6) > 0 {
		r = &v6[0]
	}
	if r == nil {
		// No default route: fall back to the first physical interface that is up.
		for _, i := range ifs {
			if !i.Virtual && i.Up() && (len(i.V4) > 0 || len(i.V6) > 0) {
				return i.Name, "", firstIP(i)
			}
		}
		return "", "", ""
	}
	for _, i := range ifs {
		if i.Name == r.Iface {
			return r.Iface, r.Gateway, firstIP(i)
		}
	}
	return r.Iface, r.Gateway, ""
}

func firstIP(i Iface) string {
	for _, l := range [][]string{i.V4, i.V6} {
		for _, a := range l {
			ip, _, _ := strings.Cut(a, "/")
			if !strings.HasPrefix(ip, "fe80:") {
				return ip
			}
		}
	}
	if len(i.V6) > 0 {
		ip, _, _ := strings.Cut(i.V6[0], "/")
		return ip
	}
	return ""
}
