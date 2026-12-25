package hooks_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color/palette"
	"image/gif"
	"image/png"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/filesystem"

	"github.com/grantstephens/gather/internal/hooks"
	"github.com/grantstephens/gather/internal/testutil"
)

func upload(t *testing.T, name string, data []byte) *filesystem.File {
	t.Helper()
	f, err := filesystem.NewFileFromBytes(data, name)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// pngHeader is a tiny PNG that claims to be w by h pixels
func pngHeader(t *testing.T, w, h uint32) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	// signature (8), IHDR length (4), then the checksummed "IHDR", width, height, ...
	binary.BigEndian.PutUint32(data[16:], w)
	binary.BigEndian.PutUint32(data[20:], h)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func TestImagesOver50MegapixelsAreRefused(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	hooks.RegisterImageConversionHooks(app)

	users, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		t.Fatal(err)
	}
	user := core.NewRecord(users)
	user.SetEmail("big@example.com")
	user.SetPassword("password123")

	for field, record := range map[string]*core.Record{
		"image":  saveEvent(t, app, "published"),
		"avatar": user,
	} {
		record.Set(field, upload(t, "huge.png", pngHeader(t, 8000, 6251)))
		if err := app.Save(record); err == nil || !strings.Contains(err.Error(), "50 megapixels") {
			t.Errorf("%s: over the limit: %v", field, err)
		}
		record.Set(field, upload(t, "limit.png", pngHeader(t, 8000, 6250)))
		if err := app.Save(record); err != nil {
			t.Errorf("%s: at the limit: %v", field, err)
		}
	}
}

func TestAnimatedGIFIsRefusedWithoutLosingTheEvent(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	hooks.RegisterImageConversionHooks(app)

	frame := image.NewPaletted(image.Rect(0, 0, 2, 2), palette.Plan9)
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{1, 1}}); err != nil {
		t.Fatal(err)
	}

	event := saveEvent(t, app, "published")
	for name, data := range map[string][]byte{
		"whole":     buf.Bytes(),
		"cut short": buf.Bytes()[:buf.Len()-1],
	} {
		event.Set("image", upload(t, "party.gif", data))
		if err := app.Save(event); err == nil {
			t.Errorf("%s: animated GIF was accepted", name)
		}
		if _, err := app.FindRecordById("events", event.Id); err != nil {
			t.Fatalf("%s: the event was deleted: %v", name, err)
		}
	}
}

func TestEventImageGetsWebPCardThumbnails(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	hooks.RegisterImageConversionHooks(app)

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 900, 700))); err != nil {
		t.Fatal(err)
	}
	col, err := app.FindCollectionByNameOrId("events")
	if err != nil {
		t.Fatal(err)
	}
	event := core.NewRecord(col)
	event.Load(map[string]any{
		"title": "Fair", "description": "d", "status": "published",
		"start_datetime": "2027-06-15 18:00:00.000Z",
		"image":          upload(t, "poster.png", buf.Bytes()),
	})
	if err := app.Save(event); err != nil {
		t.Fatal(err)
	}

	fsys, err := app.NewFilesystem()
	if err != nil {
		t.Fatal(err)
	}
	defer fsys.Close()
	name := event.GetString("image")
	// the sizes EventCard.tsx puts in its srcset
	for _, size := range []string{"200x150", "400x300"} {
		path := event.BaseFilesPath() + "/thumbs_" + name + "/" + size + "_" + name
		if ok, err := fsys.Exists(path); err != nil || !ok {
			t.Errorf("no %s WebP thumbnail: %v", size, err)
		}
	}
}
