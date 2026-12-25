package cover

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/NickAwrist/music-hub/internal/fault"
)

type uses []string

func (u *uses) CoversInUse(context.Context) ([]string, error) { return *u, nil }

func picture(t *testing.T, side int, shade uint8, encode func(io.Writer, image.Image) error) []byte {
	t.Helper()
	m := image.NewGray(image.Rect(0, 0, side, side))
	m.Set(0, 0, color.Gray{Y: shade})
	var b bytes.Buffer
	if err := encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func asJPEG(w io.Writer, m image.Image) error { return jpeg.Encode(w, m, nil) }

func TestKeepAndSweep(t *testing.T) {
	used := &uses{}
	dir := filepath.Join(t.TempDir(), "covers")
	s, err := NewStore(dir, used)
	if err != nil {
		t.Fatal(err)
	}
	keep := func(raw []byte) (name string) {
		t.Helper()
		if err := s.Keep(raw, func(n string) error { name, *used = n, append(*used, n); return nil }); err != nil {
			t.Fatal(err)
		}
		return name
	}
	first, second := picture(t, 8, 1, asJPEG), picture(t, 8, 200, png.Encode)
	one, two := keep(first), keep(second)
	if filepath.Ext(one) != ".jpg" || filepath.Ext(two) != ".png" || keep(first) != one {
		t.Errorf("names: %s, %s", one, two)
	}
	f, err := s.Open(one)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if raw, err := io.ReadAll(f); err != nil || !bytes.Equal(raw, first) {
		t.Errorf("the image was changed, %v", err)
	}

	*used = uses{two}
	if err := os.WriteFile(filepath.Join(dir, "new-123"), nil, 0o600); err != nil { // left by a crash
		t.Fatal(err)
	}
	if err := s.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 1 || files[0].Name() != two {
		t.Errorf("left: %v", files)
	}
	for _, name := range []string{one, "../hub.db", "", "new-123"} {
		if _, err := s.Open(name); !errors.Is(err, fault.NotFound) {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestBadImages(t *testing.T) {
	whole := picture(t, 64, 1, asJPEG)
	for name, raw := range map[string][]byte{
		"empty":     nil,
		"text":      []byte("<svg></svg>"),
		"another":   picture(t, 8, 1, func(w io.Writer, m image.Image) error { return gif.Encode(w, m, nil) }),
		"cut short": whole[:len(whole)-20],
		"too wide":  picture(t, maxSide+1, 1, png.Encode),
		"too big":   append(bytes.Clone(whole), make([]byte, maxBytes)...),
	} {
		if _, err := Name(raw); !errors.Is(err, fault.InvalidRequest) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestKeepWithoutAUse(t *testing.T) {
	used := &uses{}
	dir := t.TempDir()
	s, err := NewStore(dir, used)
	if err != nil {
		t.Fatal(err)
	}
	refused := fault.New(fault.AlreadyExists, "test", "It has one.")
	refuse := func(string) error { return refused }
	raw := picture(t, 8, 1, asJPEG)
	if err := s.Keep(raw, refuse); !errors.Is(err, fault.AlreadyExists) {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("a refused image stayed: %v", files)
	}
	if err := s.Keep(raw, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(raw, refuse); !errors.Is(err, fault.AlreadyExists) {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 1 {
		t.Error("refusing an image took it from where it is used")
	}
}
