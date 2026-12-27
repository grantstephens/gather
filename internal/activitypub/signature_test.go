package activitypub

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestVerifyHTTPSignature_BindsActorAndBody(t *testing.T) {
	t.Parallel()
	app := newTestApp(t)
	defer app.Cleanup()
	settings := createSettingsWithKeys(t, app)
	priv, err := ParsePrivateKey(settings.GetString("ap_private_key"))
	if err != nil {
		t.Fatal(err)
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner := srv.URL + "/users/sam"
		if r.URL.Path == "/users/liar" {
			owner = "https://victim.example/users/sam"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"publicKey": map[string]any{
			"owner": owner, "publicKeyPem": settings.GetString("ap_public_key"),
		}})
	}))
	defer srv.Close()

	follow := func(actor string) []byte {
		b, err := json.Marshal(map[string]any{"type": "Follow", "actor": actor})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	signed := func(user string, body []byte) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "https://example.com/ap/inbox", strings.NewReader(string(body)))
		if err := signRequest(req, priv, srv.URL+"/users/"+user+"#main-key", body); err != nil {
			t.Fatal(err)
		}
		return req
	}
	own := follow(srv.URL + "/users/sam")

	if err := verifyHTTPSignature(app, testBase, signed("sam", own), own); err != nil {
		t.Fatalf("genuine request: %v", err)
	}

	check := func(name string, req *http.Request, body []byte) {
		if err := verifyHTTPSignature(app, testBase, req, body); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	other := follow("https://victim.example/users/sam")
	check("actor is not the key owner", signed("sam", other), other)
	check("key owner on another origin", signed("liar", other), other)
	check("body swapped after signing", signed("sam", own), other)

	// sign covers exactly the listed headers, as a hand-rolled client could.
	sign := func(body []byte, headers, digest string, date time.Time) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "https://example.com/ap/inbox", strings.NewReader(string(body)))
		req.Header.Set("Digest", digest)
		req.Header.Set("Date", date.UTC().Format(http.TimeFormat))
		var lines []string
		for _, h := range strings.Fields(headers) {
			switch h {
			case "(request-target)":
				lines = append(lines, h+": post /ap/inbox")
			case "host":
				lines = append(lines, h+": "+req.Host)
			default:
				lines = append(lines, h+": "+req.Header.Get(h))
			}
		}
		hashed := sha256.Sum256([]byte(strings.Join(lines, "\n")))
		sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, hashed[:])
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Signature", fmt.Sprintf(`keyId="%s",headers="%s",signature="%s"`,
			srv.URL+"/users/sam#main-key", headers, base64.StdEncoding.EncodeToString(sig)))
		return req
	}
	const all = "(request-target) host date digest"
	sum := sha256.Sum256(own)
	good := "SHA-256=" + base64.StdEncoding.EncodeToString(sum[:])
	now := time.Now()

	if err := verifyHTTPSignature(app, testBase, sign(own, all, good, now), own); err != nil {
		t.Fatalf("hand-signed genuine request: %v", err)
	}
	check("digest header not signed", sign(own, "(request-target) host date", good, now), own)
	check("request target not signed", sign(own, "host date digest", good, now), own)
	check("unrecognised digest", sign(own, all, "md5=AAAA", now), own)
	check("stale date", sign(own, all, good, now.Add(-48*time.Hour)), own)
}
