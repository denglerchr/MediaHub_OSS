package webhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/shared/ulid"
)

func (d *Dispatcher) deliverWithRetry(job webhookJob) {
	bodyBytes, err := json.Marshal(Payload{
		Event:      job.eventName,
		DeliveryID: job.deliveryID,
		Timestamp:  time.Now().UnixMilli(),
		DatabaseID: job.databaseID,
		Entry:      job.entry,
	})
	if err != nil {
		d.logger.Error("Failed to serialize webhook payload", "webhook_id", job.webhook.ID, "error", err)
		return
	}

	for attempt := 0; attempt < defaultMaxAttempts; attempt++ {
		if d.workerCtx.Err() != nil {
			return
		}
		if attempt > 0 {
			backoff := outbound.NextBackoff(attempt-1, d.baseBackoff, d.maxBackoff, 0.2)
			if !outbound.SleepContext(d.workerCtx, backoff, nil) {
				return
			}
		}

		statusCode, reqErr := d.sendSingle(d.workerCtx, job.webhook, job.deliveryID, bodyBytes)
		success, errMsg := formatDeliveryOutcome(statusCode, reqErr)
		d.recordOutcome(job.webhook.ID, statusCode, errMsg, time.Now())
		if success {
			return
		}

		// Treat redirect host policy blocks and non-429 4xx responses as non-retriable.
		if errors.Is(reqErr, outbound.ErrHostNotAllowed) {
			return
		}
		if reqErr == nil && statusCode != http.StatusTooManyRequests && statusCode < 500 {
			return
		}
	}
}

func formatDeliveryOutcome(statusCode int, reqErr error) (bool, string) {
	if reqErr != nil {
		return false, reqErr.Error()
	}
	if statusCode >= 200 && statusCode < 300 {
		return true, ""
	}
	return false, fmt.Sprintf("receiver responded with HTTP %d", statusCode)
}

// SendTest synchronously sends a synthetic webhook.test event using the configured
// webhook URL, headers, and allowed_hosts policy.
func (d *Dispatcher) SendTest(ctx context.Context, wh repo.DatabaseWebhook) (TestResult, error) {
	if err := d.hostPolicy.ValidateURL(wh.URL); err != nil {
		return TestResult{}, err
	}

	deliveryID := ulid.New().String()
	now := time.Now()
	nowMs := now.UnixMilli()

	bodyBytes, err := json.Marshal(Payload{
		Event:      repo.WebhookEventNameTest,
		DeliveryID: deliveryID,
		Timestamp:  nowMs,
		DatabaseID: wh.DatabaseID.String(),
		Entry: EntryPayload{
			DatabaseID:   wh.DatabaseID.String(),
			ID:           0,
			Timestamp:    nowMs,
			CreatedAt:    nowMs,
			UpdatedAt:    nowMs,
			Filesize:     0,
			PreviewSize:  0,
			MediaType:    repo.MediaTypeGeneric.String(),
			MimeType:     "application/octet-stream",
			FileName:     "webhook_test_sample",
			Status:       "ready",
			MediaFields:  repo.MediaFields{},
			CustomFields: map[string]any{},
		},
	})
	if err != nil {
		return TestResult{}, fmt.Errorf("failed to marshal test payload: %w", err)
	}

	statusCode, reqErr := d.sendSingle(ctx, wh, deliveryID, bodyBytes)
	latencyMs := time.Since(now).Milliseconds()

	success, errStr := formatDeliveryOutcome(statusCode, reqErr)
	d.recordOutcome(wh.ID, statusCode, errStr, time.Now())

	return TestResult{
		Success:    success,
		StatusCode: statusCode,
		LatencyMs:  latencyMs,
		DeliveryID: deliveryID,
		Error:      errStr,
	}, nil
}

func (d *Dispatcher) sendSingle(ctx context.Context, wh repo.DatabaseWebhook, deliveryID string, bodyBytes []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, wh.URL, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, fmt.Errorf("failed to create request: %w", err)
	}

	// Custom headers first, preserving reserved transport & Standard Webhooks headers.
	for k, v := range wh.Headers {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if _, reserved := reservedHeaderNames[strings.ToLower(key)]; reserved {
			continue
		}
		req.Header.Set(key, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("webhook-id", deliveryID)
	req.Header.Set("webhook-timestamp", strconv.FormatInt(time.Now().Unix(), 10))

	resp, err := d.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}
