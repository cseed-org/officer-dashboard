package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"officerdashboard/internal/api"
	"officerdashboard/internal/backupcadence"
	"officerdashboard/internal/drivebackup"
	"officerdashboard/internal/driveexport"
	"officerdashboard/internal/store"
)

// ShutdownBudget is the most serve spends stopping, whatever the reason: draining HTTP requests, then
// waiting for the jobs and the deliveries under way. The service manager must allow more, with room
// for db.Close: deploy/dashboard.service TimeoutStopSec and
// deploy/compose.cloudflare.yml stop_grace_period (checked by TestStopTimeoutsExceedShutdownBudget).
const ShutdownBudget = 15 * time.Second

// process is the running server. A signal, a listener error and a failed start all end in stop.
type process struct {
	http *http.Server
	// deliveries waits at most this long for the work the API server started itself, and reports
	// whether it finished (api.Server.WaitBackgroundFor).
	deliveries func(time.Duration) bool
	// alerts ends the alert retries and waits the same way (notify.Alerter.Stop).
	alerts  func(time.Duration) bool
	closeDB func()
	log     *slog.Logger
	jobs    []job
}

type job struct {
	name string
	done chan struct{}
}

// start runs a job that returns soon after its context ends; stop waits for it.
func (p *process) start(name string, run func()) {
	j := job{name, make(chan struct{})}
	p.jobs = append(p.jobs, j)
	go func() {
		defer close(j.done)
		run()
	}()
}

// run starts the jobs and serves until ctx ends or listen fails, then stops. The jobs' context ends
// first in both cases.
func (p *process) run(ctx context.Context, startJobs func(context.Context), listen func() error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	startJobs(ctx)
	failed := make(chan error, 1)
	go func() { failed <- listen() }()
	select {
	case err := <-failed:
		p.log.Error("not listening; shutting down", "error", err)
		cancel()
		if stopErr := p.stop(); stopErr != nil {
			p.log.Warn("requests still running at shutdown", "error", stopErr)
		}
		return err
	case <-ctx.Done():
		p.log.Info("shutting down")
		return p.stop()
	}
}

// stop finishes what is under way, then closes the database if everything ended. One deadline covers the whole wait, so
// it fits inside the service manager's timeout. The order matters: a request can still queue a
// delivery, and so can a job, and each of them can raise an alert. It returns the error of draining HTTP.
func (p *process) stop() error {
	deadline := time.Now().Add(ShutdownBudget)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	err := p.http.Shutdown(ctx) // also closes the live streams (RegisterOnShutdown)
	finished := !errors.Is(err, context.DeadlineExceeded)
	for _, j := range p.jobs {
		select {
		case <-j.done:
			continue
		default:
		}
		select {
		case <-j.done:
		case <-ctx.Done():
			finished = false
			p.log.Warn("job still running at shutdown", "job", j.name)
		}
	}
	if !finished {
		// No time is left, and what still runs may queue more: a WaitGroup must not be waited on then.
		p.log.Warn("not waiting for background work or deliveries; the next start resumes what was saved")
	} else if !p.deliveries(time.Until(deadline)) {
		finished = false
		p.log.Warn("background work or deliveries still running at shutdown; the next start resumes what was saved")
	}
	if !p.alerts(time.Until(deadline)) {
		finished = false
	}
	if !finished {
		// Closing waits for reads and writes that still run, so leave it: the process exits next, and
		// nothing after this uses the database. That is safe, as after a crash: every committed write is
		// in SQLite's log, which the next start recovers, and an unfinished one is rolled back.
		p.log.Warn("database left open at shutdown; the next start recovers its log")
		return err
	}
	p.closeDB()
	return err
}

// startJobs starts everything serve runs beside the HTTP server, until ctx ends. stop waits for the
// jobs of p, and for srv.Start… through WaitBackgroundFor.
func startJobs(ctx context.Context, p *process, s settings, db *store.DB, srv *api.Server) {
	// Resolve the server's current Drive each pass so Settings connections and
	// root changes take effect without restarting. Disconnected passes do no work.
	exporter := &driveexport.Service{DB: db, Drive: exportDriveResolver(srv.Drive), Alerts: srv.Alerts(), Log: p.log}
	p.start("Drive export", func() { exporter.Hourly(ctx) })
	p.start("session cleanup", func() { sessionJanitor(ctx, db, p.log) })
	// Deliver calendar jobs a previous run left in the outbox, and retry failed
	// ones hourly.
	srv.StartOrgCalendar(ctx)
	srv.ResumeCalendar()
	p.start("calendar retry", func() { calendarRetry(ctx, srv) })
	p.start("Cloudflare sync", func() { srv.CloudflareDaily(ctx) })
	srv.StartMemberUpkeep(ctx)
	p.start("meeting draft cleanup", func() { srv.MeetingDraftsHourly(ctx) })
	srv.StartInviteGroups(ctx)
	srv.StartAccessSync(ctx)
	srv.StartBotWatch(ctx)
	// Upload the sidecar's encrypted snapshots to Drive according to its outbox schedule.
	// The service resolves the current Drive each pass and idles while the outbox is
	// empty or Drive is not connected.
	uploader := &drivebackup.Service{
		Drive:  func(ctx context.Context) (drivebackup.Store, error) { return srv.Drive(ctx) },
		Outbox: drivebackup.OutboxDir(s.DBPath),
		Schedule: func(ctx context.Context) (backupcadence.Drive, error) {
			s, err := db.Read().BackupSettings(ctx)
			return s.DriveSchedule, err
		},
		Alert: func(ctx context.Context, key, msg string) { srv.Alerts().Alert(ctx, key, msg) },
		Log:   p.log,
	}
	p.start("Drive backup upload", func() { uploader.Hourly(ctx) })
	p.start("Drive storage check", func() { srv.DriveQuotaDaily(ctx) })
	srv.StartLuma(ctx)
}
