package middleware_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/apis"

	"github.com/grantstephens/gather/internal/middleware"
	"github.com/grantstephens/gather/internal/testutil"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Cleanup()
	os.Exit(code)
}

// Browsers accept compression, which must not hold back or close the realtime stream.
func TestRealtimeStreamsToAClientAcceptingCompression(t *testing.T) {
	app, err := testutil.NewApp()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()
	router, err := apis.NewRouter(app)
	if err != nil {
		t.Fatal(err)
	}
	router.BindFunc(middleware.Compress)
	mux, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/realtime", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if enc := res.Header.Get("Content-Encoding"); enc != "" {
		t.Fatalf("event stream is %s encoded", enc)
	}
	lines := bufio.NewReader(res.Body)
	for _, want := range []string{"id:", "event:PB_CONNECT", "data:", ""} {
		line, err := lines.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, want) {
			t.Fatalf("read %q (%v), want %q", line, err, want)
		}
	}
	// still open: nothing more arrives, rather than the stream ending
	closed := make(chan error, 1)
	go func() {
		_, err := lines.ReadByte()
		closed <- err
	}()
	select {
	case err := <-closed:
		t.Errorf("the stream ended: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
}
