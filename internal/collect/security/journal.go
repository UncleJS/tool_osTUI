// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package security

import (
	"bufio"
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Journal command lines (also the execx.Fake keys in tests).
var (
	AVCArgs = []string{"_TRANSPORT=audit", "_AUDIT_TYPE=1400", "--since", "-24h", "-o", "json", "--no-pager",
		"--output-fields=MESSAGE,_COMM,_AUDIT_FIELD_SCONTEXT,_AUDIT_FIELD_TCONTEXT,_AUDIT_FIELD_TCLASS,_AUDIT_FIELD_PERMISSIVE,_AUDIT_FIELD_NAME,_AUDIT_FIELD_PATH"}
	// FailedPattern matches pam, sshd and su authentication failures. sshd's
	// "Invalid user X from H" is not matched: for a password attempt sshd
	// also logs "Failed password for invalid user X from H", which is
	// counted, so matching both would count one attempt twice.
	FailedPattern = `authentication failure;|Failed password for|FAILED SU`
	FailedArgs    = []string{"--since", "-24h", "-o", "json", "--no-pager", "--output-fields=MESSAGE,SYSLOG_IDENTIFIER,_COMM", "-g", FailedPattern}
)

// Keep is how many recent entries are kept per list.
const Keep = 10

// AVC is one SELinux denial.
type AVC struct {
	Time       time.Time
	Comm       string
	Perm       string // "{ read write }" contents
	SContext   string
	TContext   string
	TClass     string
	Target     string // name= or path=, if any
	Permissive bool
	Message    string
}

// FailedLogin is one authentication failure.
type FailedLogin struct {
	Time    time.Time
	Service string // sshd, gdm-password, sudo…
	User    string
	Source  string // remote host, or tty
	Message string
}

// jentry is one journalctl -o json record. Values may be strings, byte
// arrays (non-UTF-8) or arrays of strings (repeated fields).
type jentry map[string]json.RawMessage

// str returns field k with terminal control characters neutralised
// (ui.Sanitize): messages, user and host names in failed logins are chosen
// by whoever attempts the login, and the byte-array form carries raw bytes.
func (e jentry) str(k string) string { return ui.Sanitize(e.rawStr(k)) }

func (e jentry) rawStr(k string) string {
	raw, ok := e[k]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var bs []byte
	var nums []int
	if json.Unmarshal(raw, &nums) == nil {
		for _, n := range nums {
			bs = append(bs, byte(n))
		}
		return string(bs)
	}
	var ss []string
	if json.Unmarshal(raw, &ss) == nil && len(ss) > 0 {
		return ss[0]
	}
	return ""
}

func (e jentry) time() time.Time {
	us, err := strconv.ParseInt(e.str("__REALTIME_TIMESTAMP"), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.UnixMicro(us)
}

func parseJSONLines(b []byte, fn func(jentry)) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var e jentry
		if json.Unmarshal(line, &e) == nil {
			fn(e)
		}
	}
}

var (
	permRe  = regexp.MustCompile(`\{\s*([^}]*?)\s*\}`)
	kvRe    = regexp.MustCompile(`\b(comm|scontext|tcontext|tclass|name|path|permissive)=("[^"]*"|\S+)`)
	pamRe   = regexp.MustCompile(`pam_unix\(([^:)]+):auth\): authentication failure;(.*)`)
	pamKVRe = regexp.MustCompile(`\b(rhost|user|tty|ruser|logname)=(\S*)`)
	sshRe   = regexp.MustCompile(`Failed password for (?:invalid user )?(\S+) from (\S+)`)
	suRe    = regexp.MustCompile(`FAILED SU \(to (\S+)\) (\S+) on (\S+)`)
)

func unquote(s string) string { return strings.Trim(s, `"`) }

