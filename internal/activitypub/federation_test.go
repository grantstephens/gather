package activitypub

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"

	"github.com/grantstephens/gather/internal/background"
)

// recorder is a remote server that records what is POSTed to it.
type recorder struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	bodies []string
	gets   int
}

func newRecorder(t *testing.T, status int) *recorder {
	t.Helper()
	rec := &recorder{status: status}
	rec.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if r.Method != http.MethodPost {
			rec.gets++
			return
		}
		body, _ := io.ReadAll(r.Body)
		rec.bodies = append(rec.bodies, string(body))
		if rec.status >= 300 && rec.status < 400 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(rec.status)
	}))
	t.Cleanup(rec.Close)
	return rec
}

func queue(t *testing.T, app core.App, id, inbox string) {
	t.Helper()
	err := QueueDelivery(app, Activity{Context: "x", Type: "Announce", ID: id, Actor: testBase + "/ap/actor", Object: "o"}, inbox)
	if err != nil {
		t.Fatal(err)
	}
}

func queueRows(t *testing.T, app core.App) []*core.Record {
	t.Helper()
	rows, err := app.FindRecordsByFilter("ap_delivery_queue", "id != ''", "@rowid", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func queueApp(t *testing.T) *tests.TestApp {
	t.Helper()
	app := newTestApp(t)
	t.Cleanup(app.Cleanup)
	createSettingsWithKeys(t, app)
	return app
}

func TestProcessDeliveryQueue_HoldsLaterActivitiesBehindAFailedOne(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	down := newRecorder(t, 500)
	up := newRecorder(t, 202)
	queue(t, app, "first", down.URL+"/inbox")
	queue(t, app, "second", down.URL+"/inbox")
	queue(t, app, "a", up.URL+"/inbox")
	queue(t, app, "b", up.URL+"/inbox")

	ProcessDeliveryQueue(app)
	ProcessDeliveryQueue(app)

	if len(down.bodies) != 1 || !strings.Contains(down.bodies[0], `"first"`) {
		t.Errorf("failing inbox got %v, want only the first", down.bodies)
	}
	if len(up.bodies) != 2 || !strings.Contains(up.bodies[0], `"a"`) || !strings.Contains(up.bodies[1], `"b"`) {
		t.Errorf("working inbox got %v, want a then b", up.bodies)
	}
	if rows := queueRows(t, app); len(rows) != 2 || rows[0].GetInt("attempts") != 1 || rows[1].GetInt("attempts") != 0 {
		t.Errorf("queue = %d rows, want the failed one and the one behind it", len(rows))
	}
}

func TestProcessDeliveryQueue_GivingUpDropsTheStaleBacklogOnly(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	down := newRecorder(t, 500)
	for _, id := range []string{"head", "stale", "fresh"} {
		queue(t, app, id, down.URL+"/inbox")
	}
	rows := queueRows(t, app)
	rows[0].Set("attempts", maxAttempts-1)
	rows[1].Set("next_retry", time.Now().Add(-retryWindow-time.Hour))
	for _, r := range rows[:2] {
		if err := app.Save(r); err != nil {
			t.Fatal(err)
		}
	}

	ProcessDeliveryQueue(app)

	if left := queueRows(t, app); len(left) != 1 || !strings.Contains(left[0].GetString("activity"), `"fresh"`) {
		t.Errorf("%d rows left, want only the fresh one", len(left))
	}
}

func TestProcessDeliveryQueue_RefusedActivityGivesUpSooner(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]int{400: 0, 404: 0, 401: 1, 429: 1, 500: 1} {
		app := queueApp(t)
		srv := newRecorder(t, status)
		queue(t, app, "a", srv.URL+"/inbox")
		row := queueRows(t, app)[0]
		row.Set("attempts", maxRefusals-1)
		if err := app.Save(row); err != nil {
			t.Fatal(err)
		}

		ProcessDeliveryQueue(app)

		if n := len(queueRows(t, app)); n != want {
			t.Errorf("status %d: %d rows left, want %d", status, n, want)
		}
	}
}

func TestProcessDeliveryQueue_RedirectIsAFailure(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	srv := newRecorder(t, http.StatusFound)
	queue(t, app, "a", srv.URL+"/inbox")

	ProcessDeliveryQueue(app)

	if rows := queueRows(t, app); len(rows) != 1 || rows[0].GetInt("attempts") != 1 {
		t.Errorf("redirected delivery was not kept for retry")
	}
	if srv.gets != 0 {
		t.Errorf("redirect was followed")
	}
}

func TestProcessDeliveryQueue_GoneInboxLosesItsFollowers(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	srv := newRecorder(t, http.StatusGone)
	addRelayFollower(t, app, "https://remote.example/a", srv.URL+"/inbox", "")
	queue(t, app, "a", srv.URL+"/inbox")
	queue(t, app, "b", srv.URL+"/inbox")

	ProcessDeliveryQueue(app)

	if n, _ := app.CountRecords("ap_relay_followers"); n != 0 {
		t.Errorf("followers = %d, want 0", n)
	}
	if n := len(queueRows(t, app)); n != 0 {
		t.Errorf("queued = %d, want 0", n)
	}
}

// Marshalling a stored activity again would turn 56.0 into 56.
func TestProcessDeliveryQueue_SendsTheQueuedBytes(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	srv := newRecorder(t, 202)
	object := json.RawMessage(`{"z":1,"latitude":56.0}`)
	err := QueueDelivery(app, Activity{Context: "x", Type: "Create", ID: "i", Actor: testBase + "/ap/actor", Object: object}, srv.URL+"/inbox")
	if err != nil {
		t.Fatal(err)
	}

	ProcessDeliveryQueue(app)

	if len(srv.bodies) != 1 || !strings.Contains(srv.bodies[0], string(object)) {
		t.Errorf("delivered %v, want the object as queued", srv.bodies)
	}
}

func TestHandleInbox_UndoAfterFollowLeavesNoFollower(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	var actor *httptest.Server
	actor = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond) // the Undo arrives while this is pending
		fmt.Fprintf(w, `{"inbox": "%s/inbox"}`, actor.URL)
	}))
	defer actor.Close()

	follow := fmt.Sprintf(`{"type":"Follow","id":"f","actor":%q,"object":%q}`, actor.URL, testBase+"/ap/actor")
	for _, body := range []string{follow, fmt.Sprintf(`{"type":"Undo","id":"u","actor":%q,"object":%s}`, actor.URL, follow)} {
		if err := HandleInbox(app, testBase, inboxRequest(body)); err != nil {
			t.Fatal(err)
		}
	}
	background.Wait(app)

	if n, _ := app.CountRecords("ap_followers"); n != 0 {
		t.Errorf("followers = %d, want 0", n)
	}
}

