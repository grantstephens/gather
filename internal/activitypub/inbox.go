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

type cachedKey struct {
	key       *rsa.PublicKey
	owner     string // the actor the key speaks for
	fetchedAt time.Time
}

var keyCache sync.Map // map[string]*cachedKey

const (
	keyCacheTTL = 5 * time.Minute
	// maxSignatureAge bounds how long a captured request stays replayable.
	maxSignatureAge = 12 * time.Hour
	maxRemoteDoc    = 1 << 20
)

// signatureVerifier can be replaced in tests to skip HTTP signature checking.
var signatureVerifier = verifyHTTPSignature

type IncomingActivity struct {
	Type   string          `json:"type"`
	ID     string          `json:"id"`
	Actor  string          `json:"actor"`
	Object json.RawMessage `json:"object"`
}

func HandleInbox(app core.App, baseURL string, r *http.Request) error {
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}

	if err := signatureVerifier(app, baseURL, r, data); err != nil {
		return fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}

	var activity IncomingActivity
	if err := json.Unmarshal(data, &activity); err != nil {
		app.Logger().Error("ap-inbox: failed to parse activity", "error", err, "body", string(data[:min(len(data), 512)]))
		return err
	}

	app.Logger().Info("ap-inbox: received activity", "type", activity.Type, "actor", activity.Actor, "id", activity.ID)

	switch activity.Type {
	case "Follow":
		background.Go(app, func() {
			if err := handleFollow(app, baseURL, activity); err != nil {
				app.Logger().Error("ap-inbox: failed to handle Follow", "actor", activity.Actor, "error", err)
			}
		})
	case "Undo":
		background.Go(app, func() {
			if err := handleUndo(app, activity); err != nil {
				app.Logger().Error("ap-inbox: failed to handle Undo", "actor", activity.Actor, "error", err)
			}
		})
	default:
		app.Logger().Info("ap-inbox: ignoring activity type", "type", activity.Type, "actor", activity.Actor)
	}

	return nil
}

