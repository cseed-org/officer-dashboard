package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"officerdashboard/internal/api"
	"os"
	"time"
)

func calendarGuestCheckCmd(args []string, getenv func(string) string, out io.Writer, log *slog.Logger) error {
	if !api.DevBuild {
		return errors.New("calendar-guest-check requires a binary built with -tags dev")
	}
	s, err := loadSettings(flag.NewFlagSet("calendar-guest-check", flag.ContinueOnError), args, getenv)
	if err != nil {
		return err
	}
	if _, err = os.Stat(s.DBPath); err != nil {
		return err
	}
	db, err := openDB(s.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	srv, err := buildServer(s, db, log)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	return srv.CheckCalendarGuest(ctx, out)
}
