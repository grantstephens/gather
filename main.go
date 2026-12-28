package main

import (
	"log"
	"os"
	"time"

	"github.com/pocketbase/pocketbase"

	"github.com/grantstephens/gather/instance"
	"github.com/grantstephens/gather/internal/recurrence"
	_ "github.com/grantstephens/gather/migrations"
)

func main() {
	if err := recurrence.CheckTimezone(os.Getenv("TZ")); err != nil {
		log.Fatalf("[FATAL] %v", err)
	}

	app := pocketbase.NewWithConfig(pocketbase.Config{
		// LOG_STDOUT=1 enables dev-mode pretty printing of all logs to stdout
		DefaultDev:           os.Getenv("LOG_STDOUT") != "",
		DefaultEncryptionEnv: instance.EncryptionEnv(),
	})

	frontend, err := frontendFS()
	if err != nil {
		log.Fatal(err)
	}

	instance.Register(app, instance.Config{
		BaseURL:            os.Getenv("BASE_URL"),
		Location:           time.Local,
		TrustedProxyHeader: os.Getenv("TRUSTED_PROXY_HEADER"),
		Frontend:           frontend,
		Dev:                os.Getenv("DEV") != "",
	})

	if err := app.Start(); err != nil {
		log.Fatal(err)
	}
}
