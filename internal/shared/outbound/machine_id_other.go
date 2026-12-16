//go:build !linux && !windows && !darwin

package outbound

import "fmt"

func readOSMachineID() (string, error) {
	return "", fmt.Errorf("OS machine ID lookup is not implemented on this platform")
}
