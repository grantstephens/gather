package hooks

import (
	"bytes"
	"image"
	"io"
	"log"
	"path/filepath"
	"sync"

	validation "github.com/pocketbase/ozzo-validation/v4"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/filesystem"

	"github.com/grantstephens/gather/internal/images"
)

// maxImagePixels bounds the memory spent decoding an upload, since a small file
// can declare enormous dimensions. 50 megapixel phone cameras fit.
const maxImagePixels = 50_000_000

// imageWork lets one image be converted at a time in the whole process: decoding
// a single one can take most of a gigabyte.
var imageWork sync.Mutex

// RegisterImageConversionHooks registers hooks to convert uploaded images to WebP
func RegisterImageConversionHooks(app core.App) {
	// Every file field, as any of them can be asked for a thumbnail
	app.OnRecordValidate().BindFunc(refuseHugeImage)
	app.OnRecordValidate().BindFunc(stripUploadMetadata)

	// An animation can't be converted. Refuse it before anything is saved.
	app.OnRecordValidate("events", "settings").BindFunc(refuseAnimatedGIF)

	app.OnRecordValidate("events").BindFunc(refuseSVG)

	app.OnRecordAfterCreateSuccess("events").BindFunc(func(e *core.RecordEvent) error {
		return convertAndReplaceImage(e, "image")
	})

	app.OnRecordAfterUpdateSuccess("events").BindFunc(func(e *core.RecordEvent) error {
		return convertAndReplaceImage(e, "image")
	})

	app.OnRecordAfterCreateSuccess("settings").BindFunc(func(e *core.RecordEvent) error {
		return convertAndReplaceImage(e, "favicon")
	})

	app.OnRecordAfterUpdateSuccess("settings").BindFunc(func(e *core.RecordEvent) error {
		return convertAndReplaceImage(e, "favicon")
	})

	// Serve pre-generated WebP thumbnails instead of PocketBase's PNG thumbnails
	app.OnFileDownloadRequest().BindFunc(func(e *core.FileDownloadRequestEvent) error {
		return serveWebPThumbnail(e)
	})
}

// refuseHugeImage fails validation of a newly uploaded image too large to
// process. Only its header is read.
func refuseHugeImage(e *core.RecordEvent) error {
	for _, field := range e.Record.Collection().Fields {
		if field.Type() != core.FieldTypeFile {
			continue
		}
		name := field.GetName()
		for _, file := range e.Record.GetUnsavedFiles(name) {
			r, err := file.Reader.Open()
			if err != nil {
				return err
			}
			config, _, err := image.DecodeConfig(r)
			r.Close()
			// an error means it isn't an image we decode, which the field's own checks handle
			if err == nil && int64(config.Width)*int64(config.Height) > maxImagePixels {
				return validation.Errors{name: validation.NewError("validation_image_too_large",
					"Images can be at most 50 megapixels - please upload a smaller one")}
			}
		}
	}
	return e.Next()
}

// stripUploadMetadata removes EXIF and XMP, which can hold a GPS position, from
// newly uploaded WebP files. Other formats lose it when they are converted.
func stripUploadMetadata(e *core.RecordEvent) error {
	for _, field := range e.Record.Collection().Fields {
		if field.Type() != core.FieldTypeFile {
			continue
		}
		for _, file := range e.Record.GetUnsavedFiles(field.GetName()) {
			if err := stripWebPFile(file); err != nil {
				return err
			}
		}
	}
	return e.Next()
}

func stripWebPFile(file *filesystem.File) error {
	r, err := file.Reader.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || !images.IsWebP(header[:]) {
		return nil // not a WebP
	}
	rest, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	data := append(header[:], rest...)
	if stripped := images.StripWebPMetadata(data); len(stripped) != len(data) {
		file.Reader = &filesystem.BytesReader{Bytes: stripped}
		file.Size = int64(len(stripped))
	}
	return nil
}

// refuseSVG fails validation of an event image named .svg. The type check looks
// at the content, so a PNG with that name would otherwise pass.
func refuseSVG(e *core.RecordEvent) error {
	for _, file := range e.Record.GetUnsavedFiles("image") {
		if filepath.Ext(file.Name) == ".svg" {
			return validation.Errors{"image": validation.NewError("validation_svg_image",
				"SVG images are not supported - please upload a JPEG, PNG, WebP or GIF")}
		}
	}
	return e.Next()
}

// refuseAnimatedGIF fails validation of a newly uploaded animated GIF
func refuseAnimatedGIF(e *core.RecordEvent) error {
	field := "image"
	if e.Record.Collection().Name == "settings" {
		field = "favicon"
	}
	for _, file := range e.Record.GetUnsavedFiles(field) {
		r, err := file.Reader.Open()
		if err != nil {
			return err
		}
		animated, err := images.IsAnimatedGIF(r)
		r.Close()
		// an error means it isn't a readable GIF, which the field's own checks handle
		if err == nil && animated {
			return validation.Errors{field: validation.NewError("validation_animated_gif",
				"Animated GIFs are not supported - please upload a static image")}
		}
	}
	return e.Next()
}

// convertAndReplaceImage converts saved images to WebP and replaces them
func convertAndReplaceImage(e *core.RecordEvent, fieldName string) error {
	convertImage(e, fieldName)
	return e.Next()
}

