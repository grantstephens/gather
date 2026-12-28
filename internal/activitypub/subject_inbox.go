package activitypub

import (
	"crypto/rsa"
	"net/http"
	"regexp"

	"github.com/pocketbase/pocketbase/core"
)

var subjectActorPath = regexp.MustCompile(`/ap/actor/(place|town)/([^/#?]+)$`)

// subjectPrivateKey returns the signing key when actorID is a subject actor.
func subjectPrivateKey(app core.App, actorID string) (*rsa.PrivateKey, bool) {
	m := subjectActorPath.FindStringSubmatch(actorID)
	if m == nil {
		return nil, false
	}
	s, err := FindSubject(app, m[1], m[2])
	if err != nil {
		return nil, false
	}
	priv, _, err := subjectKeys(app, s)
	if err != nil {
		return nil, false
	}
	key, err := ParsePrivateKey(priv)
	if err != nil {
		return nil, false
	}
	return key, true
}

// HandleSubjectInbox takes the Follows and Undos of a place or town actor.
func HandleSubjectInbox(app core.App, baseURL, kind, ref string, r *http.Request) error {
	s, err := FindSubject(app, kind, ref)
	if err != nil {
		return err
	}
	id := subjectActorID(baseURL, s.Kind, s.Ref)
	return receive(app, baseURL, r, localInbox{
		actorID:  id,
		table:    "ap_subject_followers",
		subject:  s.Key(),
		acceptID: id + "/accept",
	})
}
