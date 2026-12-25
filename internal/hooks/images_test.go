package hooks_test

import (
	"bytes"
	"image"
	"image/color/palette"
	"image/gif"
	"image/png"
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
