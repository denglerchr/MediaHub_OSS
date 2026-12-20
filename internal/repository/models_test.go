package repository_test

import (
	"errors"
	"strings"
	"testing"

	"mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

func TestValidateDatabaseName(t *testing.T) {
	validNames := []string{
		"Dengler Billerrumm",
		"Fotos 2026 — Urlaub (München)",
		"写真コレクション",
		"db_1",
		strings.Repeat("ä", repository.MaxDatabaseNameLength),
	}
	for _, name := range validNames {
		if err := repository.ValidateDatabaseName(name); err != nil {
			t.Errorf("ValidateDatabaseName(%q) returned unexpected error: %v", name, err)
		}
	}

	invalidNames := []struct {
		label string
		name  string
	}{
		{"empty", ""},
		{"whitespace only", "   "},
		{"65 runes", strings.Repeat("ä", repository.MaxDatabaseNameLength+1)},
		{"newline", "bad\nname"},
		{"nul byte", "bad\x00name"},
		{"tab", "bad\tname"},
		{"invalid utf8", string([]byte{0xff, 0xfe})},
	}
	for _, tc := range invalidNames {
		t.Run(tc.label, func(t *testing.T) {
			err := repository.ValidateDatabaseName(tc.name)
			if !errors.Is(err, customerrors.ErrInvalidName) {
				t.Fatalf("ValidateDatabaseName(%q) = %v, want ErrInvalidName", tc.name, err)
			}
		})
	}
}