// convertImage does the work of convertAndReplaceImage. A failure is logged and
// leaves the upload as it was, without failing the request.
func convertImage(e *core.RecordEvent, fieldName string) {
	// Get the current filename(s) from the record
	filename := e.Record.GetString(fieldName)

	// Nothing uploaded, already WebP, or a vector favicon
	if ext := filepath.Ext(filename); filename == "" || ext == ".webp" || ext == ".svg" {
		return
	}

	imageWork.Lock()
	defer imageWork.Unlock()

	// Get filesystem
	fs, err := e.App.NewFilesystem()
	if err != nil {
		log.Printf("Failed to get filesystem: %v", err)
		return
	}
	defer fs.Close()

	// Build file path
	basePath := e.Record.BaseFilesPath()
	filePath := basePath + "/" + filename

	// Read the original file
	fileHandle, err := fs.GetReader(filePath)
	if err != nil {
		log.Printf("Failed to open file %s: %v", filePath, err)
		return // File might not exist yet, skip
	}

	fileData, err := io.ReadAll(fileHandle)
	fileHandle.Close()
	if err != nil {
		log.Printf("Failed to read file %s: %v", filePath, err)
		return
	}

	// Convert to WebP
	maxDimension := 0
	if fieldName == "favicon" {
		maxDimension = 400
	}
	webpBytes, newFilename, err := images.ConvertToWebP(bytes.NewReader(fileData), filename, 85, maxDimension)
	if err != nil {
		log.Printf("Image conversion failed for %s: %v", filename, err)
		return
	}

	// If filename didn't change (e.g., was already WebP), nothing to do
	if newFilename == filename {
		return
	}

	// Write the WebP file before deleting the original so that if the upload
	// fails, the original PNG is still accessible (and the AP activity URL won't 404).
	newFilePath := basePath + "/" + newFilename
	if err := fs.Upload(webpBytes, newFilePath); err != nil {
		log.Printf("Failed to write WebP file %s: %v", newFilePath, err)
		return
	}

	// Delete the original only after the WebP is safely stored
	if err := fs.Delete(filePath); err != nil {
		log.Printf("Failed to delete original file %s: %v", filePath, err)
	}

	// Pre-generate WebP thumbnails for common sizes
	thumbSizes := []string{"200x150", "400x300", "800x600", "100x100", "400x0", "800x0"}
	for _, thumbSize := range thumbSizes {
		if err := generateAndSaveWebPThumbnail(fs, basePath, newFilename, webpBytes, thumbSize); err != nil {
			log.Printf("Warning: Failed to generate %s thumbnail for %s: %v", thumbSize, newFilename, err)
			// Continue on error - don't fail the whole upload
		}
	}

	// Update the record with the new filename directly in the database
	// We can't use e.App.Save() here because we're in an AfterSuccess hook
	// So we update the database directly
	e.Record.Set(fieldName, newFilename)

	_, err = e.App.DB().NewQuery(
		"UPDATE " + e.Record.Collection().Name +
			" SET " + fieldName + " = {:filename} " +
			"WHERE id = {:id}",
	).Bind(map[string]any{
		"filename": newFilename,
		"id":       e.Record.Id,
	}).Execute()

	if err != nil {
		log.Printf("Failed to update record filename in database: %v", err)
	} else {
		log.Printf("✓ Converted %s to %s for %s.%s (%.1f%% size reduction)",
			filename, newFilename, e.Record.Collection().Name, fieldName,
			(1.0-float64(len(webpBytes))/float64(len(fileData)))*100)
	}
}

// generateAndSaveWebPThumbnail generates a WebP thumbnail and saves it to the thumbs directory
func generateAndSaveWebPThumbnail(fs *filesystem.System, basePath, filename string, imageData []byte, thumbSize string) error {
	// Generate thumbnail
	thumbBytes, err := images.GenerateThumbnail(imageData, thumbSize, 85)
	if err != nil {
		return err
	}

	// Build thumbnail path (mimics PocketBase's thumb structure)
	thumbDir := basePath + "/thumbs_" + filename
	thumbPath := thumbDir + "/" + thumbSize + "_" + filename

	// Upload thumbnail
	if err := fs.Upload(thumbBytes, thumbPath); err != nil {
		return err
	}

	log.Printf("  ✓ Generated %s WebP thumbnail for %s", thumbSize, filename)
	return nil
}

// serveWebPThumbnail intercepts file download requests and serves pre-generated WebP thumbnails
func serveWebPThumbnail(e *core.FileDownloadRequestEvent) error {
	// Check if a thumbnail was requested
	thumbSize := e.Request.URL.Query().Get("thumb")
	if thumbSize == "" {
		return e.Next() // No thumbnail requested, serve original
	}

	// Check if the file is a WebP file
	if filepath.Ext(e.ServedName) != ".webp" {
		return e.Next() // Not a WebP file, let PocketBase handle it
	}

	// Check if we have a pre-generated WebP thumbnail
	basePath := e.Record.BaseFilesPath()
	webpThumbPath := basePath + "/thumbs_" + e.ServedName + "/" + thumbSize + "_" + e.ServedName

	// Get filesystem
	fs, err := e.App.NewFilesystem()
	if err != nil {
		return e.Next() // Can't access filesystem, fallback to default
	}
	defer fs.Close()

	// Check if the WebP thumbnail exists
	exists, err := fs.Exists(webpThumbPath)
	if err != nil || !exists {
		return e.Next() // WebP thumbnail doesn't exist, let PocketBase generate PNG
	}

	// Serve the pre-generated WebP thumbnail
	e.ServedPath = webpThumbPath
	e.ServedName = thumbSize + "_" + e.ServedName

	return e.Next()
}
