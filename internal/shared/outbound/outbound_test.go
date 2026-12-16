package outbound

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	repo "mediahub_oss/internal/repository"
)

func TestHostPolicy_ValidationAndWildcardAndPort(t *testing.T) {
	empty, err := NewHostPolicy(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if empty.IsEnabled() {
		t.Fatal("expected empty policy to be disabled")
	}
	if err := empty.ValidateURL("https://example.com/hook"); err == nil {
		t.Fatal("expected disabled policy to reject URL")
	}

	p, err := NewHostPolicy([]string{
		"ml-worker.internal:8443",
		"*.hooks.example.com",
		"10.0.0.0/8",
		"[::1]:9090",
	})
	if err != nil {
		t.Fatalf("failed to build policy: %v", err)
	}
	if !p.IsEnabled() {
		t.Fatal("expected policy to be enabled")
	}

	valid := []string{
		"https://ml-worker.internal:8443/hook",
		"http://sub.hooks.example.com/v1",
		"https://deep.sub.hooks.example.com:9443/v1",
		"http://10.1.2.3:8080/api",
		"http://[::1]:9090/hook",
	}
	for _, u := range valid {
		if err := p.ValidateURL(u); err != nil {
			t.Errorf("expected %q to be valid, got: %v", u, err)
		}
	}

	invalid := []string{
		"ftp://ml-worker.internal:8443/hook",
		"https://user:pass@sub.hooks.example.com/hook",
		"https://ml-worker.internal:443/hook", // wrong port
		"https://hooks.example.com/hook",       // bare domain doesn't match *.hooks.example.com
		"http://127.0.0.1:8080/hook",
		"http://[::1]:8080/hook", // wrong port for ::1 rule
		"https://evil.com/hook",
	}
	for _, u := range invalid {
		if err := p.ValidateURL(u); err == nil {
			t.Errorf("expected %q to be rejected", u)
		}
	}
}

func TestHostPolicy_DNSRebindingBlocked(t *testing.T) {
	p, err := NewHostPolicy([]string{"rebind.example.com"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Simulate DNS resolving to loopback or cloud metadata IP
	for _, ipStr := range []string{"127.0.0.1", "169.254.169.254", "::1", "0.0.0.0"} {
		p.lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP(ipStr)}}, nil
		}
		client := p.NewSafeHTTPClient(2*time.Second, false)
		_, dialErr := client.Get("http://rebind.example.com/test")
		if dialErr == nil || !errors.Is(dialErr, ErrHostNotAllowed) {
			t.Errorf("expected ErrHostNotAllowed for rebind IP %s, got: %v", ipStr, dialErr)
		}
	}
}

func TestHostPolicy_RedirectBlocked(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
	}))
	defer target.Close()

	p, err := NewHostPolicy([]string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	client := p.NewSafeHTTPClient(2*time.Second, false)
	resp, err := client.Get(target.URL)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || !errors.Is(err, ErrRedirectBlocked) {
		t.Fatalf("expected ErrRedirectBlocked, got: %v", err)
	}
}

func TestHostPolicy_IdleTimeoutAllowsSlowActiveStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 4; i++ {
			time.Sleep(60 * time.Millisecond)
			_, _ = w.Write([]byte("chunk"))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	p, err := NewHostPolicy([]string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Idle timeout is 120ms, total stream is ~240ms: must succeed because bytes keep arriving.
	client := p.NewSafeHTTPClient(120*time.Millisecond, true)
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("expected active stream to succeed, got: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("failed reading stream: %v", err)
	}
	if string(body) != "chunkchunkchunkchunk" {
		t.Fatalf("unexpected body %q", string(body))
	}

	// Non-idle total timeout with same 120ms must fail a 240ms transfer.
	strictClient := p.NewSafeHTTPClient(120*time.Millisecond, false)
	resp2, err2 := strictClient.Get(srv.URL)
	if err2 == nil {
		body2, readErr := io.ReadAll(resp2.Body)
		resp2.Body.Close()
		if readErr == nil {
			t.Fatalf("expected non-idle client to fail 240ms transfer, got body %q", string(body2))
		}
	}
}

func TestHostPolicy_IdleTimeoutAllowsSlowStreamingUpload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	p, err := NewHostPolicy([]string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Stream upload chunks over ~320ms with an idle timeout of 120ms: must succeed.
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		for i := 0; i < 8; i++ {
			time.Sleep(40 * time.Millisecond)
			if _, wErr := pw.Write([]byte("part-")); wErr != nil {
				return
			}
		}
	}()

	client := p.NewSafeHTTPClient(120*time.Millisecond, true)
	req, err := http.NewRequest(http.MethodPost, srv.URL, pr)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("expected slow active POST upload to succeed, got: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", resp.StatusCode)
	}
	got, _ := io.ReadAll(resp.Body)
	if len(got) != 40 {
		t.Fatalf("expected 40 uploaded bytes, got %d (%q)", len(got), string(got))
	}
}

func TestHostPolicy_MixedRulesDoNotLeakLoopbackPermission(t *testing.T) {
	p, err := NewHostPolicy([]string{"127.0.0.1", "partner.example.com", "*.localhost"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	p.lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}

	client := p.NewSafeHTTPClient(2*time.Second, false)
	// partner.example.com resolving to 127.0.0.1 MUST be blocked even though 127.0.0.1 is in allowed_hosts!
	if _, err := client.Get("http://partner.example.com:8080/hook"); err == nil || !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("expected ErrHostNotAllowed for partner.example.com -> 127.0.0.1, got: %v", err)
	}
	// app.localhost resolves to loopback cleanly via *.localhost.
	if err := p.ValidateURL("http://app.localhost:8080/hook"); err != nil {
		t.Fatalf("expected app.localhost to pass ValidateURL: %v", err)
	}
	if _, err := client.Get("http://app.localhost:1/"); err != nil && errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("expected *.localhost dial not to be blocked by ErrHostNotAllowed, got: %v", err)
	}
}

