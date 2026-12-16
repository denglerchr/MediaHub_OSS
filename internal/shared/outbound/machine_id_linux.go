//go:build linux

package outbound

import (
	"fmt"
	"os"
	"strings"
)

func readOSMachineID() (string, error) {
	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		data, err := os.ReadFile(path)
		if err == nil {
			trimmed := strings.TrimSpace(string(data))
			if trimmed != "" {
				return trimmed, nil
			}
		}
	}
	return "", fmt.Errorf("neither /etc/machine-id nor /var/lib/dbus/machine-id returned a non-empty ID")
}
