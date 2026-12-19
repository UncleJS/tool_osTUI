// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package net

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/UncleJS/tool_osTUI/internal/ui"
)

const (
	tcpListen = "0A"
	udpClose  = "07" // unconnected (bound) UDP socket
)

// ParseSockets parses one /proc/net/{tcp,tcp6,udp,udp6} file and keeps TCP
// LISTEN sockets, or UDP sockets that are bound but not connected.
func ParseSockets(b []byte, proto string) []Socket {
	udp := strings.HasPrefix(proto, "udp")
	var out []Socket
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || f[0] == "sl" {
			continue
		}
		st := f[3]
		if udp {
			if st != udpClose || !strings.HasSuffix(f[2], ":0000") {
				continue
			}
		} else if st != tcpListen {
			continue
		}
		hexAddr, hexPort, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		ip := hexIP(hexAddr)
		port, err := strconv.ParseUint(hexPort, 16, 16)
		if ip == nil || err != nil {
			continue
		}
		addr := ip.String()
		if ip.IsUnspecified() {
			addr = "*"
		}
		uid, _ := strconv.Atoi(f[7])
		inode, _ := strconv.ParseUint(f[9], 10, 64)
		out = append(out, Socket{Proto: proto, Addr: addr, Port: int(port), UID: uid, Inode: inode, Process: "-"})
	}
	return out
}

type owner struct {
	pid  int
	name string
}

// SocketCollector lists listening sockets and maps their inodes to owning
// processes via /proc/<pid>/fd. Without root only the user's own processes
// are visible; the rest stay "-". The fd scan only runs when a socket inode
// appears that was not seen before, so steady state costs four small reads.
type SocketCollector struct {
	ProcRoot   string               // default /proc
	LookupUser func(uid int) string // default os/user with numeric fallback
	// UID is the caller's effective uid (default os.Geteuid()). Sockets of
	// other uids are only looked up when it is 0, since their fd dirs are
	// unreadable otherwise; this avoids pointless scans.
	UID *int

	owners map[uint64]owner // inode → owner; pid 0 = looked for, not visible
	users  map[int]string
}

// NewSocketCollector returns a collector for the real /proc.
func NewSocketCollector() *SocketCollector { return &SocketCollector{} }

// Collect implements a Poller Fn.
func (c *SocketCollector) Collect(ctx context.Context) (Sockets, error) {
	if c.ProcRoot == "" {
		c.ProcRoot = "/proc"
	}
	if c.LookupUser == nil {
		c.LookupUser = lookupUser
	}
	if c.UID == nil {
		uid := os.Geteuid()
		c.UID = &uid
	}
	if c.owners == nil {
		c.owners = map[uint64]owner{}
		c.users = map[int]string{}
	}
	var list []Socket
	var firstErr error
	read := 0
	for _, proto := range []string{"tcp", "tcp6", "udp", "udp6"} {
		b, err := os.ReadFile(filepath.Join(c.ProcRoot, "net", proto))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		read++
		list = append(list, ParseSockets(b, proto)...)
	}
	if read == 0 {
		return Sockets{}, firstErr
	}

	live := make(map[uint64]bool, len(list))
	want := map[uint64]bool{}
	for _, s := range list {
		live[s.Inode] = true
		if _, ok := c.owners[s.Inode]; ok || s.Inode == 0 {
			continue
		}
		if *c.UID == 0 || s.UID == *c.UID {
			want[s.Inode] = true
		} else {
			c.owners[s.Inode] = owner{} // not visible without root
		}
	}
	for ino := range c.owners {
		if !live[ino] {
			delete(c.owners, ino)
		}
	}
	if len(want) > 0 {
		found := scanFDs(ctx, c.ProcRoot, want)
		complete := ctx.Err() == nil
		for ino := range want {
			// A cancelled scan did not look everywhere: cache only what
			// it found, so the rest is looked up again next time.
			if o, ok := found[ino]; ok || complete {
				c.owners[ino] = o // zero owner = not visible
			}
		}
	}

	out := Sockets{List: list}
	for i := range out.List {
		s := &out.List[i]
		if o := c.owners[s.Inode]; o.pid > 0 {
			s.PID, s.Process = o.pid, o.name
			out.Resolved++
		}
		u, ok := c.users[s.UID]
		if !ok {
			u = c.LookupUser(s.UID)
			c.users[s.UID] = u
		}
		s.User = u
	}
	sort.SliceStable(out.List, func(i, j int) bool {
		a, b := out.List[i], out.List[j]
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if a.Proto != b.Proto {
			return a.Proto < b.Proto
		}
		return a.Addr < b.Addr
	})
	return out, nil
}

// scanFDs walks /proc/*/fd looking for "socket:[inode]" links of the wanted
// inodes and stops once all are found. Unreadable fd dirs are skipped.
func scanFDs(ctx context.Context, procRoot string, want map[uint64]bool) map[uint64]owner {
	found := map[uint64]owner{}
	d, err := os.Open(procRoot)
	if err != nil {
		return found
	}
	names, _ := d.Readdirnames(-1)
	d.Close()
	for _, name := range names {
		if len(found) == len(want) || ctx.Err() != nil {
			break
		}
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		fdDir := filepath.Join(procRoot, name, "fd")
		fd, err := os.Open(fdDir)
		if err != nil {
			continue // other users' processes: permission denied
		}
		fds, _ := fd.Readdirnames(-1)
		fd.Close()
		comm := ""
		for _, f := range fds {
			l, err := os.Readlink(fdDir + "/" + f)
			if err != nil || !strings.HasPrefix(l, "socket:[") {
				continue
			}
			ino, err := strconv.ParseUint(strings.TrimSuffix(l[len("socket:["):], "]"), 10, 64)
			if err != nil || !want[ino] {
				continue
			}
			if _, dup := found[ino]; dup {
				continue
			}
			if comm == "" {
				comm = "-"
				if b, err := os.ReadFile(filepath.Join(procRoot, name, "comm")); err == nil {
					comm = ui.Sanitize(strings.TrimSpace(string(b)))
				}
			}
			found[ino] = owner{pid: pid, name: comm}
		}
	}
	return found
}

func lookupUser(uid int) string {
	id := strconv.Itoa(uid)
	if u, err := user.LookupId(id); err == nil && u.Username != "" {
		return u.Username
	}
	return id
}
