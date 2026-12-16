package webhooks

import (
	"fmt"
	"strings"
)

// reservedHeaderNames lists HTTP headers that cannot be overridden via user custom headers.
var reservedHeaderNames = map[string]struct{}{
	"webhook-id":        {},
	"webhook-timestamp": {},
	"webhook-signature": {},
	"content-type":      {},
	"content-length":    {},
	"host":              {},
}

// ValidateHeaders checks custom webhook headers for empty/invalid header names,
// reserved Standard Webhooks/transport headers, and CR/LF header injection.
func ValidateHeaders(headers map[string]string) error {
	for k, v := range headers {
		trimmedKey := strings.TrimSpace(k)
		if trimmedKey == "" {
			return fmt.Errorf("header name must not be empty")
		}
		if _, reserved := reservedHeaderNames[strings.ToLower(trimmedKey)]; reserved {
			return fmt.Errorf("header %q is reserved and cannot be overridden", trimmedKey)
		}
		if !isValidHTTPToken(trimmedKey) {
			return fmt.Errorf("invalid HTTP header name %q", k)
		}
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("header %q value must not contain CR or LF characters", k)
		}
	}
	return nil
}

func isValidHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c >= 0x7f || strings.ContainsRune(`()<>@,;:\"/[]?={}`, rune(c)) {
			return false
		}
	}
	return true
}
