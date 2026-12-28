package activitypub

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/background"
)

var ErrUnauthorized = errors.New("unauthorized")

// errGone is returned for an actor its server says has been deleted.
var errGone = errors.New("actor is gone")

type cachedKey struct {
	key       *rsa.PublicKey
	owner     string // the actor the key speaks for
	fetchedAt time.Time
	usedAt    time.Time
}

const (
	keyCacheTTL   = 5 * time.Minute
	maxCachedKeys = 256
	// maxIDLen bounds the ids a stranger sends that are kept or passed on.
	maxIDLen = 2048
	// Larger keys make checking a signature expensive enough to be an attack.
	minKeyBits = 1024
	maxKeyBits = 8192
	// maxSignatureAge bounds how long a captured request stays replayable.
	maxSignatureAge = 12 * time.Hour
	maxRemoteDoc    = 1 << 20
)

// keyCache holds keys that have verified a signature, least recently used out
// first. A key id is the URL of the key, so sites in one process can share it.
var keyCache = &keyLRU{keys: map[string]*cachedKey{}}

type keyLRU struct {
	mu   sync.Mutex
	keys map[string]*cachedKey
}

func (c *keyLRU) get(keyID string) (*cachedKey, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ck, ok := c.keys[keyID]
	if !ok {
		return nil, false
	}
	if time.Since(ck.fetchedAt) >= keyCacheTTL {
		delete(c.keys, keyID)
		return nil, false
	}
	ck.usedAt = time.Now()
	return ck, true
}

func (c *keyLRU) put(keyID string, ck *cachedKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.keys[keyID]; !ok && len(c.keys) >= maxCachedKeys {
		var oldest string
		var at time.Time
		for id, k := range c.keys {
			if oldest == "" || k.usedAt.Before(at) {
				oldest, at = id, k.usedAt
			}
		}
		delete(c.keys, oldest)
	}
	ck.usedAt = time.Now()
	// keyID is a slice of the Signature header, which can be large
	c.keys[strings.Clone(keyID)] = ck
}

// signatureVerifier can be replaced in tests to skip HTTP signature checking.
var signatureVerifier = verifyHTTPSignature

type IncomingActivity struct {
	Type   string          `json:"type"`
	ID     string          `json:"id"`
	Actor  string          `json:"actor"`
	Object json.RawMessage `json:"object"`
}

// localInbox is one of our actors' inboxes, and where its followers are kept.
type localInbox struct {
	actorID  string
	table    string
	subject  string // place or town key, for ap_subject_followers
	acceptID string // prefix of the Accept activities' ids
}

func HandleInbox(app core.App, baseURL string, r *http.Request) error {
	return receive(app, baseURL, r, localInbox{
		actorID:  baseURL + "/ap/actor",
		table:    "ap_followers",
		acceptID: baseURL + "/ap/activities/accept",
	})
}

