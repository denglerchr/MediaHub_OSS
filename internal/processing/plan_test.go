package processing

import (
	"context"
	"io"
	"os"
	"testing"

	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
)

type mockConverter struct {
	lastPreviewMimeCheck string
	canPreviewFunc       func(mime string) bool
	canConvertFunc       func(inputMime string, opts media.ConversionOptions) media.ConversionCheck
}

func (m *mockConverter) IsFFmpegAvailable() bool { return true }

func (m *mockConverter) GetOutputMimeTypes(mediaType repo.MediaType) []string {
	switch mediaType {
	case repo.MediaTypeAudio:
		return []string{"audio/mpeg", "audio/flac"}
	case repo.MediaTypeImage:
		return []string{"image/webp", "image/png"}
	case repo.MediaTypeVideo:
		return []string{"video/mp4"}
	default:
		return nil
	}
}

func (m *mockConverter) CanCreatePreview(inputMimeType string) bool {
	m.lastPreviewMimeCheck = inputMimeType
	if m.canPreviewFunc != nil {
		return m.canPreviewFunc(inputMimeType)
	}
	return true
}

func (m *mockConverter) CanConvert(inputMimeType string, opts media.ConversionOptions) media.ConversionCheck {
	if m.canConvertFunc != nil {
		return m.canConvertFunc(inputMimeType, opts)
	}
	if inputMimeType == opts.TargetMimeType && opts.Width == 0 && opts.Height == 0 {
		return media.ConversionCheck{CanConvert: true, NeedsConversion: false}
	}
	return media.ConversionCheck{CanConvert: true, NeedsConversion: true}
}

func (m *mockConverter) ConvertStreamToFile(ctx context.Context, inputData io.ReadSeeker, inputMimeType string, opts media.ConversionOptions) (*os.File, error) {
	tmp, err := os.CreateTemp("", "mock-stream-*.tmp")
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(tmp, inputData)
	if err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return nil, err
	}
	tmp.Seek(0, io.SeekStart)
	return tmp, nil
}

func (m *mockConverter) ConvertFile(ctx context.Context, inputPath string, outputPath string, inputMimeType string, opts media.ConversionOptions) error {
	return nil
}

func (m *mockConverter) ReadMediaFieldsFromStream(ctx context.Context, inputData io.ReadSeeker, mediaType repo.MediaType) (repo.MediaFields, error) {
	return repo.MediaFields{}, nil
}

func (m *mockConverter) ReadMediaFieldsFromFile(ctx context.Context, filepath string, mediaType repo.MediaType) (repo.MediaFields, error) {
	return repo.MediaFields{}, nil
}

func (m *mockConverter) CreatePreviewFromStream(ctx context.Context, inputData io.ReadSeeker, outputWriter io.Writer, inputMimeType string) error {
	return nil
}

func (m *mockConverter) CreatePreviewFromFile(ctx context.Context, filepath string, outputWriter io.Writer, inputMimeType string) error {
	return nil
}

