package services

import (
	"errors"
	"testing"
)

func resetMySQLTestState(t *testing.T) {
	t.Helper()
	origStart := startMySQLFn
	origStop := stopMySQLFn

	mysqlMu.Lock()
	mysqlOwnedByOrbit = false
	mysqlMu.Unlock()

	t.Cleanup(func() {
		mysqlMu.Lock()
		startMySQLFn = origStart
		stopMySQLFn = origStop
		mysqlOwnedByOrbit = false
		mysqlMu.Unlock()
	})
}

func TestMySQLLifecycleOwnedByOrbit(t *testing.T) {
	resetMySQLTestState(t)

	startCalls := 0
	stopCalls := 0
	startMySQLFn = func() (bool, error) {
		startCalls++
		return true, nil
	}
	stopMySQLFn = func() (bool, error) {
		stopCalls++
		return true, nil
	}

	started, err := EnsureMySQLStarted()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !started || startCalls != 1 {
		t.Fatalf("expected started=true and startCalls=1, got started=%v startCalls=%d", started, startCalls)
	}

	stopped, err := StopMySQLIfOwned()
	if err != nil {
		t.Fatalf("unexpected error on stop: %v", err)
	}
	if !stopped || stopCalls != 1 {
		t.Fatalf("expected stopped=true and stopCalls=1, got stopped=%v stopCalls=%d", stopped, stopCalls)
	}

	// Second stop should be a no-op because Orbit no longer owns it
	stopped, err = StopMySQLIfOwned()
	if err != nil {
		t.Fatalf("unexpected error on second stop: %v", err)
	}
	if stopped || stopCalls != 1 {
		t.Fatalf("expected no-op second stop, got stopped=%v stopCalls=%d", stopped, stopCalls)
	}
}

func TestMySQLAlreadyRunningNotStoppedOnShutdown(t *testing.T) {
	resetMySQLTestState(t)

	stopCalls := 0
	startMySQLFn = func() (bool, error) {
		return false, nil // already running before Orbit started
	}
	stopMySQLFn = func() (bool, error) {
		stopCalls++
		return true, nil
	}

	started, err := EnsureMySQLStarted()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if started {
		t.Fatalf("expected started=false when already running")
	}

	stopped, err := StopMySQLIfOwned()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stopped || stopCalls != 0 {
		t.Fatalf("expected Orbit not to stop pre-existing MySQL, got stopped=%v stopCalls=%d", stopped, stopCalls)
	}
}

func TestManualUIStopClearsOwnership(t *testing.T) {
	resetMySQLTestState(t)

	stopCalls := 0
	startMySQLFn = func() (bool, error) {
		return true, nil
	}
	stopMySQLFn = func() (bool, error) {
		stopCalls++
		return true, nil
	}

	if _, err := EnsureMySQLStarted(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := StopService("mysql"); err != nil {
		t.Fatalf("unexpected error stopping via UI: %v", err)
	}
	if stopCalls != 1 {
		t.Fatalf("expected stopCalls=1, got %d", stopCalls)
	}

	stopped, err := StopMySQLIfOwned()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stopped || stopCalls != 1 {
		t.Fatalf("expected shutdown stop to be skipped after manual stop, got stopped=%v stopCalls=%d", stopped, stopCalls)
	}
}

func TestMySQLStartErrorDoesNotClaimOwnership(t *testing.T) {
	resetMySQLTestState(t)

	stopCalls := 0
	startMySQLFn = func() (bool, error) {
		return false, errors.New("access denied")
	}
	stopMySQLFn = func() (bool, error) {
		stopCalls++
		return true, nil
	}

	if err := StartService("mysql"); err == nil {
		t.Fatal("expected error from StartService")
	}
	if stopped, err := StopMySQLIfOwned(); err != nil || stopped || stopCalls != 0 {
		t.Fatalf("expected no stop after failed start, got stopped=%v err=%v stopCalls=%d", stopped, err, stopCalls)
	}
}