// receive handles an activity POSTed to one of our inboxes.
func receive(app core.App, baseURL string, r *http.Request, in localInbox) error {
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	var a IncomingActivity
	parseErr := json.Unmarshal(data, &a)

	// A deleted account's key can't be fetched any more, so its Delete can't be
	// verified. Its own server saying it is gone is proof enough.
	if parseErr == nil && a.Type == "Delete" && a.Actor != "" && objectID(a.Object) == a.Actor {
		forgetIfGone(app, baseURL, a.Actor)
		return nil
	}

	if err := signatureVerifier(app, baseURL, r, data); err != nil {
		return fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	if parseErr != nil {
		app.Logger().Error("ap-inbox: failed to parse activity", "error", parseErr, "body", string(data[:min(len(data), 512)]))
		return parseErr
	}

	app.Logger().Info("ap-inbox: received activity", "type", a.Type, "actor", a.Actor, "inbox", in.actorID)

	switch a.Type {
	case "Follow":
		// The signature doesn't say who the request was meant for; the object does.
		if objectID(a.Object) != in.actorID || len(a.ID) > maxIDLen || len(a.Actor) > maxIDLen {
			app.Logger().Info("ap-inbox: ignoring Follow of something else", "actor", a.Actor, "inbox", in.actorID)
			return nil
		}
		inOrder(app, a.Actor, func() {
			if err := handleFollow(app, baseURL, in, a); err != nil {
				app.Logger().Error("ap-inbox: failed to handle Follow", "actor", a.Actor, "error", err)
			}
		})
	case "Undo":
		var follow struct {
			Type   string          `json:"type"`
			Object json.RawMessage `json:"object"`
		}
		if err := json.Unmarshal(a.Object, &follow); err != nil || follow.Type != "Follow" || objectID(follow.Object) != in.actorID {
			return nil
		}
		inOrder(app, a.Actor, func() {
			if err := handleUndo(app, in, a.Actor); err != nil {
				app.Logger().Error("ap-inbox: failed to handle Undo", "actor", a.Actor, "error", err)
			}
		})
	default:
		app.Logger().Info("ap-inbox: ignoring activity type", "type", a.Type, "actor", a.Actor)
	}
	return nil
}

// objectID reads an activity's object, given as an id or as an embedded object.
func objectID(raw json.RawMessage) string {
	var id string
	if json.Unmarshal(raw, &id) == nil {
		return id
	}
	var obj struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &obj)
	return obj.ID
}

type actorQueue struct {
	mu   sync.Mutex
	last map[string]chan struct{}
}

// inOrder runs f in the background, after everything queued before it for the
// same remote actor. A Follow waits on a remote fetch, and the Undo that comes
// after it must not overtake it.
func inOrder(app core.App, actor string, f func()) {
	q := app.Store().GetOrSet("gather.ap.inbox", func() any {
		return &actorQueue{last: map[string]chan struct{}{}}
	}).(*actorQueue)

	done := make(chan struct{})
	q.mu.Lock()
	prev := q.last[actor]
	q.last[actor] = done
	q.mu.Unlock()

	background.Go(app, func() {
		defer func() {
			close(done)
			q.mu.Lock()
			if q.last[actor] == done {
				delete(q.last, actor)
			}
			q.mu.Unlock()
		}()
		if prev != nil {
			<-prev
		}
		f()
	})
}

var followerTables = []string{"ap_followers", "ap_relay_followers", "ap_subject_followers"}

// removeFollowers deletes the followers of any of our actors that match filter.
func removeFollowers(app core.App, filter, value string) error {
	for _, table := range followerTables {
		records, err := app.FindRecordsByFilter(table, filter, "", 0, 0, map[string]any{"v": value})
		if err != nil {
			return err
		}
		for _, r := range records {
			if err := app.Delete(r); err != nil {
				return err
			}
			app.Logger().Info("ap-inbox: removed follower", "actor", r.GetString("actor_url"), "table", table)
		}
	}
	return nil
}

// forgetIfGone removes a follower whose server answers 410 for it.
func forgetIfGone(app core.App, baseURL, actor string) {
	// only fetch for actors we know, not for any URL a stranger sends
	known := slices.ContainsFunc(followerTables, func(table string) bool {
		_, err := app.FindFirstRecordByFilter(table, "actor_url = {:v}", map[string]any{"v": actor})
		return err == nil
	})
	if !known {
		return
	}
	inOrder(app, actor, func() {
		if _, err := fetchActor(app, baseURL, actor); !errors.Is(err, errGone) {
			return
		}
		if err := removeFollowers(app, "actor_url = {:v}", actor); err != nil {
			app.Logger().Error("ap-inbox: failed to remove deleted actor", "actor", actor, "error", err)
		}
	})
}

