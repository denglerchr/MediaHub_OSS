package outbound

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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
		"worker-*.internal",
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
		"https://user:pass@sub.hooks.example.com/hook",
		"http://sub.hooks.example.com/v1",
		"https://deep.sub.hooks.example.com:9443/v1",
		"https://worker-1.internal/hook",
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
		"https://ml-worker.internal:443/hook", // wrong port
		"https://hooks.example.com/hook",       // bare domain doesn't match *.hooks.example.com
		"https://other-1.internal/hook",
		"http://127.0.0.1:8080/hook",
		"http://[::1]:8080/hook", // wrong port for ::1 rule
		"https://evil.com/hook",
	}
	for _, u := range invalid {
		if err := p.ValidateURL(u); err == nil {
			t.Errorf("expected %q to be rejected", u)
		}
	}

	// Wildcard "*" allows any HTTP/HTTPS host or IP.
	allowAll, err := NewHostPolicy([]string{"*"})
	if err != nil {
		t.Fatalf("failed to build '*' policy: %v", err)
	}
	for _, u := range []string{
		"https://example.com/hook",
		"http://localhost:8080/hook",
		"http://127.0.0.1:8080/hook",
		"http://[::1]:9090/hook",
		"https://user:pass@10.0.0.5/api",
	} {
		if err := allowAll.ValidateURL(u); err != nil {
			t.Errorf("expected '*' policy to allow %q, got: %v", u, err)
		}
	}

	// "*:8080" allows any host on port 8080 and rejects other ports.
	portAll, err := NewHostPolicy([]string{"*:8080"})
	if err != nil {
		t.Fatalf("failed to build '*:8080' policy: %v", err)
	}
	if err := portAll.ValidateURL("http://anything.local:8080/hook"); err != nil {
		t.Errorf("expected '*:8080' to allow port 8080, got: %v", err)
	}
	if err := portAll.ValidateURL("http://anything.local:9090/hook"); err == nil {
		t.Errorf("expected '*:8080' to reject port 9090")
	}
}

func TestHostPolicy_AllowAllAndLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/done", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	p, err := NewHostPolicy([]string{"*"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	client := p.NewSafeHTTPClient(2*time.Second, false)
	resp, err := client.Get(srv.URL + "/start")
	if err != nil {
		t.Fatalf("expected '*' policy request + redirect to succeed, got: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("unexpected response %d %q", resp.StatusCode, string(body))
	}
}

