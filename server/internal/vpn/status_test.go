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

// The tests below run this test binary as a fake windscribe-cli (see TestFakeCLIProcess).

const (
	fakeCLIEnv     = "ORBIT_VPN_FAKE_CLI"
	fakeCLIConnect = "Login:       Logged in\r\nConnection:  Connected to Miami - Vice\r\nIP:          203.0.113.7 (VPN)\r\n"
)

func runFakeCLI(t *testing.T, mode string, timeout time.Duration) ([]byte, error) {
	t.Helper()
	t.Setenv(fakeCLIEnv, mode)
	return runCLI(os.Args[0], timeout, "-test.run=^TestFakeCLIProcess$")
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

// TestFakeCLIProcess is not a real test: runFakeCLI starts the test binary with it as the only test
// and the fake CLI mode in the environment.
func TestFakeCLIProcess(t *testing.T) {
	switch os.Getenv(fakeCLIEnv) {
	case "":
		return
	case "status":
		fmt.Print(fakeCLIConnect)
		os.Exit(0)
	case "hang":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(2)
}
