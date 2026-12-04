//go:build !windows

// Command orbitw is the windowless Windows launcher of Orbit. Other platforms start Orbit with
// their own service managers (systemd, launchd), so there it only explains that.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "orbitw solo existe en Windows: usa 'orbit service install' para el autoarranque.")
	os.Exit(1)
}
