//go:build !windows

package services

import "fmt"

func startMySQLService() (bool, error) {
	return false, fmt.Errorf("la gestión automática de MySQL80 solo está implementada en Windows")
}

func stopMySQLService() (bool, error) {
	return false, fmt.Errorf("la gestión automática de MySQL80 solo está implementada en Windows")
}
