package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/logging"
)

func runCreateAdmin() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	slog.SetDefault(logging.New(cfg))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, sqlDB, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		failAdmin(err)
		return 1
	}
	defer pool.Close()
	defer func() { _ = sqlDB.Close() }()
	if err := db.Migrate(ctx, sqlDB, logging.WhatsmeowLogger("")); err != nil {
		failAdmin(err)
		return 1
	}
	if err := auth.CreateAdmin(ctx, pool, cfg); err != nil {
		failAdmin(err)
		return 1
	}
	fmt.Println("Administrator created")
	return 0
}

func failAdmin(err error) {
	slog.Error(auth.AdminFailure(), "err", err)
	fmt.Fprintln(os.Stderr, auth.AdminFailure())
}
