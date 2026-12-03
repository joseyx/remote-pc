//go:build windows

package services

import (
	"errors"
	"fmt"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const mysqlServiceName = "MySQL80"

func startMySQLService() (bool, error) {
	if isPortOpen(3306) {
		return false, nil
	}

	m, err := mgr.Connect()
	if err != nil {
		return false, fmt.Errorf("no se pudo conectar al Service Control Manager: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(mysqlServiceName)
	if err != nil {
		return false, fmt.Errorf("no se pudo abrir el servicio %s: %w", mysqlServiceName, err)
	}
	defer s.Close()

	st, err := s.Query()
	if err != nil {
		return false, fmt.Errorf("no se pudo consultar estado de %s: %w", mysqlServiceName, err)
	}

	switch st.State {
	case svc.Running:
		return false, nil
	case svc.StartPending:
		waitForServiceState(s, svc.Running, 10*time.Second)
		return false, nil
	case svc.StopPending:
		if !waitForServiceState(s, svc.Stopped, 10*time.Second) {
			return false, fmt.Errorf("el servicio %s sigue deteniéndose", mysqlServiceName)
		}
	}

	if err := s.Start(); err != nil {
		if errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return false, fmt.Errorf("permiso denegado para iniciar %s; ejecuta el script de permisos como Administrador una sola vez", mysqlServiceName)
		}
		// Race-safe fallback if another process started it concurrently
		if errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			return false, nil
		}
		return false, fmt.Errorf("error iniciando %s: %w", mysqlServiceName, err)
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if isPortOpen(3306) {
			return true, nil
		}
		if cur, qErr := s.Query(); qErr == nil {
			if cur.State == svc.Running {
				return true, nil
			}
			if cur.State == svc.Stopped {
				return false, fmt.Errorf("el servicio %s se detuvo inmediatamente al iniciar", mysqlServiceName)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}

	return true, nil
}

func stopMySQLService() (bool, error) {
	m, err := mgr.Connect()
	if err != nil {
		return false, fmt.Errorf("no se pudo conectar al Service Control Manager: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(mysqlServiceName)
	if err != nil {
		return false, fmt.Errorf("no se pudo abrir el servicio %s: %w", mysqlServiceName, err)
	}
	defer s.Close()

	st, err := s.Query()
	if err != nil {
		return false, fmt.Errorf("no se pudo consultar estado de %s: %w", mysqlServiceName, err)
	}

	switch st.State {
	case svc.Stopped:
		return false, nil
	case svc.StopPending:
		waitForServiceState(s, svc.Stopped, 10*time.Second)
		return true, nil
	}

	if _, err := s.Control(svc.Stop); err != nil {
		if errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return false, fmt.Errorf("permiso denegado para detener %s; ejecuta el script de permisos como Administrador una sola vez", mysqlServiceName)
		}
		if errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return false, nil
		}
		return false, fmt.Errorf("error deteniendo %s: %w", mysqlServiceName, err)
	}

	waitForServiceState(s, svc.Stopped, 10*time.Second)
	return true, nil
}

func waitForServiceState(s *mgr.Service, target svc.State, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil {
			return false
		}
		if st.State == target {
			return true
		}
		time.Sleep(150 * time.Millisecond)
	}
	return false
}
