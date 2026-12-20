package repository_test

import (
	"encoding/json"
	"testing"

	repo "mediahub_oss/internal/repository"
)

func TestMediaType_StringAndValidity(t *testing.T) {
	tests := []struct {
		mt       repo.MediaType
		str      string
		valid    bool
		autoProc bool
	}{
		{repo.MediaTypeUnknown, "unknown", false, false},
		{repo.MediaTypeImage, "image", true, true},
		{repo.MediaTypeAudio, "audio", true, true},
		{repo.MediaTypeVideo, "video", true, true},
		{repo.MediaTypeGeneric, "generic", true, false},
		{repo.MediaType(99), "unknown", false, false},
	}

	for _, tc := range tests {
		if got := tc.mt.String(); got != tc.str {
			t.Errorf("MediaType(%d).String() = %q, want %q", tc.mt, got, tc.str)
		}
		if got := tc.mt.IsValid(); got != tc.valid {
			t.Errorf("MediaType(%d).IsValid() = %v, want %v", tc.mt, got, tc.valid)
		}
		if got := tc.mt.SupportsAutoProcessing(); got != tc.autoProc {
			t.Errorf("MediaType(%d).SupportsAutoProcessing() = %v, want %v", tc.mt, got, tc.autoProc)
		}
	}
}

func TestParseMediaTypeAndList(t *testing.T) {
	cases := map[string]repo.MediaType{
		"image": repo.MediaTypeImage, "IMG": repo.MediaTypeImage, " images ": repo.MediaTypeImage,
		"audio": repo.MediaTypeAudio, "aud": repo.MediaTypeAudio,
		"video": repo.MediaTypeVideo, "vid": repo.MediaTypeVideo, "VIDEOS": repo.MediaTypeVideo,
		"generic": repo.MediaTypeGeneric, "gen": repo.MediaTypeGeneric, "other": repo.MediaTypeGeneric,
		"file": repo.MediaTypeGeneric, "files": repo.MediaTypeGeneric, "bin": repo.MediaTypeGeneric, "binary": repo.MediaTypeGeneric,
	}
	for input, want := range cases {
		got, ok := repo.ParseMediaType(input)
		if !ok || got != want {
			t.Errorf("ParseMediaType(%q) = (%v, %v), want (%v, true)", input, got, ok, want)
		}
	}

	if _, ok := repo.ParseMediaType("pdf"); ok {
		t.Errorf("expected ParseMediaType(\"pdf\") to fail")
	}

	list, err := repo.ParseMediaTypeList("img, video, IMAGE, other")
	if err != nil {
		t.Fatalf("ParseMediaTypeList failed: %v", err)
	}
	if len(list) != 3 || list[0] != repo.MediaTypeImage || list[1] != repo.MediaTypeVideo || list[2] != repo.MediaTypeGeneric {
		t.Fatalf("unexpected list: %v", list)
	}

	if list, err := repo.ParseMediaTypeList("   "); err != nil || len(list) != 0 {
		t.Fatalf("expected empty list for whitespace, got (%v, %v)", list, err)
	}
	if _, err := repo.ParseMediaTypeList("img,,video"); err == nil {
		t.Errorf("expected error for empty list element")
	}
	if _, err := repo.ParseMediaTypeList("img,bogus"); err == nil {
		t.Errorf("expected error for invalid alias")
	}
}

func TestMediaType_SQLAndJSON(t *testing.T) {
	var mt repo.MediaType
	if err := mt.Scan(int64(3)); err != nil || mt != repo.MediaTypeVideo {
		t.Fatalf("Scan(3) = (%v, %v)", mt, err)
	}
	if val, err := mt.Value(); err != nil || val != int64(3) {
		t.Fatalf("Value() = (%v, %v)", val, err)
	}
	if err := mt.Scan(int64(0)); err == nil {
		t.Errorf("expected Scan(0) to fail")
	}
	if _, err := repo.MediaTypeUnknown.Value(); err == nil {
		t.Errorf("expected MediaTypeUnknown.Value() to fail")
	}

	raw, err := json.Marshal(repo.MediaTypeGeneric)
	if err != nil || string(raw) != `"generic"` {
		t.Fatalf("Marshal = (%s, %v)", raw, err)
	}
	var decoded repo.MediaType
	if err := json.Unmarshal([]byte(`"img"`), &decoded); err != nil || decoded != repo.MediaTypeImage {
		t.Fatalf("Unmarshal = (%v, %v)", decoded, err)
	}
}

func TestMediaFields_JSONAndHelpers(t *testing.T) {
	mf := repo.MediaFields{Width: 640, Height: 480}
	if mf.IsMissingFor(repo.MediaTypeImage) {
		t.Errorf("expected image fields not missing")
	}
	if !mf.IsMissingFor(repo.MediaTypeVideo) {
		t.Errorf("expected video fields missing duration")
	}
	if (repo.MediaFields{}).IsMissingFor(repo.MediaTypeGeneric) {
		t.Errorf("generic should never report missing fields")
	}

	b, err := json.Marshal(repo.MediaFields{})
	if err != nil || string(b) != "{}" {
		t.Fatalf("empty MediaFields JSON = %s, err=%v", b, err)
	}
}