func TestHandleInbox_Follow_ChecksTargetAndInboxAndEchoesLittle(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	var inbox atomic.Value
	actor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"inbox": %q}`, inbox.Load())
	}))
	defer actor.Close()
	follow := func(object, extra string) {
		t.Helper()
		body := fmt.Sprintf(`{"type":"Follow","id":"f","actor":%q,"object":%q%s}`, actor.URL, object, extra)
		if err := HandleInbox(app, testBase, inboxRequest(body)); err != nil {
			t.Fatal(err)
		}
		background.Wait(app)
	}

	inbox.Store("http://victim.example/inbox")
	follow(testBase+"/ap/actor", "")
	inbox.Store(actor.URL + "/inbox")
	follow("https://other.example/ap/actor", "")
	if n, _ := app.CountRecords("ap_followers"); n != 0 {
		t.Fatalf("followers = %d, want none for another server's inbox or a Follow of someone else", n)
	}

	follow(testBase+"/ap/actor", `,"summary":"spam"`)
	follow(testBase+"/ap/actor", "")
	rows := queueRows(t, app)
	if len(rows) != 1 {
		t.Fatalf("queued Accepts = %d, want 1", len(rows))
	}
	if a := rows[0].GetString("activity"); strings.Contains(a, "spam") {
		t.Errorf("Accept echoes the sender's extra fields: %s", a)
	}
}

func TestHandleInbox_DeleteOfAGoneActorRemovesIt(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	actor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
	}))
	defer actor.Close()
	addRelayFollower(t, app, actor.URL, actor.URL+"/inbox", "")

	body := fmt.Sprintf(`{"type":"Delete","actor":%q,"object":%q}`, actor.URL, actor.URL)
	if err := HandleInbox(app, testBase, inboxRequest(body)); err != nil {
		t.Fatal(err)
	}
	background.Wait(app)

	if n, _ := app.CountRecords("ap_relay_followers"); n != 0 {
		t.Errorf("followers = %d, want 0", n)
	}
}

func publicPEM(key *rsa.PublicKey) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(key)}))
}

func TestParsePublicKey_Size(t *testing.T) {
	t.Parallel()
	for bits, ok := range map[int]bool{512: false, 1024: true, 8192: true, 8193: false} {
		n := new(big.Int).Lsh(big.NewInt(1), uint(bits-1))
		key := &rsa.PublicKey{N: n.SetBit(n, 0, 1), E: 65537}
		if _, err := parsePublicKey(publicPEM(key)); (err == nil) != ok {
			t.Errorf("%d bits: err = %v", bits, err)
		}
	}
}

func TestVerifyHTTPSignature_HostCacheAndQuery(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var fetches atomic.Int32
	var actor *httptest.Server
	actor = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"publicKey": map[string]string{
			"owner": actor.URL + "/actor", "publicKeyPem": publicPEM(&key.PublicKey),
		}})
	}))
	defer actor.Close()

	body := []byte(fmt.Sprintf(`{"actor":%q}`, actor.URL+"/actor"))
	verify := func(url string, signWith *rsa.PrivateKey) error {
		req := httptest.NewRequest(http.MethodPost, url, strings.NewReader(string(body)))
		if err := signRequest(req, signWith, actor.URL+"/actor#main-key", body); err != nil {
			t.Fatal(err)
		}
		return verifyHTTPSignature(app, testBase, req, body)
	}

	if err := verify("https://other.example/ap/inbox", key); err == nil || !strings.Contains(err.Error(), "another host") {
		t.Errorf("request signed for another host: err = %v", err)
	}

	wrong, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := verify(testBase+"/ap/inbox", wrong); err == nil {
			t.Fatal("bad signature accepted")
		}
	}
	if n := fetches.Load(); n != 2 {
		t.Errorf("fetches = %d: a key that verified nothing was cached", n)
	}
	for range 2 {
		if err := verify(testBase+"/ap/inbox?page=1", key); err != nil {
			t.Fatal(err)
		}
	}
	if n := fetches.Load(); n != 3 {
		t.Errorf("fetches = %d, want the verified key cached", n)
	}
}

func TestKeyCacheIsBounded(t *testing.T) {
	t.Parallel()
	c := &keyLRU{keys: map[string]*cachedKey{}}
	for i := range maxCachedKeys + 10 {
		c.put(fmt.Sprint(i), &cachedKey{fetchedAt: time.Now()})
	}
	if len(c.keys) != maxCachedKeys {
		t.Errorf("cached %d keys, want %d", len(c.keys), maxCachedKeys)
	}
}

func TestAnnounceEvent_PublishedIsTheTimeOfPosting(t *testing.T) {
	t.Parallel()
	app := scheduleFixture(t, 3)
	defer app.Cleanup()
	ev := mkScheduledEvent(t, app, "Gig", time.Now().Add(48*time.Hour), "published")
	later := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)

	if _, err := AnnounceEvent(app, testBase, ev, later); err != nil {
		t.Fatal(err)
	}

	object := queuedActivities(t, app)[0]["object"].(map[string]any)
	if object["published"] != later.Format(time.RFC3339) {
		t.Errorf("published = %v, want %v", object["published"], later.Format(time.RFC3339))
	}
}

func TestAnnounceEvent_LeavesNoStampWhenQueueingFails(t *testing.T) {
	t.Parallel()
	app := scheduleFixture(t, 3)
	defer app.Cleanup()
	app.OnRecordCreate("ap_delivery_queue").BindFunc(func(*core.RecordEvent) error {
		return errors.New("disk full")
	})
	ev := mkScheduledEvent(t, app, "Gig", time.Now().Add(48*time.Hour), "published")

	if ok, err := AnnounceEvent(app, testBase, ev, time.Now()); ok || err == nil {
		t.Fatalf("announce = %v, %v", ok, err)
	}
	if !PostedAt(app, ev.Id).IsZero() {
		t.Error("stamped as posted with nothing queued")
	}
}

func TestPublishEvent_ZeroLeadSkipsPastEvents(t *testing.T) {
	t.Parallel()
	app := scheduleFixture(t, 0)
	defer app.Cleanup()
	ev := mkScheduledEvent(t, app, "Last week", time.Now().Add(-7*24*time.Hour), "published")

	if ok, err := PublishEvent(app, testBase, ev, time.Now(), time.UTC); ok || err != nil {
		t.Errorf("publish = %v, %v; want a past event left alone", ok, err)
	}
}

func TestEnsureKeypair_NewSettingsGetTheDefaultLead(t *testing.T) {
	t.Parallel()
	app := newTestApp(t)
	defer app.Cleanup()
	if err := EnsureKeypair(app); err != nil {
		t.Fatal(err)
	}
	if lead := EventLeadDays(app); lead != 3 {
		t.Errorf("lead = %d, want 3", lead)
	}
}

func TestQueueSubjectEvent_MoveDeletesTheOldCopyAndCreatesTheNew(t *testing.T) {
	t.Parallel()
	app := queueApp(t)
	from := slugPlace(t, app, "Theatre", "Pitlochry", "pft", "approved")
	to := slugPlace(t, app, "Cinema", "Perth", "cinema", "approved")
	addSubjectFollower(t, app, "place:"+from, "https://a.example/u", "https://a.example/inbox", "")
	addSubjectFollower(t, app, "place:"+to, "https://b.example/u", "https://b.example/inbox", "")
	old := eventAt(t, app, from)
	moved := old.Clone()
	moved.Set("place", to)

	if err := QueueSubjectEvent(app, testBase, moved, old, "Update"); err != nil {
		t.Fatal(err)
	}

	want := fmt.Sprint([]string{
		"https://a.example/inbox Delete<-" + testBase + "/ap/actor",
		"https://b.example/inbox Create<-" + testBase + "/ap/actor",
	})
	got := queueSummary(t, app)
	if len(got) == 2 && got[0] > got[1] {
		got[0], got[1] = got[1], got[0]
	}
	if fmt.Sprint(got) != want {
		t.Errorf("queue = %v, want %v", got, want)
	}
}
