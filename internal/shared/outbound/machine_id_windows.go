//go:build windows

package outbound

import (
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func readOSMachineID() (string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", fmt.Errorf("failed to open cryptography registry key: %w", err)
	}
	defer key.Close()

	val, _, err := key.GetStringValue("MachineGuid")
	if err != nil {
		return "", fmt.Errorf("failed to read MachineGuid: %w", err)
	}
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return "", fmt.Errorf("empty MachineGuid in registry")
	}
	return trimmed, nil
}