func TestDetermineConversionPlan(t *testing.T) {
	mc := &mockConverter{}
	db := repo.Database{
		Config: repo.DatabaseConfig{
			Audio: repo.MediaTypeConfig{
				Allowed:        true,
				CreatePreview:  false,
				AutoConversion: "audio/mpeg",
			},
		},
	}

	plan, err := DetermineConversionPlan(mc, db, "audio/wav", "recording.wav", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if plan.InitFileName != "recording.wav" {
		t.Errorf("InitFileName = %q; want %q", plan.InitFileName, "recording.wav")
	}
	if plan.FinalFileName != "recording.mp3" {
		t.Errorf("FinalFileName = %q; want %q", plan.FinalFileName, "recording.mp3")
	}
	if plan.InitMimeType != "audio/wav" {
		t.Errorf("InitMimeType = %q; want %q", plan.InitMimeType, "audio/wav")
	}
	if plan.ResultMimeType != "audio/mpeg" {
		t.Errorf("ResultMimeType = %q; want %q", plan.ResultMimeType, "audio/mpeg")
	}
}

func TestDeterminePlanForEntry(t *testing.T) {
	mc := &mockConverter{}
	db := repo.Database{
		Config: repo.DatabaseConfig{
			Audio: repo.MediaTypeConfig{
				Allowed:        true,
				CreatePreview:  false,
				AutoConversion: "audio/mpeg",
			},
		},
	}
	entry := repo.Entry{
		FileName: "song.wav",
		MimeType: "audio/wav",
	}

	plan := DeterminePlanForEntry(mc, db, entry)
	if plan.InitFileName != "song.wav" {
		t.Errorf("InitFileName = %q; want %q", plan.InitFileName, "song.wav")
	}
	if plan.FinalFileName != "song.mp3" {
		t.Errorf("FinalFileName = %q; want %q", plan.FinalFileName, "song.mp3")
	}
}

func TestDeterminePlan_ShorthandAutoConversionNormalized(t *testing.T) {
	mc := &mockConverter{}
	db := repo.Database{
		Config: repo.DatabaseConfig{
			Audio: repo.MediaTypeConfig{
				Allowed:        true,
				CreatePreview:  false,
				AutoConversion: "flac",
			},
		},
	}

	plan, err := DetermineConversionPlan(mc, db, "audio/wav", "track.wav", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if plan.TargetMimeType != "audio/flac" {
		t.Errorf("TargetMimeType = %q; want %q", plan.TargetMimeType, "audio/flac")
	}
	if plan.ResultMimeType != "audio/flac" {
		t.Errorf("ResultMimeType = %q; want %q", plan.ResultMimeType, "audio/flac")
	}
	if plan.FinalFileName != "track.flac" {
		t.Errorf("FinalFileName = %q; want %q", plan.FinalFileName, "track.flac")
	}

	entryPlan := DeterminePlanForEntry(mc, db, repo.Entry{
		FileName: "track.wav",
		MimeType: "wav",
	})
	if entryPlan.InitMimeType != "audio/wav" {
		t.Errorf("InitMimeType = %q; want %q", entryPlan.InitMimeType, "audio/wav")
	}
	if entryPlan.TargetMimeType != "audio/flac" {
		t.Errorf("TargetMimeType = %q; want %q", entryPlan.TargetMimeType, "audio/flac")
	}
	if entryPlan.ResultMimeType != "audio/flac" {
		t.Errorf("ResultMimeType = %q; want %q", entryPlan.ResultMimeType, "audio/flac")
	}
	if entryPlan.FinalFileName != "track.flac" {
		t.Errorf("FinalFileName = %q; want %q", entryPlan.FinalFileName, "track.flac")
	}
}

func TestDeterminePlan_CanGenPreviewUsesResultMimeType(t *testing.T) {
	mc := &mockConverter{
		canPreviewFunc: func(mime string) bool {
			// Simulate a converter that can preview image/png (result) but not image/jpeg (input).
			return mime == "image/png"
		},
	}
	db := repo.Database{
		Config: repo.DatabaseConfig{
			Image: repo.MediaTypeConfig{
				Allowed:        true,
				CreatePreview:  true,
				AutoConversion: "image/png",
			},
		},
	}

	plan, err := DetermineConversionPlan(mc, db, "image/jpeg", "scan.jpg", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mc.lastPreviewMimeCheck != "image/png" {
		t.Errorf("CanCreatePreview called with %q; want %q (ResultMimeType)", mc.lastPreviewMimeCheck, "image/png")
	}
	if !plan.CanGenPreview {
		t.Errorf("expected CanGenPreview = true when ResultMimeType supports preview")
	}
	if !plan.NeedsSlot() {
		t.Errorf("expected NeedsSlot() = true when conversion/preview is active")
	}
}

func TestDetermineConversionPlan_CannotConvertReturnsError(t *testing.T) {
	mc := &mockConverter{
		canConvertFunc: func(inputMime string, opts media.ConversionOptions) media.ConversionCheck {
			return media.ConversionCheck{CanConvert: false, NeedsConversion: true}
		},
	}
	db := repo.Database{
		Config: repo.DatabaseConfig{
			Image: repo.MediaTypeConfig{
				Allowed:        true,
				AutoConversion: "image/webp",
			},
		},
	}

	_, err := DetermineConversionPlan(mc, db, "image/jpeg", "photo.jpg", "")
	if err == nil {
		t.Fatal("expected error from DetermineConversionPlan when NeedsConversion && !CanConvert, got nil")
	}

	// Strict disjoint classification: disabling image while generic=true must reject image/jpeg,
	// and image/svg+xml must classify as generic.
	disjointDB := repo.Database{
		Config: repo.DatabaseConfig{
			Image:   repo.MediaTypeConfig{Allowed: false},
			Generic: repo.GenericMediaConfig{Allowed: true},
		},
	}
	if _, err := DetermineConversionPlan(mc, disjointDB, "image/jpeg", "photo.jpg", ""); err == nil {
		t.Fatal("expected ErrBadMimeType when image disallowed despite generic enabled")
	}
	svgPlan, err := DetermineConversionPlan(mc, disjointDB, "image/svg+xml", "vector.svg", "")
	if err != nil {
		t.Fatalf("expected image/svg+xml to classify as generic, got err=%v", err)
	}
	if svgPlan.MediaType != repo.MediaTypeGeneric {
		t.Fatalf("expected SVG MediaTypeGeneric, got %v", svgPlan.MediaType)
	}
}

func TestDetermineConversionPlan_UploadMimeAliasesAndExtensionFallback(t *testing.T) {
	mc := &mockConverter{}
	db := repo.Database{
		Config: repo.DatabaseConfig{
			Audio:   repo.MediaTypeConfig{Allowed: true},
			Video:   repo.MediaTypeConfig{Allowed: true},
			Generic: repo.GenericMediaConfig{Allowed: true},
		},
	}

	m4aPlan, err := DetermineConversionPlan(mc, db, "audio/x-m4a", "memo.m4a", "")
	if err != nil {
		t.Fatalf("unexpected error for audio/x-m4a: %v", err)
	}
	if m4aPlan.MediaType != repo.MediaTypeAudio || m4aPlan.InitMimeType != "audio/mp4" {
		t.Fatalf("audio/x-m4a got (%v, %q), want (audio, audio/mp4)", m4aPlan.MediaType, m4aPlan.InitMimeType)
	}

	aviPlan, err := DetermineConversionPlan(mc, db, "video/avi", "clip.avi", "")
	if err != nil {
		t.Fatalf("unexpected error for video/avi: %v", err)
	}
	if aviPlan.MediaType != repo.MediaTypeVideo || aviPlan.InitMimeType != "video/x-msvideo" {
		t.Fatalf("video/avi got (%v, %q), want (video, video/x-msvideo)", aviPlan.MediaType, aviPlan.InitMimeType)
	}

	mkvPlan, err := DetermineConversionPlan(mc, db, "application/octet-stream", "capture.mkv", "")
	if err != nil {
		t.Fatalf("unexpected error for octet-stream .mkv: %v", err)
	}
	if mkvPlan.MediaType != repo.MediaTypeVideo || mkvPlan.InitMimeType != "video/x-matroska" {
		t.Fatalf("octet-stream .mkv got (%v, %q), want (video, video/x-matroska)", mkvPlan.MediaType, mkvPlan.InitMimeType)
	}

	userNamePlan, err := DetermineConversionPlan(mc, db, "application/octet-stream", "", "voice.m4a")
	if err != nil {
		t.Fatalf("unexpected error for octet-stream with userFileName voice.m4a: %v", err)
	}
	if userNamePlan.MediaType != repo.MediaTypeAudio || userNamePlan.InitMimeType != "audio/mp4" {
		t.Fatalf("octet-stream userFileName voice.m4a got (%v, %q), want (audio, audio/mp4)", userNamePlan.MediaType, userNamePlan.InitMimeType)
	}

	binPlan, err := DetermineConversionPlan(mc, db, "application/octet-stream", "blob.bin", "")
	if err != nil {
		t.Fatalf("unexpected error for octet-stream .bin: %v", err)
	}
	if binPlan.MediaType != repo.MediaTypeGeneric || binPlan.InitMimeType != "application/octet-stream" {
		t.Fatalf("octet-stream .bin got (%v, %q), want (generic, application/octet-stream)", binPlan.MediaType, binPlan.InitMimeType)
	}

	if ext := GetExtensionForMimeType("audio/x-m4a"); ext != ".m4a" {
		t.Errorf("GetExtensionForMimeType(audio/x-m4a) = %q, want .m4a", ext)
	}
	if ext := GetExtensionForMimeType("video/avi"); ext != ".avi" {
		t.Errorf("GetExtensionForMimeType(video/avi) = %q, want .avi", ext)
	}
	if ext := GetExtensionForMimeType("video/x-matroska"); ext != ".mkv" {
		t.Errorf("GetExtensionForMimeType(video/x-matroska) = %q, want .mkv", ext)
	}
}
