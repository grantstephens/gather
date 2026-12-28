package activitypub

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/background"
	"github.com/grantstephens/gather/internal/safehttp"
)

// transport carries every request to a URL that came from outside. Tests swap
// it to reach httptest servers.
var transport = safehttp.Transport

const deliveryTimeout = 10 * time.Second

// statusError is an inbox answering with anything but success.
type statusError struct {
	code int
	body string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("delivery failed with status %d: %s", e.code, e.body)
}

// DeliverActivity loads the private key from app settings and delivers the activity.
func DeliverActivity(app core.App, activity Activity, inboxURL string) error {
	privateKey, err := loadPrivateKey(app)
	if err != nil {
		return err
	}
	body, err := json.Marshal(activity)
	if err != nil {
		return err
	}
	return post(background.Context(app), privateKey, activity.Actor+"#main-key", body, inboxURL)
}

// post signs body and POSTs it to an inbox. Redirects aren't followed: the
// signature is for this URL, and Go would turn most of them into a bodiless GET
// whose 200 looks like a delivery.
func post(ctx context.Context, privateKey *rsa.PrivateKey, keyID string, body []byte, inboxURL string) error {
	req, err := http.NewRequestWithContext(ctx, "POST", inboxURL, bytes.NewReader(body))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/activity+json")
	req.Header.Set("Accept", "application/activity+json")

	if err := signRequest(req, privateKey, keyID, body); err != nil {
		return err
	}

	client := &http.Client{
		Timeout:       deliveryTimeout,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		reply, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return &statusError{code: resp.StatusCode, body: strings.TrimSpace(string(reply))}
	}

	return nil
}

func signRequest(req *http.Request, privateKey *rsa.PrivateKey, keyID string, body []byte) error {
	date := time.Now().UTC().Format(http.TimeFormat)
	req.Header.Set("Date", date)

	h := sha256.Sum256(body)
	digest := "SHA-256=" + base64.StdEncoding.EncodeToString(h[:])
	req.Header.Set("Digest", digest)

	signedString := fmt.Sprintf(
		"(request-target): post %s\nhost: %s\ndate: %s\ndigest: %s",
		req.URL.RequestURI(),
		req.URL.Host,
		date,
		digest,
	)

	hashed := sha256.Sum256([]byte(signedString))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, hashed[:])
	if err != nil {
		return err
	}

	sigHeader := fmt.Sprintf(
		`keyId="%s",algorithm="rsa-sha256",headers="(request-target) host date digest",signature="%s"`,
		keyID,
		base64.StdEncoding.EncodeToString(signature),
	)
	req.Header.Set("Signature", sigHeader)

	return nil
}

// signGetRequest signs a GET request with the provided private key — used for authorized fetch.
func signGetRequest(privateKey *rsa.PrivateKey, req *http.Request, keyID string) error {
	date := time.Now().UTC().Format(http.TimeFormat)
	req.Header.Set("Date", date)

	signedString := fmt.Sprintf(
		"(request-target): get %s\nhost: %s\ndate: %s",
		req.URL.RequestURI(),
		req.URL.Host,
		date,
	)

	hashed := sha256.Sum256([]byte(signedString))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, hashed[:])
	if err != nil {
		return err
	}

	req.Header.Set("Signature", fmt.Sprintf(
		`keyId="%s",algorithm="rsa-sha256",headers="(request-target) host date",signature="%s"`,
		keyID,
		base64.StdEncoding.EncodeToString(signature),
	))
	return nil
}

// QueueDelivery enqueues a single delivery to the given inbox.
func QueueDelivery(app core.App, activity Activity, inboxURL string) error {
	return queueDeliveryAt(app, activity, inboxURL, time.Now())
}

// queueDeliveryAt enqueues a delivery that is not attempted before the given time.
func queueDeliveryAt(app core.App, activity Activity, inboxURL string, at time.Time) error {
	collection, err := app.FindCollectionByNameOrId("ap_delivery_queue")
	if err != nil {
		return err
	}

	record := core.NewRecord(collection)
	activityJSON, _ := json.Marshal(activity)
	record.Set("activity", string(activityJSON))
	record.Set("inbox_url", inboxURL)
	record.Set("attempts", 0)
	record.Set("next_retry", at)
	return app.Save(record)
}

// QueueDeliveryToFollowers enqueues delivery to all follower inboxes (deduplicated by shared inbox).
func QueueDeliveryToFollowers(app core.App, activity Activity) error {
	followers, err := app.FindRecordsByFilter("ap_followers", "id != ''", "", 0, 0)
	if err != nil {
		return err
	}

	inboxes := make(map[string]bool)
	for _, follower := range followers {
		inbox := follower.GetString("shared_inbox_url")
		if inbox == "" {
			inbox = follower.GetString("inbox_url")
		}
		inboxes[inbox] = true
	}

	for inbox := range inboxes {
		if err := QueueDelivery(app, activity, inbox); err != nil {
			return err
		}
	}

	return nil
}
