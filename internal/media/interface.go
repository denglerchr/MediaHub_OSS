package media

import (
	"context"
	"io"
	"os"

	repo "mediahub_oss/internal/repository"
)

type MediaConverter interface {
	// --- Capabilities ---
	IsFFmpegAvailable() bool
	GetOutputMimeTypes(mediaType repo.MediaType) []string
	CanCreatePreview(inputMimeType string) bool
	CanConvert(inputMimeType string, opts ConversionOptions) ConversionCheck

	// --- File Conversion ---
	// ConvertStreamToFile: Converts input stream into an optimized temp file and returns an open file handle.
	ConvertStreamToFile(ctx context.Context, inputData io.ReadSeeker, inputMimeType string, opts ConversionOptions) (*os.File, error)

	// ConvertFile: For large files or videos. Pure disk-to-disk direct I/O.
	ConvertFile(ctx context.Context, inputPath string, outputPath string, inputMimeType string, opts ConversionOptions) error

	// --- Metadata Extraction ---
	// ReadMediaFieldsFromStream: Uses HTTP loopback to extract metadata from RAM.
	ReadMediaFieldsFromStream(ctx context.Context, inputData io.ReadSeeker, mediaType repo.MediaType) (repo.MediaFields, error)

	// ReadMediaFieldsFromFile: Direct disk read. Extremely fast for large files.
	ReadMediaFieldsFromFile(ctx context.Context, filepath string, mediaType repo.MediaType) (repo.MediaFields, error)

	// --- Preview Generation ---
	// CreatePreviewFromStream: Uses HTTP loopback. Pipes WEBP bytes to output.
	CreatePreviewFromStream(ctx context.Context, inputData io.ReadSeeker, outputWriter io.Writer, inputMimeType string) error

	// CreatePreviewFromFile: Reads direct from disk. Pipes WEBP bytes to output.
	CreatePreviewFromFile(ctx context.Context, filepath string, outputWriter io.Writer, inputMimeType string) error
}
