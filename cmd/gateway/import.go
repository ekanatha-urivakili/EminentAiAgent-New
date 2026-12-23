package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/docs"
	"github.com/eminentai/eminentai-local/internal/legacy"
	"github.com/eminentai/eminentai-local/internal/store"
)

// runImport reads the chats of the earlier app from standard input. host/import.sh calls it.
func runImport(args []string) error {
	flags := flag.NewFlagSet("import-legacy", flag.ContinueOnError)
	email := flags.String("email", "", "the account that gets the chats")
	apply := flags.Bool("apply", false, "store them; without it, only count")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg := config.Load()
	if cfg.PostgresDSN == "" {
		return errors.New("there is no database")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	openCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	db, err := store.Open(openCtx, cfg.PostgresDSN)
	if err != nil {
		return errors.New("the database cannot be reached: start the app first")
	}
	defer db.Close()
	if err := db.Migrate(openCtx); err != nil {
		return err
	}
	user, err := db.FindUserByEmail(ctx, *email)
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("there is no account with this address: create it in the app first")
	}
	if err != nil {
		return err
	}
	var reader legacy.Documents
	if cfg.DocsSocket != "" {
		reader = docs.NewClient(cfg.DocsSocket)
	}
	report, err := legacy.Import(ctx, db, reader, user, os.Stdin, *apply)
	fmt.Print(report)
	if err != nil {
		return err
	}
	if *apply {
		if err := db.RecordAuditEvent(ctx, store.AuditEvent{UserID: &user, ActorType: "user", Action: "import.legacy", ResourceType: "conversation",
			OutcomeSummary: fmt.Sprintf("%d chats, %d messages", report.Conversations, report.Messages)}); err != nil {
			return err
		}
	}
	return nil
}