func TestHostPolicy_RedirectValidation(t *testing.T) {
	allowedDest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("reached"))
	}))
	defer allowedDest.Close()

	disallowedTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://blocked.example.com/hook", http.StatusFound)
	}))
	defer disallowedTarget.Close()

	allowedTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, allowedDest.URL, http.StatusFound)
	}))
	defer allowedTarget.Close()

	p, err := NewHostPolicy([]string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	client := p.NewSafeHTTPClient(2*time.Second, false)

	// Redirect to an allowed host (127.0.0.1) succeeds.
	respOk, err := client.Get(allowedTarget.URL)
	if err != nil {
		t.Fatalf("expected redirect to allowlisted host to succeed, got: %v", err)
	}
	respOk.Body.Close()
	if respOk.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", respOk.StatusCode)
	}

	// Redirect to a host outside allowed_hosts fails with ErrHostNotAllowed.
	respBlocked, err := client.Get(disallowedTarget.URL)
	if respBlocked != nil {
		respBlocked.Body.Close()
	}
	if err == nil || !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("expected ErrHostNotAllowed on disallowed redirect, got: %v", err)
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
		MediaType:   repo.MediaTypeImage,
		MimeType:    "image/jpeg",
		Status:      repo.EntryStatusReady,
		MediaFields: repo.MediaFields{Width: 1920, Height: 1080},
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
			{Field: "media_type", Operator: "=", Value: "img"},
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

	if err := ValidateFilterGroup(fg, customFields); err != nil {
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
	if err := ValidateFilterGroup(badFG, customFields); err == nil {
		t.Fatal("expected validation failure for unknown field")
	}
	if err := ValidateFilterGroup(&repo.FilterGroup{
		Operator:   "and",
		Conditions: []repo.Condition{{Field: "media_type", Operator: ">", Value: "img"}},
	}, customFields); err == nil {
		t.Fatal("expected validation failure for '>' operator on media_type")
	}
	if err := ValidateFilterGroup(&repo.FilterGroup{
		Operator:   "and",
		Conditions: []repo.Condition{{Field: "media_type", Operator: "=", Value: "unknown_type"}},
	}, customFields); err == nil {
		t.Fatal("expected validation failure for unknown media_type value")
	}

	// Audio uint8 channels & json.Number support in MatchEntry
	audioEntry := repo.Entry{
		ID:          43,
		FileName:    "sample.flac",
		MediaType:   repo.MediaTypeAudio,
		MimeType:    "audio/flac",
		Status:      repo.EntryStatusReady,
		MediaFields: repo.MediaFields{Channels: 2, Duration: 4.5},
	}
	audioFG := &repo.FilterGroup{
		Operator: "and",
		Conditions: []repo.Condition{
			{Field: "media_type", Operator: "!=", Value: "other"},
			{Field: "channels", Operator: ">=", Value: 2},
			{Field: "duration", Operator: ">", Value: json.Number("4.0")},
		},
	}
	if err := ValidateFilterGroup(audioFG, nil); err != nil {
		t.Fatalf("expected audio FilterGroup to validate, got: %v", err)
	}
	if !MatchEntry(audioFG, audioEntry, nil) {
		t.Fatal("expected audio entry with uint8 channels=2 to match channels >= 2")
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

func TestHostPolicyAndFilterEdgeCases(t *testing.T) {
	for _, invalid := range []string{"*.", "*.:8080", "*."} {
		if _, err := NewHostPolicy([]string{invalid}); err == nil {
			t.Fatalf("expected NewHostPolicy to reject %q", invalid)
		}
	}

	wildPolicy, err := NewHostPolicy([]string{"*.example.com"})
	if err != nil {
		t.Fatalf("NewHostPolicy wildcard: %v", err)
	}
	if err := wildPolicy.ValidateURL("https://.example.com/hook"); err == nil {
		t.Fatal("expected *.example.com to reject leading dot host .example.com")
	}

	v4in6Policy, err := NewHostPolicy([]string{"::ffff:10.0.0.0/104"})
	if err != nil {
		t.Fatalf("NewHostPolicy IPv4-mapped CIDR: %v", err)
	}
	if err := v4in6Policy.ValidateURL("http://[::ffff:10.0.0.5]:8080/hook"); err != nil {
		t.Fatalf("expected IPv4-mapped CIDR to match IPv4-mapped URL, got: %v", err)
	}

	entry := repo.Entry{
		ID:       1,
		FileName: "007",
		Status:   repo.EntryStatusReady,
		CustomFields: map[string]any{
			"label": "Infinity",
		},
	}
	cf := []repo.CustomFieldDef{{Name: "label", Type: repo.CustomFieldTypeText}}
	if MatchEntry(&repo.FilterGroup{Operator: "and", Conditions: []repo.Condition{{Field: "filename", Operator: "=", Value: "7"}}}, entry, cf) {
		t.Fatal("expected string filename '007' = '7' to compare lexically as false")
	}
	if !MatchEntry(&repo.FilterGroup{Operator: "and", Conditions: []repo.Condition{{Field: "label", Operator: ">", Value: "999"}}}, entry, cf) {
		t.Fatal("expected string label 'Infinity' > '999' to compare lexically as true")
	}
}

func TestFilterGroup_NestedValidationAndMatching(t *testing.T) {
	cf := []repo.CustomFieldDef{
		{Name: "notes", Type: repo.CustomFieldTypeText},
	}
	filter := &repo.FilterGroup{
		Operator: "and",
		Conditions: []repo.Condition{
			{Field: "media_type", Operator: "=", Value: "image"},
		},
		Groups: []repo.FilterGroup{
			{
				Operator: "or",
				Conditions: []repo.Condition{
					{Field: "filename", Operator: "ILIKE", Value: "%sunset%"},
					{Field: "notes", Operator: "ILIKE", Value: "%sunset%"},
				},
			},
		},
	}
	if err := ValidateFilterGroup(filter, cf); err != nil {
		t.Fatalf("expected valid nested filter, got: %v", err)
	}

	matching := repo.Entry{
		ID:           1,
		MediaType:    repo.MediaTypeImage,
		FileName:     "beach.jpg",
		Status:       repo.EntryStatusReady,
		CustomFields: map[string]any{"notes": "Golden Sunset"},
	}
	wrongType := repo.Entry{
		ID:           2,
		MediaType:    repo.MediaTypeVideo,
		FileName:     "sunset.mp4",
		Status:       repo.EntryStatusReady,
		CustomFields: map[string]any{},
	}
	wrongText := repo.Entry{
		ID:           3,
		MediaType:    repo.MediaTypeImage,
		FileName:     "mountain.jpg",
		Status:       repo.EntryStatusReady,
		CustomFields: map[string]any{"notes": "snow"},
	}
	if !MatchEntry(filter, matching, cf) {
		t.Fatal("expected matching entry to pass nested filter")
	}
	if MatchEntry(filter, wrongType, cf) {
		t.Fatal("expected wrong media_type entry to fail nested filter")
	}
	if MatchEntry(filter, wrongText, cf) {
		t.Fatal("expected non-matching text entry to fail nested filter")
	}

	// Empty nested group must fail validation.
	if err := ValidateFilterGroup(&repo.FilterGroup{
		Operator: "and",
		Groups:   []repo.FilterGroup{{Operator: "or"}},
	}, cf); err == nil {
		t.Fatal("expected empty nested group to fail validation")
	}
}