// verifyHTTPSignature checks the HTTP Signature header on an incoming inbox request.
func verifyHTTPSignature(app core.App, baseURL string, r *http.Request, body []byte) error {
	sigHeader := r.Header.Get("Signature")
	if sigHeader == "" {
		return fmt.Errorf("missing Signature header")
	}

	params := parseSignatureHeader(sigHeader)
	keyID := params["keyId"]
	if keyID == "" {
		return fmt.Errorf("missing keyId in Signature header")
	}
	headersList := strings.Fields(params["headers"])
	// Anything left out of the signature can be changed by whoever replays it.
	for _, h := range []string{"(request-target)", "host", "date", "digest"} {
		if !slices.Contains(headersList, h) {
			return fmt.Errorf("signature does not cover %s", h)
		}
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
// Results are cached for keyCacheTTL to avoid hammering remote servers on every inbox request.
// Only public addresses are contacted.
func fetchPublicKey(app core.App, baseURL, keyID string) (*cachedKey, error) {
	// Check cache first
	if cached, ok := keyCache.Load(keyID); ok {
		ck := cached.(*cachedKey)
		if time.Since(ck.fetchedAt) < keyCacheTTL {
			return ck, nil
		}
		// Expired — delete and re-fetch
		keyCache.Delete(keyID)
	}

	privKey, err := loadPrivateKey(app)
	if err != nil {
		return nil, fmt.Errorf("load private key: %w", err)
	}

	req, err := http.NewRequest("GET", keyID, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/activity+json")

	if err := signGetRequest(privKey, req, baseURL+"/ap/actor#main-key"); err != nil {
		return nil, fmt.Errorf("sign key fetch: %w", err)
	}

	client := &http.Client{Timeout: 10 * time.Second, Transport: transport}
	resp, err := client.Do(req)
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

	block, _ := pem.Decode([]byte(actor.PublicKey.PublicKeyPem))
	if block == nil {
		return nil, fmt.Errorf("failed to decode PEM block from %s", keyID)
	}
	var rsaKey *rsa.PublicKey
	if block.Type == "RSA PUBLIC KEY" { // PKCS#1, as published by Mobilizon
		rsaKey, err = x509.ParsePKCS1PublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse public key from %s: %w", keyID, err)
		}
	} else {
		pubKey, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse public key from %s: %w", keyID, err)
		}
		var ok bool
		if rsaKey, ok = pubKey.(*rsa.PublicKey); !ok {
			return nil, fmt.Errorf("public key from %s is not RSA", keyID)
		}
	}

	// A server can only vouch for its own actors. Compared against the URL that
	// actually answered, so a redirect cannot borrow the keyId's origin.
	served := *resp.Request.URL
	served.Fragment = ""
	owner := actor.PublicKey.Owner
	if owner == "" {
		owner = served.String()
	}
	if u, err := url.Parse(owner); err != nil || u.Scheme != served.Scheme || !strings.EqualFold(u.Host, served.Host) {
		return nil, fmt.Errorf("key %s claims an owner on another server: %q", keyID, owner)
	}

	ck := &cachedKey{key: rsaKey, owner: owner, fetchedAt: time.Now()}
	keyCache.Store(keyID, ck)
	return ck, nil
}

// followMu serialises the find-or-create of a follower row.
var followMu sync.Mutex

func handleFollow(app core.App, baseURL string, activity IncomingActivity) error {
	actorInfo, err := fetchActor(app, baseURL, activity.Actor)
	if err != nil {
		return fmt.Errorf("fetchActor %s: %w", activity.Actor, err)
	}

	collection, err := app.FindCollectionByNameOrId("ap_followers")
	if err != nil {
		return err
	}

	// Follows are handled in goroutines and remote servers retry them, so the
	// find-or-create must be atomic or the same actor gets two follower rows
	// (and every post is then delivered twice). One process owns the database,
	// so a mutex is enough; it is held only for the DB work, never the fetch.
	followMu.Lock()
	existing, _ := app.FindFirstRecordByFilter("ap_followers", "actor_url = {:url}", map[string]any{"url": activity.Actor})
	if existing != nil {
		followMu.Unlock()
		app.Logger().Info("ap-inbox: already following, re-sending Accept", "actor", activity.Actor)
	} else {
		record := core.NewRecord(collection)
		record.Set("actor_url", activity.Actor)
		record.Set("inbox_url", actorInfo.Inbox)
		record.Set("shared_inbox_url", actorInfo.SharedInbox)

		err := app.Save(record)
		followMu.Unlock()
		if err != nil {
			return fmt.Errorf("save follower: %w", err)
		}
		app.Logger().Info("ap-inbox: saved new follower", "actor", activity.Actor, "inbox", actorInfo.Inbox)
	}

	accept := Activity{
		Context: "https://www.w3.org/ns/activitystreams",
		Type:    "Accept",
		ID:      fmt.Sprintf("%s/ap/activities/accept/%d", baseURL, time.Now().UnixNano()),
		Actor:   baseURL + "/ap/actor",
		To:      []string{activity.Actor},
		Object:  activity,
	}

	if err := QueueDelivery(app, accept, actorInfo.Inbox); err != nil {
		return fmt.Errorf("queue Accept delivery: %w", err)
	}
	app.Logger().Info("ap-inbox: Accept queued", "actor", activity.Actor, "inbox", actorInfo.Inbox)
	return nil
}

func handleUndo(app core.App, activity IncomingActivity) error {
	var undoObject struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(activity.Object, &undoObject); err != nil {
		return err
	}

	if undoObject.Type == "Follow" {
		follower, err := app.FindFirstRecordByFilter("ap_followers", "actor_url = {:url}", map[string]any{"url": activity.Actor})
		if err != nil {
			return nil // already gone
		}
		if err := app.Delete(follower); err != nil {
			return err
		}
		app.Logger().Info("ap-inbox: removed follower", "actor", activity.Actor)
	}

	return nil
}

type ActorInfo struct {
	Inbox       string
	SharedInbox string
}

func fetchActor(app core.App, baseURL, actorURL string) (*ActorInfo, error) {
	privKey, err := loadPrivateKey(app)
	if err != nil {
		return nil, fmt.Errorf("load private key: %w", err)
	}

	req, err := http.NewRequest("GET", actorURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/activity+json")

	if err := signGetRequest(privKey, req, baseURL+"/ap/actor#main-key"); err != nil {
		return nil, fmt.Errorf("sign actor fetch: %w", err)
	}

	client := &http.Client{Timeout: 10 * time.Second, Transport: transport}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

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

	if actor.Inbox == "" {
		return nil, fmt.Errorf("actor has no inbox URL")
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