// ParseAVC parses journal JSON lines of AVC records into newest-first
// denials. It returns the total count and at most keep entries.
func ParseAVC(b []byte, keep int) (int, []AVC) {
	var all []AVC
	parseJSONLines(b, func(e jentry) {
		msg := e.str("MESSAGE")
		if msg != "" && !strings.Contains(msg, "denied") && !strings.Contains(msg, "granted") {
			return
		}
		if strings.Contains(msg, "granted") {
			return // auditallow records are not denials
		}
		a := AVC{
			Time: e.time(), Comm: e.str("_COMM"), SContext: e.str("_AUDIT_FIELD_SCONTEXT"),
			TContext: e.str("_AUDIT_FIELD_TCONTEXT"), TClass: e.str("_AUDIT_FIELD_TCLASS"),
			Permissive: e.str("_AUDIT_FIELD_PERMISSIVE") == "1", Message: msg,
		}
		a.Target = e.str("_AUDIT_FIELD_NAME")
		if a.Target == "" {
			a.Target = e.str("_AUDIT_FIELD_PATH")
		}
		if m := permRe.FindStringSubmatch(msg); m != nil {
			a.Perm = strings.Join(strings.Fields(m[1]), " ")
		}
		for _, kv := range kvRe.FindAllStringSubmatch(msg, -1) {
			v := unquote(kv[2])
			switch kv[1] {
			case "comm":
				if a.Comm == "" {
					a.Comm = v
				}
			case "scontext":
				if a.SContext == "" {
					a.SContext = v
				}
			case "tcontext":
				if a.TContext == "" {
					a.TContext = v
				}
			case "tclass":
				if a.TClass == "" {
					a.TClass = v
				}
			case "name", "path":
				if a.Target == "" {
					a.Target = v
				}
			case "permissive":
				a.Permissive = a.Permissive || v == "1"
			}
		}
		all = append(all, a)
	})
	return len(all), newest(all, keep, func(a AVC) time.Time { return a.Time })
}

// ParseFailed parses journal JSON lines matched by FailedPattern. pam_unix
// failures from sshd are skipped because sshd logs its own line for them.
func ParseFailed(b []byte, keep int) (int, []FailedLogin) {
	var all []FailedLogin
	parseJSONLines(b, func(e jentry) {
		msg := e.str("MESSAGE")
		f := FailedLogin{Time: e.time(), Message: msg, Service: cleanIdent(e.str("SYSLOG_IDENTIFIER"))}
		if f.Service == "" {
			f.Service = e.str("_COMM")
		}
		switch {
		case pamRe.MatchString(msg):
			m := pamRe.FindStringSubmatch(msg)
			if m[1] == "sshd" {
				return
			}
			f.Service = m[1]
			kv := map[string]string{}
			for _, p := range pamKVRe.FindAllStringSubmatch(m[2], -1) {
				kv[p[1]] = p[2]
			}
			f.User = kv["user"]
			if f.User == "" {
				f.User = kv["ruser"]
			}
			f.Source = kv["rhost"]
			if f.Source == "" {
				f.Source = kv["tty"]
			}
		case sshRe.MatchString(msg):
			m := sshRe.FindStringSubmatch(msg)
			f.Service, f.User, f.Source = "sshd", m[1], m[2]
		case suRe.MatchString(msg):
			m := suRe.FindStringSubmatch(msg)
			f.Service, f.User, f.Source = "su", m[1], m[3]
		default:
			return
		}
		all = append(all, f)
	})
	return len(all), newest(all, keep, func(f FailedLogin) time.Time { return f.Time })
}

// cleanIdent strips the odd brackets some PAM stacks leave ("gdm-password]").
func cleanIdent(s string) string { return strings.Trim(s, "[]: ") }

func newest[T any](all []T, keep int, at func(T) time.Time) []T {
	sort.SliceStable(all, func(i, j int) bool { return at(all[i]).After(at(all[j])) })
	if len(all) > keep {
		all = all[:keep]
	}
	return all
}

// journalDenied reports whether journalctl said it cannot see the system
// journal (the user is not in adm/wheel/systemd-journal).
func journalDenied(stderr []byte) bool {
	s := string(stderr)
	return strings.Contains(s, "not seeing messages from other users") ||
		strings.Contains(s, "insufficient permissions") ||
		strings.Contains(s, "No journal files were opened")
}
