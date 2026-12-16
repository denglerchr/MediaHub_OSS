package outbound

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strings"
)

// ResolveInstanceID determines the Edge instance identifier prefix used in
// outbound sync Idempotency-Key generation.
//
// Resolution order when syncEnabled is true:
//  1. Explicit configured value (e.g., sync.instance_id / MEDIAHUB_SYNC_INSTANCE_ID).
//  2. On PostgreSQL, returns a configuration error if unset (multi-instance pods
//     sharing one DB must configure a shared instance_id).
//  3. Otherwise reads the host's OS machine ID (/etc/machine-id on Linux,
//     MachineGuid on Windows, IOPlatformUUID on macOS), hashes it to
//     "hw_<16-hex>", or falls back to hashed os.Hostname() with a warning.
func ResolveInstanceID(configured, dbDriver string, syncEnabled bool, logger *slog.Logger) (string, error) {
	if !syncEnabled {
		return strings.TrimSpace(configured), nil
	}

	trimmed := strings.TrimSpace(configured)
	if trimmed != "" {
		if err := validateInstanceIDToken(trimmed); err != nil {
			return "", fmt.Errorf("invalid sync.instance_id: %w", err)
		}
		return trimmed, nil
	}

	if strings.EqualFold(strings.TrimSpace(dbDriver), "postgres") {
		return "", fmt.Errorf("invalid configuration: sync.instance_id must be explicitly configured (e.g. via MEDIAHUB_SYNC_INSTANCE_ID) when using the postgres driver with outbound sync enabled")
	}

	if logger == nil {
		logger = slog.Default()
	}

	rawID, err := readOSMachineID()
	if err == nil && strings.TrimSpace(rawID) != "" {
		derived := deriveHardwareID(rawID)
		logger.Info("Derived sync.instance_id from host machine ID", "instance_id", derived)
		return derived, nil
	}

	hostname, hostErr := os.Hostname()
	if hostErr == nil && strings.TrimSpace(hostname) != "" {
		derived := deriveHardwareID("host:" + strings.TrimSpace(hostname))
		logger.Warn("Could not determine OS machine ID for sync.instance_id; falling back to hashed hostname — set sync.instance_id explicitly for durable container deduplication",
			"instance_id", derived, "machine_id_error", err)
		return derived, nil
	}

	return "", fmt.Errorf("could not resolve sync.instance_id from OS machine ID (%v) or hostname (%v); please set sync.instance_id explicitly", err, hostErr)
}

func deriveHardwareID(raw string) string {
	sum := sha256.Sum256([]byte("mediahub:" + strings.TrimSpace(raw)))
	return "hw_" + hex.EncodeToString(sum[:8])
}

func validateInstanceIDToken(val string) error {
	if len(val) > 64 {
		return fmt.Errorf("must be at most 64 characters")
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		if c <= 0x20 || c >= 0x7f || c == ':' {
			return fmt.Errorf("must contain only printable ASCII non-whitespace characters without ':'")
		}
	}
	return nil
}
