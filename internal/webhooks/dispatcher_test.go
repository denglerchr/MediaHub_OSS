package webhooks

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlite"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/shared/ulid"
)

func setupWebhookTestRepo(t *testing.T) (*sqlite.SQLiteRepository, repo.Database) {
	t.Helper()
	r, err := sqlite.NewRepository(":memory:")
	if err != nil {
		t.Fatalf("failed to open sqlite repo: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp failed: %v", err)
	}
	db, err := r.CreateDatabase(context.Background(), repo.Database{
		Name:   "wh_test",
		Config: repo.DefaultDatabaseConfig(),
		CustomFields: []repo.CustomFieldDef{
			{Name: "anomaly", Type: repo.CustomFieldTypeBoolean, IsIndexed: true},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	return r, db
}

func TestDispatcher_FilterRetriesHeadersAndRuntimeStatus(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	r, db := setupWebhookTestRepo(t)

	var mu sync.Mutex
	var deliveries []struct {
		id      string
		ts      string
		header  string
		payload Payload
	}
	var attempts atomic.Int32
	doneCh := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		n := attempts.Add(1)
		body, _ := io.ReadAll(req.Body)
		var p Payload
		_ = json.Unmarshal(body, &p)

		mu.Lock()
		deliveries = append(deliveries, struct {
			id      string
			ts      string
			header  string
			payload Payload
		}{
			id:      req.Header.Get("webhook-id"),
			ts:      req.Header.Get("webhook-timestamp"),
			header:  req.Header.Get("X-Custom-Token"),
			payload: p,
		})
		mu.Unlock()

		// First attempt returns 503 to verify retry preserves webhook-id; second succeeds.
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		select {
		case doneCh <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()

	whID := ulid.New()
	_, err := r.CreateDatabaseWebhook(ctx, repo.DatabaseWebhook{
		ID:         whID,
		DatabaseID: db.ID,
		Name:       "Anomaly Hook",
		URL:        srv.URL + "/hook",
		Events:     repo.WebhookEventEntryReady | repo.WebhookEventEntryUpdated,
		Headers:    map[string]string{"X-Custom-Token": "secret123"},
		Filter: &repo.FilterGroup{
			Operator:   "and",
			Conditions: []repo.Condition{{Field: "anomaly", Operator: "=", Value: true}},
		},
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseWebhook failed: %v", err)
	}

	policy, err := outbound.NewHostPolicy([]string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("NewHostPolicy failed: %v", err)
	}
	d := NewDispatcher(r, slog.Default(), Config{
		HostPolicy:     policy,
		Timeout:        2 * time.Second,
		MaxConcurrency: 2,
		QueueSize:      16,
		BaseBackoff:    10 * time.Millisecond,
		MaxBackoff:     50 * time.Millisecond,
	})
	d.Start(ctx)
	t.Cleanup(func() {
		shutCtx, cancelShut := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancelShut()
		_ = d.Shutdown(shutCtx)
	})

	// Non-matching entry should be skipped.
	d.OnEntryReady(ctx, db, repo.Entry{
		ID: 1, FileName: "ok.jpg", Status: repo.EntryStatusReady, MediaType: repo.MediaTypeImage, MimeType: "image/jpeg",
		CustomFields: map[string]any{"anomaly": false},
	})
	// Matching entry triggers delivery + retry.
	d.OnEntryReady(ctx, db, repo.Entry{
		ID: 2, FileName: "bad.jpg", Status: repo.EntryStatusReady, MediaType: repo.MediaTypeImage, MimeType: "image/jpeg",
		CustomFields: map[string]any{"anomaly": true},
	})

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for webhook delivery")
	}

	// Give recordOutcome a moment to commit.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		st := d.GetRuntimeStatus(whID)
		if st.LastStatusCode == 200 && st.LastError == "" && st.LastTriggeredAt > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(deliveries) != 2 {
		t.Fatalf("expected 2 delivery attempts (1 retry), got %d", len(deliveries))
	}
	if deliveries[0].id == "" || deliveries[0].id != deliveries[1].id {
		t.Fatalf("expected constant webhook-id across retries, got %q vs %q", deliveries[0].id, deliveries[1].id)
	}
	if deliveries[1].header != "secret123" || deliveries[1].payload.Event != "entry.ready" || deliveries[1].payload.Entry.ID != 2 || deliveries[1].payload.Entry.MediaType != "image" {
		t.Fatalf("unexpected delivery payload/headers: %+v", deliveries[1])
	}

	st := d.GetRuntimeStatus(whID)
	if st.LastStatusCode != 200 || st.LastErrorAt == 0 {
		// After attempt 1 failed and attempt 2 succeeded, LastErrorAt remains populated from attempt 1 while LastTriggeredAt >= LastErrorAt and LastError == "".
		t.Fatalf("expected LastStatusCode=200 and retained LastErrorAt, got %+v", st)
	}
	if st.LastTriggeredAt < st.LastErrorAt {
		t.Fatalf("expected LastTriggeredAt (%d) >= LastErrorAt (%d)", st.LastTriggeredAt, st.LastErrorAt)
	}
}

func TestDispatcher_SendTest(t *testing.T) {
	_, db := setupWebhookTestRepo(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var p Payload
		_ = json.Unmarshal(body, &p)
		if p.Event != "webhook.test" || p.Entry.FileName != "webhook_test_sample" || p.Entry.MediaType != "generic" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	policy, _ := outbound.NewHostPolicy([]string{"127.0.0.1"})
	d := NewDispatcher(nil, slog.Default(), Config{HostPolicy: policy, Timeout: 2 * time.Second})

	res, err := d.SendTest(context.Background(), repo.DatabaseWebhook{
		ID:         ulid.New(),
		DatabaseID: db.ID,
		URL:        srv.URL,
		Headers:    map[string]string{"X-Test": "1"},
	})
	if err != nil {
		t.Fatalf("SendTest failed: %v", err)
	}
	if !res.Success || res.StatusCode != http.StatusAccepted || res.DeliveryID == "" {
		t.Fatalf("unexpected SendTest result: %+v", res)
	}
}

func TestValidateHeaders_EdgeCases(t *testing.T) {
	if err := ValidateHeaders(map[string]string{"X-Hook-Token": "abc-123"}); err != nil {
		t.Fatalf("expected valid header, got %v", err)
	}
	for name, hdrs := range map[string]map[string]string{
		"empty key":         {"   ": "val"},
		"invalid token":     {"Bad Header": "val"},
		"reserved header":   {"Webhook-Timestamp": "123"},
		"crlf in value":     {"X-Test": "line1\r\nInjected: yes"},
		"lf only in value":  {"X-Test": "line1\nInjected: yes"},
	} {
		if err := ValidateHeaders(hdrs); err == nil {
			t.Fatalf("expected ValidateHeaders to reject %s", name)
		}
	}
}
