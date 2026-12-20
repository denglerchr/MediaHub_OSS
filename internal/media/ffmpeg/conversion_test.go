package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
)

func TestBuildImageFilter(t *testing.T) {
	tests := []struct {
		name        string
		width       int
		height      int
		fit         string
		expected    string
		expectError bool
	}{
		{
			name:     "both dimensions with cut",
			width:    800,
			height:   480,
			fit:      "cut",
			expected: "scale=w=800:h=480:force_original_aspect_ratio=increase,crop=800:480",
		},
		{
			name:     "both dimensions with default fit (empty)",
			width:    800,
			height:   480,
			fit:      "",
			expected: "scale=w=800:h=480:force_original_aspect_ratio=increase,crop=800:480",
		},
		{
			name:     "both dimensions with stretch",
			width:    800,
			height:   480,
			fit:      "stretch",
			expected: "scale=w=800:h=480",
		},
		{
			name:     "both dimensions with pad-white",
			width:    800,
			height:   480,
			fit:      "pad-white",
			expected: "scale=w=800:h=480:force_original_aspect_ratio=decrease,pad=w=800:h=480:x=(ow-iw)/2:y=(oh-ih)/2:color=white",
		},
		{
			name:     "both dimensions with pad-black",
			width:    800,
			height:   480,
			fit:      "pad-black",
			expected: "scale=w=800:h=480:force_original_aspect_ratio=decrease,pad=w=800:h=480:x=(ow-iw)/2:y=(oh-ih)/2:color=black",
		},
		{
			name:     "single dimension width only",
			width:    800,
			height:   0,
			fit:      "cut",
			expected: "scale=w=800:h=-2",
		},
		{
			name:     "single dimension height only",
			width:    0,
			height:   480,
			fit:      "stretch",
			expected: "scale=w=-2:h=480",
		},
		{
			name:     "no dimensions specified",
			width:    0,
			height:   0,
			fit:      "cut",
			expected: "",
		},
		{
			name:        "negative width",
			width:       -10,
			height:      480,
			fit:         "cut",
			expectError: true,
		},
		{
			name:        "negative height",
			width:       800,
			height:      -5,
			fit:         "cut",
			expectError: true,
		},
		{
			name:        "invalid fit mode",
			width:       800,
			height:      480,
			fit:         "invalid-mode",
			expectError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := BuildImageFilter(tc.width, tc.height, tc.fit)
			if tc.expectError {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if actual != tc.expected {
				t.Errorf("BuildImageFilter() = %q, expected %q", actual, tc.expected)
			}
		})
	}
}

func TestBuildImageFilter_CaseInsensitive(t *testing.T) {
	filter, err := BuildImageFilter(800, 480, "  PAD-WHITE  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(filter, "color=white") {
		t.Errorf("expected white padding, got: %s", filter)
	}
}

func TestCapabilities_RecommendedVsAllSupported(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := NewFFMPEGConverter("", "", logger)
	if err != nil {
		t.Fatalf("NewFFMPEGConverter failed: %v", err)
	}
	defer c.Shutdown(context.Background())
	// Ensure ffmpegPath is non-empty for unit testing even on machines without ffmpeg in PATH
	c.ffmpegPath = "ffmpeg"
	c.initConversions()

	// GetOutputMimeTypes should only return IsRecommended profiles
	imageOutputs := c.GetOutputMimeTypes(repo.MediaTypeImage)
	for _, rec := range []string{"image/jpeg", "image/webp", "image/avif"} {
		if !slices.Contains(imageOutputs, rec) {
			t.Errorf("expected recommended image output %q in %v", rec, imageOutputs)
		}
	}
	for _, nonRec := range []string{"image/png", "image/gif"} {
		if slices.Contains(imageOutputs, nonRec) {
			t.Errorf("did not expect non-recommended image output %q in %v", nonRec, imageOutputs)
		}
	}

	audioOutputs := c.GetOutputMimeTypes(repo.MediaTypeAudio)
	for _, rec := range []string{"audio/flac", "audio/opus"} {
		if !slices.Contains(audioOutputs, rec) {
			t.Errorf("expected recommended audio output %q in %v", rec, audioOutputs)
		}
	}
	for _, nonRec := range []string{"audio/mpeg", "audio/mp3", "audio/wav", "audio/ogg"} {
		if slices.Contains(audioOutputs, nonRec) {
			t.Errorf("did not expect non-recommended audio output %q in %v", nonRec, audioOutputs)
		}
	}

	// CanConvert should allow all supported profiles (both recommended and non-recommended)
	allTargets := []struct {
		input  string
		target string
		width  int
	}{
		{"image/jpeg", "image/png", 0},
		{"image/png", "image/png", 200},
		{"image/webp", "image/gif", 0},
		{"audio/flac", "audio/mpeg", 0},
		{"audio/flac", "audio/mp3", 0},
		{"audio/flac", "mp3", 0},
		{"audio/flac", "audio/wav", 0},
		{"audio/flac", "audio/ogg", 0},
	}
	for _, tc := range allTargets {
		check := c.CanConvert(tc.input, media.ConversionOptions{
			TargetMimeType: tc.target,
			Width:          tc.width,
		})
		if !check.CanConvert || !check.NeedsConversion {
			t.Errorf("CanConvert(%q -> %q, width=%d) = %+v, expected CanConvert=true, NeedsConversion=true",
				tc.input, tc.target, tc.width, check)
		}
	}
}

