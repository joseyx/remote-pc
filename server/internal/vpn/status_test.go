package vpn

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseStatus(t *testing.T) {
	tests := []struct {
		name          string
		out           string
		want          Status
		sawConnection bool
	}{
		{
			name: "current CLI connected (CRLF output)",
			out: "Login:       Logged in\r\n" +
				"Connection:  Connected to Miami - Vice\r\n" +
				"Protocol:    Stealth:443\r\n" +
				"IP:          203.0.113.7 (VPN)\r\n" +
				"Firewall:    Off\r\n" +
				"Data usage:  1.20 GB / Unlimited\r\n" +
				"Internet:    Available\r\n",
			want: Status{Installed: true, Connected: true, State: "Connected", Location: "Miami - Vice",
				IP: "203.0.113.7", Protocol: "Stealth:443", Firewall: "Off"},
			sawConnection: true,
		},
		{
			name: "current CLI connected while checking the connection",
			out:  "Login: Logged in\nConnection: Connected to Toronto (checking the connection)\nProtocol: WireGuard:443\nFirewall: On\n",
			want: Status{Installed: true, Connected: true, State: "Connected", Location: "Toronto",
				Protocol: "WireGuard:443", Firewall: "On"},
			sawConnection: true,
		},
		{
			name:          "current CLI connecting",
			out:           "Login: Logged in\nConnection: Connecting to Dallas\nFirewall: On\n",
			want:          Status{Installed: true, State: "Connecting", Location: "Dallas", Firewall: "On"},
			sawConnection: true,
		},
		{
			name:          "current CLI disconnecting",
			out:           "Login: Logged in\nConnection: Disconnecting\nFirewall: Off\n",
			want:          Status{Installed: true, State: "Disconnecting", Firewall: "Off"},
			sawConnection: true,
		},
		{
			name:          "current CLI disconnected with public IP",
			out:           "Login: Logged in\nConnection: Disconnected\nIP: 198.51.100.20 (public)\nFirewall: Always On\nInternet: Available\n",
			want:          Status{Installed: true, State: "Disconnected", IP: "198.51.100.20", Firewall: "Always On"},
			sawConnection: true,
		},
		{
			name:          "current CLI connection error",
			out:           "Login: Logged in\nConnection: Error: no internet connectivity\nFirewall: Off\n",
			want:          Status{Installed: true, State: "Error", Error: "no internet connectivity", Firewall: "Off"},
			sawConnection: true,
		},
		{
			name: "logged out has no connection line",
			out:  "Login: Logged out\nFirewall: Off\nInternet: Available\n",
			want: Status{Installed: true, State: "Disconnected", Firewall: "Off"},
		},
		{
			name: "older CLI connected",
			out:  "Connect state: Connected: Miami\nVPN IP: 203.0.113.9\nProtocol: wireguard\nFirewall state: On\n",
			want: Status{Installed: true, Connected: true, State: "Connected", Location: "Miami",
				IP: "203.0.113.9", Protocol: "wireguard", Firewall: "On"},
			sawConnection: true,
		},
		{
			name:          "older CLI disconnected",
			out:           "Connect state: Disconnected\nPublic IP: 198.51.100.4\n",
			want:          Status{Installed: true, State: "Disconnected", IP: "198.51.100.4"},
			sawConnection: true,
		},
		{
			name:          "older CLI disconnecting is not connecting",
			out:           "Connect state: Disconnecting\n",
			want:          Status{Installed: true, State: "Disconnecting"},
			sawConnection: true,
		},
		{
			name:          "older CLI connecting",
			out:           "Connect state: Connecting\n",
			want:          Status{Installed: true, State: "Connecting"},
			sawConnection: true,
		},
		{
			name: "empty output",
			out:  "",
			want: Status{Installed: true, State: "Disconnected"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, saw := parseStatus([]byte(tc.out))
			if got != tc.want {
				t.Errorf("parseStatus() = %+v\nwant %+v", got, tc.want)
			}
			if saw != tc.sawConnection {
				t.Errorf("sawConnection = %v, want %v", saw, tc.sawConnection)
			}
		})
	}
}

func TestCLIError(t *testing.T) {
	err := errors.New("exit status 1")
	if got := cliError(err, []byte("\r\nThe Windscribe app is not running\r\nmore\r\n")); got != "exit status 1: The Windscribe app is not running" {
		t.Errorf("cliError with output = %q", got)
	}
	if got := cliError(err, nil); got != "exit status 1" {
		t.Errorf("cliError without output = %q", got)
	}
}

