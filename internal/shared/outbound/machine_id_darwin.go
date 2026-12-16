//go:build darwin

package outbound

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

func readOSMachineID() (string, error) {
	out, err := exec.Command("ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
	if err != nil {
		return "", fmt.Errorf("ioreg failed: %w", err)
	}
	for _, line := range bytes.Split(out, []byte("\n")) {
		if bytes.Contains(line, []byte("IOPlatformUUID")) {
			parts := bytes.SplitN(line, []byte("="), 2)
			if len(parts) == 2 {
				val := strings.Trim(strings.TrimSpace(string(parts[1])), `"`)
				if val != "" {
					return val, nil
				}
			}
		}
	}
	return "", fmt.Errorf("IOPlatformUUID not found in ioreg output")
}
