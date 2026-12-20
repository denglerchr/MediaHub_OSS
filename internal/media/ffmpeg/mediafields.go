package ffmpeg

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strconv"
	"time"

	repo "mediahub_oss/internal/repository"
)

// ffprobeOutput maps the structure of the JSON returned by ffprobe.
type ffprobeOutput struct {
	Streams []struct {
		CodecType string `json:"codec_type"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		Channels  int    `json:"channels"`
		Duration  string `json:"duration"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

// ReadMediaFieldsFromFile extracts metadata by reading the file directly from the disk.
func (c *FfmpegConverter) ReadMediaFieldsFromFile(ctx context.Context, filepath string, mediaType repo.MediaType) (repo.MediaFields, error) {
	if !mediaType.SupportsAutoProcessing() {
		return repo.MediaFields{}, nil
	}
	return c.runFFprobe(ctx, filepath, mediaType)
}

// ReadMediaFieldsFromStream extracts metadata purely in-memory by exposing the stream
// via the internal HTTP loopback server.
func (c *FfmpegConverter) ReadMediaFieldsFromStream(ctx context.Context, inputData io.ReadSeeker, mediaType repo.MediaType) (repo.MediaFields, error) {
	if !mediaType.SupportsAutoProcessing() {
		return repo.MediaFields{}, nil
	}
	if path, ok := localFilePath(inputData); ok {
		return c.runFFprobe(ctx, path, mediaType)
	}

	id, fullURL, err := c.localServer.Register(ctx, inputData, 2*time.Minute)
	if err != nil {
		return repo.MediaFields{}, fmt.Errorf("failed to register stream: %w", err)
	}
	defer c.localServer.Unregister(id)

	return c.runFFprobe(ctx, fullURL, mediaType)
}

// runFFprobe contains the core execution logic shared by both file and stream inputs.
func (c *FfmpegConverter) runFFprobe(ctx context.Context, inputSource string, mediaType repo.MediaType) (repo.MediaFields, error) {
	probePath, err := c.GetFFprobePath()
	if err != nil {
		return repo.MediaFields{}, fmt.Errorf("ffprobe is not available: %w", err)
	}

	args := []string{
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		"-i", inputSource,
	}

	// Bind the ffprobe process to the provided context
	cmd := exec.CommandContext(ctx, probePath, args...)

	var stdout bytes.Buffer
	var stderr limitedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		c.logger.Error("ffprobe extraction failed", "error", err, "stderr", stderr.String(), "source", inputSource)
		return repo.MediaFields{}, fmt.Errorf("ffprobe error: %w", err)
	}

	// Parse the ffprobe JSON output
	var probe ffprobeOutput
	if err := json.Unmarshal(stdout.Bytes(), &probe); err != nil {
		return repo.MediaFields{}, fmt.Errorf("failed to parse ffprobe json: %w", err)
	}

	return extractFields(probe, mediaType)
}

// extractFields parses the JSON output and maps it to typed MediaFields based on mediaType.
func extractFields(probe ffprobeOutput, mediaType repo.MediaType) (repo.MediaFields, error) {
	var width, height uint64
	var duration float64
	var channels uint8

	for _, s := range probe.Streams {
		if s.CodecType == "video" {
			if s.Width > 0 && width == 0 {
				width = uint64(s.Width)
			}
			if s.Height > 0 && height == 0 {
				height = uint64(s.Height)
			}
			if s.Duration != "" {
				if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && d > 0 && duration == 0 {
					duration = d
				}
			}
		}
		if s.CodecType == "audio" {
			if s.Channels > 0 && channels == 0 {
				if s.Channels > math.MaxUint8 {
					channels = math.MaxUint8
				} else {
					channels = uint8(s.Channels)
				}
			}
			if s.Duration != "" {
				if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && d > 0 && duration == 0 {
					duration = d
				}
			}
		}
	}
	if probe.Format.Duration != "" {
		if d, err := strconv.ParseFloat(probe.Format.Duration, 64); err == nil && d > 0 {
			duration = d
		}
	}

	switch mediaType {
	case repo.MediaTypeImage:
		return repo.MediaFields{Width: width, Height: height}, nil
	case repo.MediaTypeVideo:
		return repo.MediaFields{Width: width, Height: height, Duration: duration}, nil
	case repo.MediaTypeAudio:
		return repo.MediaFields{Duration: duration, Channels: channels}, nil
	case repo.MediaTypeGeneric:
		return repo.MediaFields{}, nil
	default:
		return repo.MediaFields{}, fmt.Errorf("unsupported media type for metadata extraction: %s", mediaType)
	}
}
