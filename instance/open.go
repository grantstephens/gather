package instance

import (
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/grantstephens/gather/internal/background"
)

// Instance is a running site that the caller serves itself.
type Instance struct {
	App     core.App
	Handler http.Handler
}

const encryptionKeyVar = "PB_ENCRYPTION_KEY"

// EncryptionEnv is the environment variable to give PocketBase as the key that
// encrypts its settings: PB_ENCRYPTION_KEY if it has a length AES takes (16, 24
// or 32 characters), otherwise none. An unusable key is warned about rather than
// stopping a site that has run unencrypted so far.
func EncryptionEnv() string {
	switch n := len(os.Getenv(encryptionKeyVar)); n {
	case 16, 24, 32:
		return encryptionKeyVar
	case 0:
		log.Printf("[WARN] %s is not set: PocketBase settings, including the SMTP password, are stored unencrypted. Set this in production.", encryptionKeyVar)
	default:
		log.Printf("[WARN] %s must be 32 characters (openssl rand -hex 16), not %d: PocketBase settings are stored UNENCRYPTED.", encryptionKeyVar, n)
	}
	return ""
}

// Open loads the site stored in dataDir, creating and migrating it if needed.
// It does what apis.Serve does without listening, and without the /_/ dashboard.
func Open(dataDir string, cfg Config) (*Instance, error) {
	if cfg.Location == nil {
		return nil, fmt.Errorf("open site %s: Config.Location is required", dataDir)
	}
	app := core.NewBaseApp(core.BaseAppConfig{
		DataDir:       dataDir,
		EncryptionEnv: EncryptionEnv(),
		IsDev:         cfg.LogStdout,
	})
	Register(app, cfg)
	i := &Instance{App: app}
	if err := i.start(); err != nil {
		_ = i.Close()
		return nil, fmt.Errorf("open site %s: %w", dataDir, err)
	}
	return i, nil
}

func (i *Instance) start() error {
	if err := i.App.Bootstrap(); err != nil {
		return err
	}
	if err := i.App.RunAllMigrations(); err != nil {
		return err
	}
	router, err := apis.NewRouter(i.App)
	if err != nil {
		return err
	}
	router.Bind(apis.CORS(apis.CORSConfig{
		AllowOrigins: []string{"*"},
		AllowMethods: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodPost, http.MethodDelete},
	}))

	// OnServe registers Gather's routes and starts cron.
	event := &core.ServeEvent{App: i.App, Router: router, Server: &http.Server{}}
	return i.App.OnServe().Trigger(event, func(e *core.ServeEvent) error {
		handler, err := e.Router.BuildMux()
		i.Handler = handler
		return err
	})
}

// Close stops cron, waits for background work and closes the site's databases.
// Stop sending the site requests first.
func (i *Instance) Close() error {
	event := &core.TerminateEvent{App: i.App}
	return i.App.OnTerminate().Trigger(event, func(e *core.TerminateEvent) error {
		background.Wait(e.App)
		return e.App.ClearBootstrap()
	})
}
