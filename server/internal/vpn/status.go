package vpn

import (
	"bufio"
	"bytes"
	"errors"
	"os/exec"
	"strings"
)

// parseStatus reads the output of "windscribe-cli status", one "Label: value" line per item.
//
// Current CLI (2.x):
//
//	Connection:  Connected to <city>[ (checking the connection)]
//	             | Connecting to <city> | Disconnecting | Disconnected | Error: <reason>
//	Protocol:    <protocol>:<port>
//	IP:          <ip> (VPN) | <ip> (public)
//	Firewall:    On | Off | Always On
//
// Older CLI: "Connect state: Connected: <location>", "VPN IP", "Public IP" and "Firewall state".
//
// sawConnection reports whether the output had a connection line at all; without one the state
// stays "Disconnected" (the CLI omits it while logged out).
func parseStatus(out []byte) (st Status, sawConnection bool) {
	st = Status{Installed: true, State: "Disconnected"}

	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		key, val, ok := strings.Cut(strings.TrimSpace(scanner.Text()), ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)

		switch strings.ToLower(strings.TrimSpace(key)) {
		case "connection":
			sawConnection = true
			applyConnection(&st, val)
		case "connect state":
			sawConnection = true
			applyLegacyConnectState(&st, val)
		case "ip", "vpn ip":
			st.IP = trimParenSuffix(val)
		case "public ip":
			if st.IP == "" {
				st.IP = val
			}
		case "protocol":
			st.Protocol = val
		case "firewall", "firewall state":
			st.Firewall = val
		}
	}
	return st, sawConnection
}

// applyConnection applies a current-CLI "Connection" value.
func applyConnection(st *Status, val string) {
	lower := strings.ToLower(val)
	switch {
	case strings.HasPrefix(lower, "connected"):
		st.Connected = true
		st.State = "Connected"
		st.Location = trimParenSuffix(trimPrefixFold(val, "connected to"))
	case strings.HasPrefix(lower, "connecting"):
		st.State = "Connecting"
		st.Location = trimParenSuffix(trimPrefixFold(val, "connecting to"))
	case strings.HasPrefix(lower, "disconnecting"):
		st.State = "Disconnecting"
	case strings.HasPrefix(lower, "error"):
		st.State = "Error"
		st.Error = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(val[len("error"):]), ":"))
	default:
		st.State = "Disconnected"
	}
}

// applyLegacyConnectState applies an older-CLI "Connect state" value such as "Connected: Miami".
func applyLegacyConnectState(st *Status, val string) {
	lower := strings.ToLower(val)
	switch {
	case strings.HasPrefix(lower, "connected"):
		st.Connected = true
		st.State = "Connected"
		if _, loc, ok := strings.Cut(val, ":"); ok {
			st.Location = strings.TrimSpace(loc)
		}
	case strings.HasPrefix(lower, "disconnecting"): // before "connecting", which it contains
		st.State = "Disconnecting"
	case strings.Contains(lower, "connecting") || strings.Contains(lower, "progress"):
		st.State = "Connecting"
	default:
		st.State = "Disconnected"
	}
}

// trimPrefixFold removes prefix from s ignoring case, then trims spaces.
func trimPrefixFold(s, prefix string) string {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		s = s[len(prefix):]
	}
	return strings.TrimSpace(s)
}

// trimParenSuffix drops a trailing " (...)" note, as in "203.0.113.7 (VPN)" or
// "Miami (checking the connection)".
func trimParenSuffix(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, " ("); i >= 0 && strings.HasSuffix(s, ")") {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

// cliError describes a failed windscribe-cli run with the first line it printed: on stdout, or on
// stderr when stdout has nothing.
func cliError(err error, out []byte) string {
	detail := firstLine(out)
	var exitErr *exec.ExitError
	if detail == "" && errors.As(err, &exitErr) {
		detail = firstLine(exitErr.Stderr)
	}
	if detail != "" {
		return err.Error() + ": " + detail
	}
	return err.Error()
}

func firstLine(b []byte) string {
	first, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(first)
}
