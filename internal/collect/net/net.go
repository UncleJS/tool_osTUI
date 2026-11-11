// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package net collects network interfaces with rx/tx rates, listening
// sockets with their owners (where visible without root) and an online
// check (default route + DNS).
//
// Three schedules run independently: interface rates on the fast interval
// (Key), sockets every SocketsEvery (SocketsKey) and the online check every
// OnlineEvery (OnlineKey).
package net

import "time"

// Store keys.
const (
	Key        = "net"
	SocketsKey = "net.sockets"
	OnlineKey  = "net.online"
)

// HistoryLen is how many rate samples are kept per interface.
const HistoryLen = 120

// Iface is one network interface.
type Iface struct {
	Name    string
	State   string // "up", "no-carrier" or "down"
	MTU     int
	MAC     string
	V4, V6  []string // CIDR notation
	Virtual bool     // lo, veth, bridges, tun/wg, podman … (not in totals)

	RxBytes, TxBytes uint64  // counters
	RxRate, TxRate   float64 // bytes/s
	RxHist, TxHist   []float64
}

// Up reports whether the interface is up with a carrier.
func (i Iface) Up() bool { return i.State == "up" }

// Snapshot is one interface sample.
type Snapshot struct {
	Ifaces         []Iface // physical first, then virtual; each by name
	RxRate, TxRate float64 // sum over non-virtual interfaces
	RxHist, TxHist []float64
	Primary        string // interface of the preferred default route
	PrimaryIP      string // its first IPv4 (else IPv6) address, no prefix
	Gateway        string
	At             time.Time
}

// Socket is one listening TCP socket or bound, unconnected UDP socket.
type Socket struct {
	Proto   string // tcp, tcp6, udp, udp6
	Addr    string // local IP, "*" for the wildcard address
	Port    int
	UID     int
	User    string
	Inode   uint64
	PID     int    // 0 when not visible (other users' processes need root)
	Process string // "-" when not visible
}

// Sockets is one socket sample.
type Sockets struct {
	List     []Socket // by port, then proto, then address
	Resolved int      // sockets with a known owner process
}

// Online status values.
const (
	StatusOnline  = "online"
	StatusDNS     = "DNS failing"
	StatusNoRoute = "no route"
)

// Online is the result of one connectivity check.
type Online struct {
	Status   string
	Route4   bool
	Route6   bool
	Iface    string // default route interface
	Gateway  string
	Host     string // name that was resolved
	DNSOK    bool
	Latency  time.Duration // DNS resolve time
	DNSError string
	Checked  time.Time
}
