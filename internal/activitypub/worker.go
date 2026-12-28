package activitypub

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	dbx "github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/routine"

	"github.com/grantstephens/gather/internal/background"
)

const (
	// maxAttempts and maxRetryDelay add up to about three days of retries.
	maxAttempts   = 12
	maxRetryDelay = 12 * time.Hour
	// maxRefusals is the limit for an activity the inbox refuses outright, which
	// is unlikely to change its mind and would hold up everything behind it.
	maxRefusals = 5
	retryWindow = 72 * time.Hour

	deliveryWorkers = 8
	// maxPerInbox bounds one run's work for a single inbox.
	maxPerInbox = 50
)

// ProcessDeliveryQueue delivers what is due in ap_delivery_queue. An inbox gets
// its activities in the order they were queued: while one is waiting to be
// retried, those behind it wait too. Hosts are served in parallel, one request
// at a time each. Only one run per app happens at once.
func ProcessDeliveryQueue(app core.App) {
	running := app.Store().GetOrSet("gather.ap.delivery", func() any { return &sync.Mutex{} }).(*sync.Mutex)
	if !running.TryLock() {
		return
	}
	defer running.Unlock()

	privateKey, err := loadPrivateKey(app)
	if err != nil {
		app.Logger().Error("ap-delivery: failed to load private key", "error", err)
		return
	}

	// the oldest delivery for each inbox, if it is due
	var heads []*core.Record
	err = app.RecordQuery("ap_delivery_queue").
		AndWhere(dbx.NewExp(
			`rowid IN (SELECT rowid FROM (
				SELECT rowid, next_retry, ROW_NUMBER() OVER (PARTITION BY inbox_url ORDER BY rowid) AS n
				FROM ap_delivery_queue WHERE attempts < {:max}
			) WHERE n = 1 AND next_retry <= {:now})`,
			dbx.Params{"max": maxAttempts, "now": stampTime(time.Now())},
		)).
		OrderBy("next_retry").
		All(&heads)
	if err != nil {
		app.Logger().Error("ap-delivery: queue query error", "error", err)
		return
	}

	byHost := map[string][]*core.Record{}
	for _, r := range heads {
		host := r.GetString("inbox_url")
		if u, err := url.Parse(host); err == nil {
			host = u.Host
		}
		byHost[host] = append(byHost[host], r)
	}

	ctx := background.Context(app)
	slots := make(chan struct{}, deliveryWorkers)
	var wg sync.WaitGroup
	for _, records := range byHost {
		slots <- struct{}{}
		routine.FireAndForget(func() {
			defer func() { <-slots }()
			for _, r := range records {
				if !deliverInbox(ctx, app, privateKey, r) {
					return
				}
			}
		}, &wg)
	}
	wg.Wait()
}

// deliverInbox sends an inbox its due deliveries, starting at r, until one
// fails. It returns false when the host couldn't be reached at all, so the rest
// of its inboxes are left for the next run.
func deliverInbox(ctx context.Context, app core.App, privateKey *rsa.PrivateKey, r *core.Record) bool {
	inboxURL := r.GetString("inbox_url")
	for range maxPerInbox {
		if ctx.Err() != nil {
			return false
		}
		if err := deliver(ctx, app, privateKey, r); err != nil {
			if ctx.Err() != nil {
				return false // closing: not the inbox's fault
			}
			var status *statusError
			if errors.As(err, &status) {
				if status.code == http.StatusGone {
					dropInbox(app, inboxURL)
				} else {
					retryLater(app, r, err)
				}
				return true
			}
			retryLater(app, r, err)
			return false
		}
		app.Logger().Info("ap-delivery: delivered", "inbox", inboxURL)
		if err := app.Delete(r); err != nil {
			app.Logger().Error("ap-delivery: delete error", "inbox", inboxURL, "error", err)
			return true
		}

		next, err := app.FindRecordsByFilter(
			"ap_delivery_queue",
			"inbox_url = {:i} && attempts < {:max}",
			"@rowid", 1, 0,
			dbx.Params{"i": inboxURL, "max": maxAttempts},
		)
		if err != nil || len(next) == 0 || next[0].GetDateTime("next_retry").Time().After(time.Now()) {
			return true
		}
		r = next[0]
	}
	return true
}

// deliver sends one queued activity, exactly as it was stored.
func deliver(ctx context.Context, app core.App, privateKey *rsa.PrivateKey, r *core.Record) error {
	body := []byte(r.GetString("activity"))
	var activity struct {
		Actor string `json:"actor"`
	}
	if err := json.Unmarshal(body, &activity); err != nil {
		app.Logger().Error("ap-delivery: unreadable activity dropped", "id", r.Id, "error", err)
		return nil // deleted by the caller
	}
	if k, ok := subjectPrivateKey(app, activity.Actor); ok {
		privateKey = k
	}
	return post(ctx, privateKey, activity.Actor+"#main-key", body, r.GetString("inbox_url"))
}

// retryLater backs a failed delivery off, or gives up on it.
func retryLater(app core.App, r *core.Record, cause error) {
	inboxURL := r.GetString("inbox_url")
	attempts := r.GetInt("attempts") + 1
	app.Logger().Error("ap-delivery: failed", "inbox", inboxURL, "attempts", attempts, "error", cause.Error())

	limit := maxAttempts
	if refused(cause) {
		limit = maxRefusals
	}
	if attempts >= limit {
		app.Logger().Info("ap-delivery: giving up", "inbox", inboxURL)
		if err := app.Delete(r); err != nil {
			app.Logger().Error("ap-delivery: delete error", "inbox", inboxURL, "error", err)
		}
		// What waited behind it as long is stale too, and would take another
		// three days each. Untried, its next_retry is still when it was queued.
		if _, err := app.DB().Delete("ap_delivery_queue", dbx.And(
			dbx.HashExp{"inbox_url": inboxURL, "attempts": 0},
			dbx.NewExp("next_retry < {:cutoff}", dbx.Params{"cutoff": stampTime(time.Now().Add(-retryWindow))}),
		)).Execute(); err != nil {
			app.Logger().Error("ap-delivery: failed to clear the queue", "inbox", inboxURL, "error", err)
		}
		return
	}
	r.Set("attempts", attempts)
	r.Set("last_error", cause.Error())
	r.Set("next_retry", time.Now().Add(min(5*time.Minute<<attempts, maxRetryDelay)).UTC())
	if err := app.Save(r); err != nil {
		app.Logger().Error("ap-delivery: save error", "inbox", inboxURL, "error", err)
	}
}

// refused reports whether the inbox rejected the activity itself. 401 and 403
// can be a passing failure to fetch our key, and 408 and 429 ask us to wait.
func refused(err error) bool {
	var status *statusError
	if !errors.As(err, &status) || status.code < 400 || status.code >= 500 {
		return false
	}
	switch status.code {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return true
}

// dropInbox forgets an inbox that says it is gone: its followers and what was
// queued for it.
func dropInbox(app core.App, inboxURL string) {
	if err := removeFollowers(app, "inbox_url = {:v} || shared_inbox_url = {:v}", inboxURL); err != nil {
		app.Logger().Error("ap-delivery: failed to remove gone followers", "inbox", inboxURL, "error", err)
	}
	if _, err := app.DB().Delete("ap_delivery_queue", dbx.HashExp{"inbox_url": inboxURL}).Execute(); err != nil {
		app.Logger().Error("ap-delivery: failed to clear the queue", "inbox", inboxURL, "error", err)
	}
}