func TestFilterValidateAndMatchEntry(t *testing.T) {
	customFields := []repo.CustomFieldDef{
		{ID: 0, Name: "anomaly", Type: repo.CustomFieldTypeBoolean},
		{ID: 1, Name: "score", Type: repo.CustomFieldTypeReal},
		{ID: 2, Name: "camera", Type: repo.CustomFieldTypeText},
		{ID: 3, Name: "location", Type: repo.CustomFieldTypeCoordinate},
	}

	entry := repo.Entry{
		ID:          42,
		FileName:    "Frame_Alpha_01.jpg",
		Size:        2048,
		PreviewSize: 256,
		Timestamp:   time.UnixMilli(1780713653123),
		CreatedAt:   time.UnixMilli(1780713654000),
		UpdatedAt:   time.UnixMilli(1780713655000),
		MimeType:    "image/jpeg",
		Status:      repo.EntryStatusReady,
		MediaFields: map[string]any{"width": uint64(1920), "height": uint64(1080)},
		CustomFields: map[string]any{
			"anomaly": true,
			"score":   0.92,
			"camera":  "Line-3_Cam",
			"location": repo.Coordinate{
				Latitude:  48.13,
				Longitude: 179.5,
			},
		},
	}

	fg := &repo.FilterGroup{
		Operator: "and",
		Conditions: []repo.Condition{
			{Field: "anomaly", Operator: "=", Value: true},
			{Field: "score", Operator: ">=", Value: 0.9},
			{Field: "width", Operator: ">", Value: 1000},
			{Field: "status", Operator: "=", Value: "ready"},
			{Field: "filename", Operator: "ILIKE", Value: "frame_%_01.jpg"},
			{Field: "camera", Operator: "LIKE", Value: "Line-3\\_Cam"},
			{
				Field:    "location",
				Operator: "in_box",
				Value: map[string]any{
					"min_lat": 48.0,
					"max_lat": 48.5,
					"min_lng": 170.0,
					"max_lng": -170.0, // Antimeridian crossing!
				},
			},
		},
	}

	if err := ValidateFilterGroup(fg, "image", customFields); err != nil {
		t.Fatalf("expected filter to validate, got: %v", err)
	}
	if !MatchEntry(fg, entry, customFields) {
		t.Fatal("expected entry to match FilterGroup")
	}

	// Negative/false boolean vs integer checks (must NOT coerce non-zero int to bool)
	intVsBool := &repo.FilterGroup{
		Operator:   "and",
		Conditions: []repo.Condition{{Field: "id", Operator: "=", Value: true}},
	}
	if MatchEntry(intVsBool, entry, customFields) {
		t.Fatal("expected id = true to evaluate to false, not coerce integer to bool")
	}
	intNeq := &repo.FilterGroup{
		Operator:   "and",
		Conditions: []repo.Condition{{Field: "id", Operator: "=", Value: int64(99)}},
	}
	if MatchEntry(intNeq, entry, customFields) {
		t.Fatal("expected id = 99 to evaluate to false for id=42")
	}

	// Non-matching OR missing field
	missingFG := &repo.FilterGroup{
		Operator:   "and",
		Conditions: []repo.Condition{{Field: "deleted_field", Operator: "=", Value: "x"}},
	}
	if MatchEntry(missingFG, entry, customFields) {
		t.Fatal("expected deleted/missing field to evaluate false")
	}

	// Unknown field fails validation
	badFG := &repo.FilterGroup{
		Operator:   "and",
		Conditions: []repo.Condition{{Field: "nonexistent", Operator: "=", Value: 1}},
	}
	if err := ValidateFilterGroup(badFG, "image", customFields); err == nil {
		t.Fatal("expected validation failure for unknown field")
	}
}

func TestResolveInstanceIDAndBackoff(t *testing.T) {
	// Sync disabled -> returns trimmed input without error
	id, err := ResolveInstanceID(" custom ", "postgres", false, slog.Default())
	if err != nil || id != "custom" {
		t.Fatalf("unexpected result: id=%q err=%v", id, err)
	}

	// Postgres with sync enabled requires explicit instance_id
	if _, err := ResolveInstanceID("", "postgres", true, slog.Default()); err == nil {
		t.Fatal("expected error when instance_id empty on postgres")
	}

	// Reject colon or spaces in explicit instance_id
	if _, err := ResolveInstanceID("bad:id", "sqlite", true, slog.Default()); err == nil {
		t.Fatal("expected error for colon in instance_id")
	}

	// SQLite fallback resolves deterministic hw_<16-hex>
	derived, err := ResolveInstanceID("", "sqlite", true, slog.Default())
	if err != nil {
		t.Fatalf("expected hardware fallback on sqlite, got: %v", err)
	}
	if !strings.HasPrefix(derived, "hw_") || len(derived) != 19 {
		t.Fatalf("unexpected derived hardware id format: %q", derived)
	}
	derivedAgain, err := ResolveInstanceID("", "sqlite", true, slog.Default())
	if err != nil || derivedAgain != derived {
		t.Fatalf("expected deterministic hardware id, got %q vs %q", derived, derivedAgain)
	}

	// Backoff bounded with jitter
	d := NextBackoff(5, time.Second, 10*time.Second, 0.2)
	if d < 8*time.Second || d > 12*time.Second {
		t.Fatalf("expected jittered capped backoff near 10s, got %v", d)
	}
}