// verifyHTTPSignature checks the HTTP Signature header on an incoming inbox request.
func verifyHTTPSignature(app core.App, baseURL string, r *http.Request, body []byte) error {
	sigHeader := r.Header.Get("Signature")
	if sigHeader == "" {
		return fmt.Errorf("missing Signature header")
	}

	params := parseSignatureHeader(sigHeader)
	keyID := params["keyId"]
	if keyID == "" || len(keyID) > maxIDLen {
		return fmt.Errorf("missing or oversized keyId in Signature header")
	}
	headersList := strings.Fields(params["headers"])
	// Anything left out of the signature can be changed by whoever replays it.
	for _, h := range []string{"(request-target)", "host", "date", "digest"} {
		if !slices.Contains(headersList, h) {
			return fmt.Errorf("signature does not cover %s", h)
		}
	}
	// Otherwise a server can replay here what one of its users signed for it.
	if !isOurHost(r.Host, baseURL) {
		return fmt.Errorf("request is for another host: %q", r.Host)
	}
	sent, err := http.ParseTime(r.Header.Get("Date"))
	if err != nil || time.Since(sent).Abs() > maxSignatureAge {
		return fmt.Errorf("date %q is missing or too far from now", r.Header.Get("Date"))
	}
	if err := checkDigest(r.Header.Get("Digest"), body); err != nil {
		return err
	}
	sigBytes, err := base64.StdEncoding.DecodeString(params["signature"])
	if err != nil {
		return fmt.Errorf("decode signature: %w", err)
	}

	// Reconstruct the signed string
	parts := make([]string, 0, len(headersList))
	for _, h := range headersList {
		switch h {
		case "(request-target)":
			parts = append(parts, fmt.Sprintf("(request-target): post %s", r.URL.RequestURI()))
		case "host":
			// net/http moves Host out of r.Header into r.Host
			parts = append(parts, fmt.Sprintf("host: %s", r.Host))
		default:
			parts = append(parts, fmt.Sprintf("%s: %s", h, r.Header.Get(h)))
		}
	}
	signedString := strings.Join(parts, "\n")

	remote, err := fetchPublicKey(app, baseURL, keyID)
	if err != nil {
		return fmt.Errorf("fetch public key for %s: %w", keyID, err)
	}

	hashed := sha256.Sum256([]byte(signedString))
	if err := rsa.VerifyPKCS1v15(remote.key, crypto.SHA256, hashed[:], sigBytes); err != nil {
		return fmt.Errorf("signature verification failed: %w", err)
	}
	keyCache.put(keyID, remote)

	// A valid signature only proves who sent it, not who the activity says did it.
	var activity struct {
		Actor string `json:"actor"`
	}
	if err := json.Unmarshal(body, &activity); err != nil {
		return fmt.Errorf("parse activity: %w", err)
	}
	if activity.Actor != remote.owner {
		return fmt.Errorf("key %s does not belong to actor %q", keyID, activity.Actor)
	}

	return nil
}

// isOurHost reports whether a request's Host names the host of baseURL.
func isOurHost(host, baseURL string) bool {
	base, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	defaultPort := ":443"
	if base.Scheme == "http" {
		defaultPort = ":80"
	}
	return strings.EqualFold(strings.TrimSuffix(host, defaultPort), strings.TrimSuffix(base.Host, defaultPort))
}

// checkDigest requires a SHA-256 Digest header matching the body.
func checkDigest(header string, body []byte) error {
	sum := sha256.Sum256(body)
	want := base64.StdEncoding.EncodeToString(sum[:])
	for _, d := range strings.Split(header, ",") {
		alg, value, _ := strings.Cut(strings.TrimSpace(d), "=")
		if strings.EqualFold(alg, "SHA-256") && value == want {
			return nil
		}
	}
	return errors.New("digest missing or mismatched")
}

// parseSignatureHeader parses `key="value",key="value"` into a map.
func parseSignatureHeader(header string) map[string]string {
	params := make(map[string]string)
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		idx := strings.IndexByte(part, '=')
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(part[:idx])
		val := strings.TrimSpace(part[idx+1:])
		val = strings.Trim(val, `"`)
		params[key] = val
	}
	return params
}

