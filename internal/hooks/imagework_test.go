package hooks

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/filesystem"

	"github.com/grantstephens/gather/internal/testutil"
)

func TestImagesAreConvertedOneAtATime(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	RegisterImageConversionHooks(app)

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	file, err := filesystem.NewFileFromBytes(buf.Bytes(), "a.png")
	if err != nil {
		t.Fatal(err)
	}
	events, err := app.FindCollectionByNameOrId("events")
	if err != nil {
		t.Fatal(err)
	}
	record := core.NewRecord(events)
	record.Load(map[string]any{"title": "a", "status": "pending", "start_datetime": "2027-01-01 10:00:00.000Z", "image": file})

	imageWork.Lock()
	done := make(chan error)
	go func() { done <- app.Save(record) }()
	select {
	case <-done:
		t.Error("converted while another conversion was running")
		imageWork.Unlock()
	case <-time.After(300 * time.Millisecond):
		imageWork.Unlock()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
