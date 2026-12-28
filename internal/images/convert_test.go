package images_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"testing"

	"golang.org/x/image/webp"

	"github.com/grantstephens/gather/internal/images"
)

// A phone held upright usually stores a landscape picture plus an EXIF tag
// saying how to turn it. The WebP copy has no EXIF, so it has to be turned.
func TestConvertToWebPAppliesEXIFOrientation(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 40, 20)), nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte{
		0xFF, 0xE1, 0x00, 0x22, // APP1, 34 bytes
		'E', 'x', 'i', 'f', 0, 0,
		'M', 'M', 0, 42, 0, 0, 0, 8, // big-endian TIFF, first IFD at 8
		0, 1, // one entry
		0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0, // Orientation = rotate 90 CW
		0, 0, 0, 0, // no next IFD
	}
	photo := append(append([]byte{0xFF, 0xD8}, exif...), buf.Bytes()[2:]...)

	out, name, err := images.ConvertToWebP(bytes.NewReader(photo), "photo.jpg", 85, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if name != "photo.webp" || cfg.Width != 20 || cfg.Height != 40 {
		t.Errorf("got %s %dx%d, want photo.webp 20x40", name, cfg.Width, cfg.Height)
	}
}

func TestConvertToWebPScalesDownSidesWebPCannotHold(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 17000, 10))); err != nil {
		t.Fatal(err)
	}
	out, name, err := images.ConvertToWebP(&buf, "wide.png", 85, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if name != "wide.webp" || cfg.Width != 16383 {
		t.Errorf("got %s %dx%d, want wide.webp 16383 wide", name, cfg.Width, cfg.Height)
	}
}

func TestStripWebPMetadata(t *testing.T) {
	riff := func(chunks string) []byte {
		return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(4+len(chunks))), "WEBP"+chunks...)
	}
	// flags: ICC, alpha, EXIF and XMP
	const header, pixels = "VP8X\x0a\x00\x00\x00", "VP8 \x02\x00\x00\x00ab"
	const rest = "\x00\x00\x00\x00\x00\x00\x00\x00\x00"
	in := riff(header + "\x3c" + rest + "EXIF\x03\x00\x00\x00gps\x00" + pixels + "XMP \x02\x00\x00\x00xm")
	want := riff(header + "\x30" + rest + pixels)
	if got := images.StripWebPMetadata(in); !bytes.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := images.StripWebPMetadata(want); !bytes.Equal(got, want) {
		t.Errorf("a clean file changed: %q", got)
	}
}