// The tests below run this test binary as a fake windscribe-cli: TestMain turns it into the fake
// CLI when ORBIT_VPN_FAKE_CLI names a mode, before any test runs.

const (
	fakeCLIEnv     = "ORBIT_VPN_FAKE_CLI"
	fakeCLIConnect = "Login:       Logged in\r\nConnection:  Connected to Miami - Vice\r\nIP:          203.0.113.7 (VPN)\r\n"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeCLIEnv); mode != "" {
		os.Exit(fakeCLI(mode))
	}
	os.Exit(m.Run())
}

// fakeCLI plays windscribe-cli in the given mode and returns its exit code.
func fakeCLI(mode string) int {
	switch mode {
	case "status":
		fmt.Print(fakeCLIConnect)
		return 0
	case "slow-status":
		time.Sleep(800 * time.Millisecond)
		fmt.Print(fakeCLIConnect)
		return 0
	case "hang":
		time.Sleep(30 * time.Second)
		return 0
	case "fail-stdout":
		fmt.Print("The Windscribe app is not running\r\n")
		return 1
	case "fail-stderr":
		fmt.Fprint(os.Stderr, "Not logged in\r\n")
		return 1
	}
	return 2
}

func runFakeCLI(t *testing.T, mode string, timeout time.Duration) ([]byte, error) {
	t.Helper()
	t.Setenv(fakeCLIEnv, mode)
	return runCLI(os.Args[0], timeout, "status")
}

// fakeManager is a Manager whose CLI is this test binary in the given mode.
func fakeManager(t *testing.T, mode string) *Manager {
	t.Helper()
	t.Setenv(fakeCLIEnv, mode)
	return &Manager{cliPath: os.Args[0]}
}

func TestRunCLIReturnsWholeOutput(t *testing.T) {
	for i := 0; i < 20; i++ {
		out, err := runFakeCLI(t, "status", 10*time.Second)
		if err != nil {
			t.Fatalf("run %d: unexpected error: %v", i, err)
		}
		if string(out) != fakeCLIConnect {
			t.Fatalf("run %d: output = %q, want %q", i, out, fakeCLIConnect)
		}
	}
}

func TestRunCLITimeoutIsAnError(t *testing.T) {
	start := time.Now()
	_, err := runFakeCLI(t, "hang", 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "no respondió") {
		t.Fatalf("err = %v, want a timeout error", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("runCLI took %s after a 300ms timeout", elapsed)
	}
}

func TestRefreshReportsTheCLIReason(t *testing.T) {
	st := fakeManager(t, "fail-stdout").Refresh()
	if st.State != "Error" || !strings.Contains(st.Error, "The Windscribe app is not running") {
		t.Errorf("stdout reason: %+v", st)
	}
	st = fakeManager(t, "fail-stderr").Refresh()
	if st.State != "Error" || !strings.Contains(st.Error, "Not logged in") {
		t.Errorf("stderr reason: %+v", st)
	}
	st = fakeManager(t, "status").Refresh()
	if !st.Connected || st.Location != "Miami - Vice" || st.IP != "203.0.113.7" {
		t.Errorf("connected: %+v", st)
	}
}

func TestRefreshKeepsTheBusyStateWhenTheCLIFails(t *testing.T) {
	m := fakeManager(t, "fail-stdout")
	m.isBusy = true
	m.lastStatus = Status{Installed: true, State: "Connecting"}
	if st := m.Refresh(); st.State != "Connecting" {
		t.Errorf("while connecting, a failing status must keep Connecting, got %+v", st)
	}
}

func TestStatusDoesNotWaitForARunningRefresh(t *testing.T) {
	m := fakeManager(t, "slow-status")
	m.lastStatus = Status{Installed: true, State: "Disconnected"}
	m.lastFetch = time.Now()

	done := make(chan Status)
	go func() { done <- m.Refresh() }()
	time.Sleep(100 * time.Millisecond) // the CLI is now running

	start := time.Now()
	if st := m.Status(); st.State != "Disconnected" {
		t.Errorf("cached status = %+v", st)
	}
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Errorf("Status waited %s for the running CLI", elapsed)
	}
	if st := <-done; !st.Connected {
		t.Errorf("refresh result = %+v", st)
	}
}