func TestFFprobeSiblingPathResolution(t *testing.T) {
	// Ensure directory names containing "ffmpeg" are not corrupted when deriving ffprobe path
	tmpDir := t.TempDir()
	ffmpegDir := filepath.Join(tmpDir, "ffmpeg-7.0", "bin")
	if err := os.MkdirAll(ffmpegDir, 0755); err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}

	fakeFFmpeg := filepath.Join(ffmpegDir, "ffmpeg.exe")
	fakeFFprobe := filepath.Join(ffmpegDir, "ffprobe.exe")
	if err := os.WriteFile(fakeFFmpeg, []byte("fake"), 0755); err != nil {
		t.Fatalf("failed to write fake ffmpeg: %v", err)
	}
	if err := os.WriteFile(fakeFFprobe, []byte("fake"), 0755); err != nil {
		t.Fatalf("failed to write fake ffprobe: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	conv, err := NewFFMPEGConverter(fakeFFmpeg, "", logger)
	if err != nil {
		t.Fatalf("NewFFMPEGConverter failed: %v", err)
	}
	defer conv.Shutdown(context.Background())

	probePath, err := conv.GetFFprobePath()
	if err != nil {
		t.Fatalf("expected ffprobe to be found at %q, got error: %v", fakeFFprobe, err)
	}
	if probePath != fakeFFprobe {
		t.Errorf("GetFFprobePath() = %q, expected %q", probePath, fakeFFprobe)
	}
}

func TestExtractFields_EdgeCases(t *testing.T) {
	probe := ffprobeOutput{}
	probe.Streams = append(probe.Streams, struct {
		CodecType string `json:"codec_type"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		Channels  int    `json:"channels"`
		Duration  string `json:"duration"`
	}{
		CodecType: "audio",
		Channels:  300, // exceeds MaxUint8
		Duration:  "12.5",
	})
	probe.Format.Duration = "-0.001" // non-positive format duration should not override valid stream duration

	fields, err := extractFields(probe, repo.MediaTypeAudio)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fields.Channels != math.MaxUint8 {
		t.Errorf("expected channels clamped to %d, got %v", math.MaxUint8, fields.Channels)
	}
	if fields.Duration != 12.5 {
		t.Errorf("expected duration 12.5, got %v", fields.Duration)
	}
}

type nonConcurrentReaderAt struct {
	*bytes.Reader
}

func TestLocalStreamServer_Register(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := NewLocalStreamServer(logger)
	if err != nil {
		t.Fatalf("failed to start LocalStreamServer: %v", err)
	}
	defer srv.Shutdown(context.Background())

	// Custom type implementing io.ReaderAt that is NOT in the safe allowlist should be
	// spooled to a temporary file on disk (concurrent-safe *os.File) instead of RAM.
	customStream := &nonConcurrentReaderAt{Reader: bytes.NewReader([]byte("hello world"))}
	id, _, err := srv.Register(context.Background(), customStream, time.Minute)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	srv.mu.RLock()
	session := srv.sessions[id]
	srv.mu.RUnlock()

	spoolFile, ok := session.readerAt.(*os.File)
	if !ok {
		t.Fatalf("expected non-allowlisted ReaderAt stream to be spooled into *os.File, got %T", session.readerAt)
	}
	if session.spoolPath == "" || session.spoolPath != spoolFile.Name() {
		t.Errorf("expected session to track the spool file path %q, got %q", spoolFile.Name(), session.spoolPath)
	}
	got := make([]byte, len("hello world"))
	if _, err := spoolFile.ReadAt(got, 0); err != nil {
		t.Fatalf("failed to read spooled content: %v", err)
	}
	if string(got) != "hello world" {
		t.Errorf("expected spooled content %q, got %q", "hello world", string(got))
	}

	// Unregister must delete the spool file from disk.
	srv.Unregister(id)
	if _, err := os.Stat(session.spoolPath); !os.IsNotExist(err) {
		t.Errorf("expected spool file to be removed after Unregister, stat err: %v", err)
	}
}

type cancellingReadSeeker struct {
	cancel context.CancelFunc
	calls  int
}

func (r *cancellingReadSeeker) Read(p []byte) (int, error) {
	r.calls++
	if r.calls == 1 {
		r.cancel()
		return copy(p, "chunk1"), nil
	}
	return copy(p, "chunk2"), nil
}

func (r *cancellingReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return 0, nil
}

func TestLocalStreamServer_Register_ContextCancelled(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := NewLocalStreamServer(logger)
	if err != nil {
		t.Fatalf("failed to start LocalStreamServer: %v", err)
	}
	defer srv.Shutdown(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	stream := &cancellingReadSeeker{cancel: cancel}

	_, _, err = srv.Register(ctx, stream, time.Minute)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected error wrapping context.Canceled, got: %v", err)
	}

	srv.mu.RLock()
	sessionCount := len(srv.sessions)
	srv.mu.RUnlock()
	if sessionCount != 0 {
		t.Errorf("expected 0 registered sessions after cancelled spool, got %d", sessionCount)
	}
}

func TestCreateInMemoryFile(t *testing.T) {
	// Small input: eligible for in-memory optimization (/dev/shm on Linux if available, RAM cache on Windows)
	smallPath, err := createInMemoryFile("", "ffmpeg-output-*.tmp", 1024)
	if err != nil {
		t.Fatalf("createInMemoryFile(small) failed: %v", err)
	}
	defer os.Remove(smallPath)
	if _, err := os.Stat(smallPath); err != nil {
		t.Errorf("expected created small temp file to exist at %q: %v", smallPath, err)
	}

	// Large input (> 32 MiB): must bypass /dev/shm and use disk temp directory
	largePath, err := createInMemoryFile("", "ffmpeg-output-*.tmp", 100<<20)
	if err != nil {
		t.Fatalf("createInMemoryFile(large) failed: %v", err)
	}
	defer os.Remove(largePath)
	if filepath.ToSlash(filepath.Dir(largePath)) == "/dev/shm" {
		t.Errorf("expected large temp file not to be created in /dev/shm, got %q", largePath)
	}
	if _, err := os.Stat(largePath); err != nil {
		t.Errorf("expected created large temp file to exist at %q: %v", largePath, err)
	}

	// Verify getSeekerSize preserves current read offset
	r := bytes.NewReader([]byte("hello world"))
	_, _ = r.Seek(6, io.SeekStart)
	if got := getSeekerSize(r); got != 5 {
		t.Errorf("expected remaining seeker size 5, got %d", got)
	}
	pos, _ := r.Seek(0, io.SeekCurrent)
	if pos != 6 {
		t.Errorf("expected seeker offset preserved at 6, got %d", pos)
	}
}

func TestLimitedBuffer_CappedAtStderrCap(t *testing.T) {
	var buf limitedBuffer
	chunk := bytes.Repeat([]byte("a"), 16*1024)
	for i := 0; i < 8; i++ {
		n, err := buf.Write(chunk)
		if err != nil {
			t.Fatalf("unexpected Write error: %v", err)
		}
		if n != len(chunk) {
			t.Fatalf("expected Write to report %d bytes, got %d", len(chunk), n)
		}
	}
	if len(buf.String()) != stderrCap {
		t.Errorf("expected buffer length capped at %d, got %d", stderrCap, len(buf.String()))
	}
}