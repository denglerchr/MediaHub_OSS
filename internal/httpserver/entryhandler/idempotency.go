package entryhandler

import (
	"fmt"
	"strings"
)

const MaxIdempotencyKeyLen = 128

// NormalizeAndValidateIdempotencyKey validates the Idempotency-Key HTTP header
// value (draft-ietf-httpapi-idempotency-key-header): trims optional matching
// surrounding quotes (RFC 8941 byte-sequence/string style) and requires 1..128
// printable ASCII non-whitespace bytes (0x21..0x7E).
func NormalizeAndValidateIdempotencyKey(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		trimmed = trimmed[1 : len(trimmed)-1]
	}
	if len(trimmed) == 0 {
		return "", fmt.Errorf("Idempotency-Key header must not be empty")
	}
	if len(trimmed) > MaxIdempotencyKeyLen {
		return "", fmt.Errorf("Idempotency-Key header exceeds maximum length of %d characters", MaxIdempotencyKeyLen)
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c <= 0x20 || c >= 0x7f {
			return "", fmt.Errorf("Idempotency-Key header must contain only printable ASCII non-whitespace characters")
		}
	}
	return trimmed, nil
}