// fetchPublicKey retrieves an RSA public key and its owner from a remote actor's keyId URL.
// It answers from keyCache, which only holds keys that have verified a signature,
// to avoid hammering remote servers on every inbox request.
// Only public addresses are contacted.
func fetchPublicKey(app core.App, baseURL, keyID string) (*cachedKey, error) {
	if ck, ok := keyCache.get(keyID); ok {
		return ck, nil
	}

	resp, err := signedGet(app, baseURL, keyID)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("key fetch returned %d", resp.StatusCode)
	}

	var actor struct {
		PublicKey struct {
			Owner        string `json:"owner"`
			PublicKeyPem string `json:"publicKeyPem"`
		} `json:"publicKey"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRemoteDoc)).Decode(&actor); err != nil {
		return nil, fmt.Errorf("decode key JSON: %w", err)
	}

	rsaKey, err := parsePublicKey(actor.PublicKey.PublicKeyPem)
	if err != nil {
		return nil, fmt.Errorf("public key from %s: %w", keyID, err)
	}

	// A server can only vouch for its own actors. Compared against the URL that
	// actually answered, so a redirect cannot borrow the keyId's origin.
	served := *resp.Request.URL
	served.Fragment = ""
	owner := actor.PublicKey.Owner
	if owner == "" {
		owner = served.String()
	}
	if len(owner) > maxIDLen || !sameOrigin(owner, &served) {
		return nil, fmt.Errorf("key %s claims an owner on another server", keyID)
	}

	return &cachedKey{key: rsaKey, owner: owner, fetchedAt: time.Now()}, nil
}

func parsePublicKey(pemData string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemData))
	if block == nil {
		return nil, errors.New("failed to decode PEM block")
	}
	var key *rsa.PublicKey
	if block.Type == "RSA PUBLIC KEY" { // PKCS#1, as published by Mobilizon
		var err error
		if key, err = x509.ParsePKCS1PublicKey(block.Bytes); err != nil {
			return nil, err
		}
	} else {
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		var ok bool
		if key, ok = parsed.(*rsa.PublicKey); !ok {
			return nil, errors.New("not an RSA key")
		}
	}
	if bits := key.N.BitLen(); bits < minKeyBits || bits > maxKeyBits {
		return nil, fmt.Errorf("RSA key of %d bits, want %d to %d", bits, minKeyBits, maxKeyBits)
	}
	return key, nil
}

func sameOrigin(rawURL string, origin *url.URL) bool {
	u, err := url.Parse(rawURL)
	return err == nil && u.Scheme == origin.Scheme && strings.EqualFold(u.Host, origin.Host)
}

// handleFollow stores the follower and queues an Accept. Call it through
// inOrder: remote servers retry Follows, and two running at once would make two
// follower rows and so deliver every post twice.
func handleFollow(app core.App, baseURL string, in localInbox, a IncomingActivity) error {
	info, err := fetchActor(app, baseURL, a.Actor)
	if err != nil {
		return fmt.Errorf("fetchActor %s: %w", a.Actor, err)
	}

	filter, params := in.follower(a.Actor)
	if existing, _ := app.FindFirstRecordByFilter(in.table, filter, params); existing == nil {
		col, err := app.FindCollectionByNameOrId(in.table)
		if err != nil {
			return err
		}
		record := core.NewRecord(col)
		if in.subject != "" {
			record.Set("subject", in.subject)
		}
		record.Set("actor_url", a.Actor)
		record.Set("inbox_url", info.Inbox)
		record.Set("shared_inbox_url", info.SharedInbox)
		if err := app.Save(record); err != nil {
			return fmt.Errorf("save follower: %w", err)
		}
		app.Logger().Info("ap-inbox: saved new follower", "actor", a.Actor, "inbox", info.Inbox)
	}

	accept := Activity{
		Context: "https://www.w3.org/ns/activitystreams",
		Type:    "Accept",
		ID:      fmt.Sprintf("%s/%d", in.acceptID, time.Now().UnixNano()),
		Actor:   in.actorID,
		To:      []string{a.Actor},
		// rebuilt, so that we never sign and send on whatever else was in it
		Object: map[string]string{"id": a.ID, "type": "Follow", "actor": a.Actor, "object": in.actorID},
	}
	return queueAccept(app, accept, info.Inbox)
}

// queueAccept queues an Accept in place of any still waiting for the same
// follower, so that repeating a Follow can't pile them up.
func queueAccept(app core.App, accept Activity, inboxURL string) error {
	queued, err := app.FindRecordsByFilter("ap_delivery_queue", "inbox_url = {:i}", "", 0, 0, map[string]any{"i": inboxURL})
	if err != nil {
		return err
	}
	for _, r := range queued {
		var old struct {
			Type  string   `json:"type"`
			Actor string   `json:"actor"`
			To    []string `json:"to"`
		}
		if json.Unmarshal([]byte(r.GetString("activity")), &old) != nil {
			continue
		}
		if old.Type == "Accept" && old.Actor == accept.Actor && slices.Equal(old.To, accept.To) {
			if err := app.Delete(r); err != nil {
				return err
			}
		}
	}
	if err := QueueDelivery(app, accept, inboxURL); err != nil {
		return fmt.Errorf("queue Accept delivery: %w", err)
	}
	return nil
}

// follower is the filter matching actor's follow of this inbox.
func (in localInbox) follower(actor string) (string, map[string]any) {
	if in.subject == "" {
		return "actor_url = {:u}", map[string]any{"u": actor}
	}
	return "subject = {:s} && actor_url = {:u}", map[string]any{"s": in.subject, "u": actor}
}

func handleUndo(app core.App, in localInbox, actor string) error {
	filter, params := in.follower(actor)
	follower, err := app.FindFirstRecordByFilter(in.table, filter, params)
	if err != nil {
		return nil // already gone
	}
	if err := app.Delete(follower); err != nil {
		return err
	}
	app.Logger().Info("ap-inbox: removed follower", "actor", actor, "table", in.table)
	return nil
}

type ActorInfo struct {
	Inbox       string
	SharedInbox string
}

// signedGet fetches a remote document, signed as the instance actor.
func signedGet(app core.App, baseURL, target string) (*http.Response, error) {
	privKey, err := loadPrivateKey(app)
	if err != nil {
		return nil, fmt.Errorf("load private key: %w", err)
	}

	req, err := http.NewRequest("GET", target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/activity+json")

	if err := signGetRequest(privKey, req, baseURL+"/ap/actor#main-key"); err != nil {
		return nil, fmt.Errorf("sign fetch: %w", err)
	}

	client := &http.Client{Timeout: 10 * time.Second, Transport: transport}
	return client.Do(req)
}

func fetchActor(app core.App, baseURL, actorURL string) (*ActorInfo, error) {
	self, err := url.Parse(actorURL)
	if err != nil {
		return nil, err
	}
	resp, err := signedGet(app, baseURL, actorURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusGone {
		return nil, errGone
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("actor fetch returned %d", resp.StatusCode)
	}

	var actor struct {
		Inbox     string `json:"inbox"`
		Endpoints struct {
			SharedInbox string `json:"sharedInbox"`
		} `json:"endpoints"`
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRemoteDoc)).Decode(&actor); err != nil {
		return nil, fmt.Errorf("decode actor JSON: %w", err)
	}

	// An actor elsewhere could otherwise point our deliveries at a victim.
	if !sameOrigin(actor.Inbox, self) {
		return nil, fmt.Errorf("actor's inbox is missing or on another server")
	}
	if !sameOrigin(actor.Endpoints.SharedInbox, self) {
		actor.Endpoints.SharedInbox = ""
	}

	return &ActorInfo{
		Inbox:       actor.Inbox,
		SharedInbox: actor.Endpoints.SharedInbox,
	}, nil
}

func loadPrivateKey(app core.App) (*rsa.PrivateKey, error) {
	settings, err := app.FindFirstRecordByFilter("settings", "id != ''")
	if err != nil {
		return nil, err
	}
	pem := settings.GetString("ap_private_key")
	if pem == "" {
		return nil, fmt.Errorf("no private key configured")
	}
	return ParsePrivateKey(pem)
}
