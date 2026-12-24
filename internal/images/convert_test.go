package images_test

import (
	"bytes"
	"image"
	"image/jpeg"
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
