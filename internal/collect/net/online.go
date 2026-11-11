// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package net

import (
	"context"
	"time"

	stdnet "net"
)

// DefaultHost is resolved by the online check.
const DefaultHost = "fedoraproject.org"

// Checker reports connectivity: a default route plus a DNS lookup.
type Checker struct {
	ProcRoot string        // default /proc
	Host     string        // default DefaultHost
	Timeout  time.Duration // DNS timeout, default 3s
	// Lookup resolves a host; default net.DefaultResolver.LookupHost.
	Lookup func(ctx context.Context, host string) ([]string, error)
	Now    func() time.Time
}

// NewChecker returns a checker with the defaults.
func NewChecker() *Checker { return &Checker{} }

// Check implements a Poller Fn. Failures are reported in Online.Status, so
// the error is always nil.
func (c *Checker) Check(ctx context.Context) (Online, error) {
	if c.ProcRoot == "" {
		c.ProcRoot = "/proc"
	}
	if c.Host == "" {
		c.Host = DefaultHost
	}
	if c.Timeout <= 0 {
		c.Timeout = 3 * time.Second
	}
	if c.Lookup == nil {
		c.Lookup = stdnet.DefaultResolver.LookupHost
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	v4, v6 := DefaultRoutes(c.ProcRoot)
	o := Online{Route4: len(v4) > 0, Route6: len(v6) > 0, Host: c.Host, Checked: c.Now()}
	if len(v4) > 0 {
		o.Iface, o.Gateway = v4[0].Iface, v4[0].Gateway
	} else if len(v6) > 0 {
		o.Iface, o.Gateway = v6[0].Iface, v6[0].Gateway
	}

	// One retry: the first lookup after start-up (or after resume) can miss
	// the timeout while many collectors start at once.
	var addrs []string
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		dctx, cancel := context.WithTimeout(ctx, c.Timeout)
		start := time.Now()
		addrs, err = c.Lookup(dctx, c.Host)
		o.Latency = time.Since(start)
		cancel()
		if (err == nil && len(addrs) > 0) || ctx.Err() != nil {
			break
		}
	}
	switch {
	case err != nil:
		o.DNSError = err.Error()
	case len(addrs) == 0:
		o.DNSError = "no addresses"
	default:
		o.DNSOK = true
	}
	o.Status = Classify(o.Route4 || o.Route6, o.DNSOK)
	return o, nil
}

// Classify maps route/DNS results to a status. A working DNS lookup counts
// as online even without a visible default route (policy routing, VPNs).
func Classify(route, dns bool) string {
	switch {
	case dns:
		return StatusOnline
	case route:
		return StatusDNS
	}
	return StatusNoRoute
}
