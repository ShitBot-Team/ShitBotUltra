package task

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
)

type recordedEvent struct {
	topic   string
	payload any
}

type eventRecorder struct {
	mu     sync.Mutex
	events []recordedEvent
	ch     chan recordedEvent
}

func newEventRecorder() *eventRecorder {
	return &eventRecorder{ch: make(chan recordedEvent, 256)}
}

func (r *eventRecorder) emit(topic string, payload any) {
	ev := recordedEvent{topic: topic, payload: payload}
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
	select {
	case r.ch <- ev:
	default:
	}
}

func (r *eventRecorder) waitRunStatus(t *testing.T, runID, wantStatus string) Run {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		r.mu.Lock()
		for _, ev := range r.events {
			if ev.topic == "tasks.changed" {
				if run, ok := ev.payload.(Run); ok && run.ID == runID && run.Status == wantStatus {
					r.mu.Unlock()
					return run
				}
			}
		}
		r.mu.Unlock()

		select {
		case <-r.ch:
		case <-deadline.C:
			t.Fatalf("timed out waiting for run %s to reach status %q", runID, wantStatus)
		}
	}
}

func (r *eventRecorder) countTopic(topic string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, ev := range r.events {
		if ev.topic == topic {
			count++
		}
	}
	return count
}

type faultyDB struct {
	*sqlite.Store
	mu          sync.Mutex
	failNextTx  error
	failExecSub string
	failExecErr error
}

func (f *faultyDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	f.mu.Lock()
	sub, err := f.failExecSub, f.failExecErr
	if sub != "" && err != nil && strings.Contains(query, sub) {
		f.failExecSub, f.failExecErr = "", nil
		f.mu.Unlock()
		return nil, err
	}
	f.mu.Unlock()
	return f.Store.ExecContext(ctx, query, args...)
}

func (f *faultyDB) Transaction(ctx context.Context, fn func(storage.Querier) error) error {
	f.mu.Lock()
	err := f.failNextTx
	f.failNextTx = nil
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.Store.Transaction(ctx, fn)
}

func openTestDB(t *testing.T) *sqlite.Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	db, err := sqlite.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open(%q) failed: %v", dbPath, err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("db.Close() failed: %v", err)
		}
	})
	return db
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestService(t *testing.T, db storage.Database, cfg config.Config, exec Execute) (*Service, *eventRecorder) {
	t.Helper()
	if exec == nil {
		exec = func(context.Context, config.Task, string) error { return nil }
	}
	rec := newEventRecorder()
	svc, err := New(context.Background(), db, cfg, exec, rec.emit, testLogger())
	if err != nil {
		t.Fatalf("task.New failed: %v", err)
	}
	t.Cleanup(svc.Close)
	return svc, rec
}

func makeManualID(at time.Time) string {
	return fmt.Sprintf("%013d-%s", at.UTC().UnixMilli(), securefs.ID())
}

func baseTaskConfig(tasks ...config.Task) config.Config {
	cfg := config.Defaults()
	cfg.Tasks = tasks
	return cfg
}

func intervalTask(id string, every int, enabled bool) config.Task {
	return config.Task{
		ID:       id,
		Name:     "Task " + id,
		Enabled:  enabled,
		Schedule: config.TaskSchedule{Kind: "interval", EverySeconds: every},
		Action:   config.TaskAction{Kind: "command.execute", NodeID: "survival", Text: "say hello"},
	}
}

func dailyTask(id, at, tz string, enabled bool) config.Task {
	return config.Task{
		ID:       id,
		Name:     "Daily " + id,
		Enabled:  enabled,
		Schedule: config.TaskSchedule{Kind: "daily", At: at, Timezone: tz},
		Action:   config.TaskAction{Kind: "bot.message", RouteID: "main-group", Text: "good morning"},
	}
}

func TestScheduleValidationTimezoneAlignmentAndDST(t *testing.T) {
	t.Parallel()

	t.Run("validation_rejects_invalid_specs", func(t *testing.T) {
		t.Parallel()
		bad := []config.TaskSchedule{
			{Kind: "cron"},
			{Kind: "interval", EverySeconds: 59},
			{Kind: "interval", EverySeconds: 604801},
			{Kind: "interval", EverySeconds: 60, At: "12:00"},
			{Kind: "interval", EverySeconds: 60, Timezone: "UTC"},
			{Kind: "daily", At: "08:00"},
			{Kind: "daily", At: "08:00", Timezone: "Local"},
			{Kind: "daily", At: "08:00", Timezone: "Mars/Olympus"},
			{Kind: "daily", At: "8:00", Timezone: "UTC"},
			{Kind: "daily", At: "25:00", Timezone: "UTC"},
			{Kind: "daily", At: "08:00", Timezone: "UTC", EverySeconds: 60},
		}
		for _, spec := range bad {
			if _, err := newSchedule(spec); err == nil {
				t.Fatalf("newSchedule(%+v) succeeded, want error", spec)
			}
		}
	})

	t.Run("interval_unix_epoch_alignment", func(t *testing.T) {
		t.Parallel()
		plan, err := newSchedule(config.TaskSchedule{Kind: "interval", EverySeconds: 300})
		if err != nil {
			t.Fatalf("newSchedule failed: %v", err)
		}
		cases := []struct {
			after time.Time
			want  time.Time
		}{
			{
				after: time.Unix(0, 0).UTC(),
				want:  time.Unix(300, 0).UTC(),
			},
			{
				after: time.Unix(299, 999_000_000).UTC(),
				want:  time.Unix(300, 0).UTC(),
			},
			{
				after: time.Unix(300, 0).UTC(),
				want:  time.Unix(600, 0).UTC(),
			},
			{
				after: time.Date(2026, 6, 1, 12, 3, 17, 500_000_000, time.UTC),
				want:  time.Date(2026, 6, 1, 12, 5, 0, 0, time.UTC),
			},
		}
		for _, tc := range cases {
			got := plan.next(tc.after)
			if !got.Equal(tc.want) {
				t.Fatalf("next(%s) = %s, want %s", tc.after, got, tc.want)
			}
			if got.Unix()%300 != 0 {
				t.Fatalf("next(%s) = %s is not aligned to Unix epoch multiple of 300s", tc.after, got)
			}
			wantSlot := "interval:" + tc.want.UTC().Format(time.RFC3339)
			if slot := plan.slot(got); slot != wantSlot {
				t.Fatalf("slot(%s) = %q, want %q", got, slot, wantSlot)
			}
		}
	})

	t.Run("daily_explicit_iana_timezone_and_half_hour_offset", func(t *testing.T) {
		t.Parallel()
		shanghai, err := newSchedule(config.TaskSchedule{Kind: "daily", At: "08:30", Timezone: "Asia/Shanghai"})
		if err != nil {
			t.Fatalf("newSchedule Asia/Shanghai failed: %v", err)
		}
		// 08:29:59 CST (+08:00) == 00:29:59 UTC -> 00:30:00 UTC same day
		got := shanghai.next(time.Date(2026, 6, 1, 0, 29, 59, 0, time.UTC))
		want := time.Date(2026, 6, 1, 0, 30, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("Asia/Shanghai before target = %s, want %s", got, want)
		}
		// Exactly at 08:30:00 CST -> strictly next day 08:30 CST
		gotNextDay := shanghai.next(want)
		wantNextDay := time.Date(2026, 6, 2, 0, 30, 0, 0, time.UTC)
		if !gotNextDay.Equal(wantNextDay) {
			t.Fatalf("Asia/Shanghai at target = %s, want %s", gotNextDay, wantNextDay)
		}
		if slot := shanghai.slot(want); slot != "daily:2026-06-01" {
			t.Fatalf("slot = %q, want daily:2026-06-01", slot)
		}

		// Asia/Kolkata is UTC+05:30; 06:15 IST == 00:45 UTC.
		kolkata, err := newSchedule(config.TaskSchedule{Kind: "daily", At: "06:15", Timezone: "Asia/Kolkata"})
		if err != nil {
			t.Fatalf("newSchedule Asia/Kolkata failed: %v", err)
		}
		gotIST := kolkata.next(time.Date(2026, 6, 1, 0, 44, 0, 0, time.UTC))
		wantIST := time.Date(2026, 6, 1, 0, 45, 0, 0, time.UTC)
		if !gotIST.Equal(wantIST) {
			t.Fatalf("Asia/Kolkata = %s, want %s", gotIST, wantIST)
		}
	})

	t.Run("daily_dst_spring_forward_skips_missing_local_time", func(t *testing.T) {
		t.Parallel()
		plan, err := newSchedule(config.TaskSchedule{Kind: "daily", At: "02:30", Timezone: "America/New_York"})
		if err != nil {
			t.Fatalf("newSchedule failed: %v", err)
		}
		// 2026-03-08: America/New_York jumps 01:59 EST (-05:00) -> 03:00 EDT (-04:00).
		// 01:00 EST == 06:00 UTC. Local 02:30 does not exist on 2026-03-08.
		after := time.Date(2026, 3, 8, 6, 0, 0, 0, time.UTC)
		got := plan.next(after)
		// Next occurrence is 2026-03-09 02:30 EDT (-04:00) == 06:30 UTC.
		want := time.Date(2026, 3, 9, 6, 30, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("spring-forward next = %s, want %s", got, want)
		}
	})

	t.Run("daily_dst_fall_back_uses_local_date_slot", func(t *testing.T) {
		t.Parallel()
		plan, err := newSchedule(config.TaskSchedule{Kind: "daily", At: "01:30", Timezone: "America/New_York"})
		if err != nil {
			t.Fatalf("newSchedule failed: %v", err)
		}
		// 2026-11-01: 01:30 occurs at 05:30 UTC (EDT -04:00) and again at 06:30 UTC (EST -05:00).
		first := plan.next(time.Date(2026, 11, 1, 4, 30, 0, 0, time.UTC))
		wantFirst := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
		if !first.Equal(wantFirst) {
			t.Fatalf("fall-back first = %s, want %s", first, wantFirst)
		}
		second := plan.next(first)
		wantSecond := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC)
		if !second.Equal(wantSecond) {
			t.Fatalf("fall-back second = %s, want %s", second, wantSecond)
		}
		if plan.slot(first) != "daily:2026-11-01" || plan.slot(second) != "daily:2026-11-01" {
			t.Fatalf("unexpected slots: first=%q second=%q", plan.slot(first), plan.slot(second))
		}
	})
}

func TestDailyFallBackRepeatedDSTDeduplicatedByPersistedCursor(t *testing.T) {
	db := openTestDB(t)
	task := dailyTask("dst-daily", "01:30", "America/New_York", true)
	svc, _ := newTestService(t, db, baseTaskConfig(task), nil)

	plan := svc.byID[task.ID].schedule
	firstDue := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)  // 01:30 EDT
	secondDue := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC) // 01:30 EST

	run1 := svc.newRun(svc.byID[task.ID], securefs.ID(), "scheduled", firstDue, firstDue)
	inserted, err := svc.repo.insert(context.Background(), run1, plan.slot(firstDue), firstDue)
	if err != nil || !inserted {
		t.Fatalf("first DST insert = (%v, %v), want (true, nil)", inserted, err)
	}

	// Second repeated 01:30 EST has greater due timestamp, but identical local-date slot.
	run2 := svc.newRun(svc.byID[task.ID], securefs.ID(), "scheduled", secondDue, secondDue)
	inserted, err = svc.repo.insert(context.Background(), run2, plan.slot(secondDue), secondDue)
	if err != nil || inserted {
		t.Fatalf("repeated DST insert = (%v, %v), want (false, nil)", inserted, err)
	}
}

func TestMissedSchedulesNonReplay(t *testing.T) {
	t.Run("tick_misses_deadline_exceeded_without_replay", func(t *testing.T) {
		db := openTestDB(t)
		var execCalls atomic.Int64
		svc, rec := newTestService(t, db, baseTaskConfig(intervalTask("t1", 60, true)), func(context.Context, config.Task, string) error {
			execCalls.Add(1)
			return nil
		})
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		// Simulate missed schedule > maxDelay (30s) while keeping item.next deterministic.
		svc.mu.Lock()
		item := svc.byID["t1"]
		missedDue := time.Now().UTC().Add(-2 * time.Minute)
		item.next = missedDue
		svc.mu.Unlock()

		svc.tick()

		runs, err := svc.List(context.Background(), "t1", 10, 0)
		if err != nil {
			t.Fatalf("List failed: %v", err)
		}
		if len(runs) != 1 {
			t.Fatalf("expected exactly 1 recorded skipped run (no replay of intermediate intervals), got %d", len(runs))
		}
		if runs[0].Status != "skipped" || runs[0].ErrorCode != "DEADLINE_EXCEEDED" || runs[0].FinishedAt == nil {
			t.Fatalf("unexpected skipped run: %+v", runs[0])
		}
		if got := execCalls.Load(); got != 0 {
			t.Fatalf("expected execute not to be called for missed schedule, got %d calls", got)
		}
		if got := rec.countTopic("tasks.changed"); got != 1 {
			t.Fatalf("expected 1 tasks.changed event, got %d", got)
		}

		svc.mu.Lock()
		nextAfter := item.next
		svc.mu.Unlock()
		if !nextAfter.After(time.Now().UTC().Add(-time.Second)) {
			t.Fatalf("item.next was not advanced past now: %s", nextAfter)
		}
	})

	t.Run("tick_skips_when_task_already_running_without_replay", func(t *testing.T) {
		db := openTestDB(t)
		started := make(chan struct{})
		release := make(chan struct{})
		var execCalls int
		var mu sync.Mutex
		svc, rec := newTestService(t, db, baseTaskConfig(intervalTask("t-busy", 60, true)), func(ctx context.Context, _ config.Task, _ string) error {
			mu.Lock()
			execCalls++
			mu.Unlock()
			close(started)
			<-release
			return nil
		})
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		snap := svc.Snapshot()
		manualRun, err := svc.Manual(context.Background(), "t-busy", makeManualID(time.Now()), snap.Revision)
		if err != nil {
			t.Fatalf("Manual failed: %v", err)
		}
		<-started

		svc.mu.Lock()
		item := svc.byID["t-busy"]
		item.next = time.Now().UTC().Add(-2 * time.Second)
		svc.mu.Unlock()

		svc.tick()

		runs, err := svc.List(context.Background(), "t-busy", 10, 0)
		if err != nil {
			t.Fatalf("List failed: %v", err)
		}
		foundBusySkip := false
		for _, r := range runs {
			if r.Trigger == "scheduled" && r.Status == "skipped" && r.ErrorCode == "BUSY" {
				foundBusySkip = true
			}
		}
		if !foundBusySkip {
			t.Fatalf("expected scheduled run skipped with BUSY, got %+v", runs)
		}

		close(release)
		rec.waitRunStatus(t, manualRun.ID, "succeeded")

		mu.Lock()
		calls := execCalls
		mu.Unlock()
		if calls != 1 {
			t.Fatalf("expected execute called once, got %d", calls)
		}
	})

	t.Run("worker_skips_run_exceeding_queue_deadline", func(t *testing.T) {
		db := openTestDB(t)
		var execCalls atomic.Int64
		svc, rec := newTestService(t, db, baseTaskConfig(intervalTask("t-late", 60, true)), func(context.Context, config.Task, string) error {
			execCalls.Add(1)
			return nil
		})
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		staleDue := time.Now().UTC().Add(-45 * time.Second)
		run := svc.newRun(svc.byID["t-late"], securefs.ID(), "scheduled", staleDue, time.Now().UTC())
		inserted, err := svc.repo.insert(context.Background(), run, svc.byID["t-late"].schedule.slot(staleDue), staleDue)
		if err != nil || !inserted {
			t.Fatalf("insert failed: inserted=%v err=%v", inserted, err)
		}
		svc.mu.Lock()
		svc.byID["t-late"].running = true
		svc.mu.Unlock()
		svc.work(run)

		got := rec.waitRunStatus(t, run.ID, "skipped")
		if got.ErrorCode != "DEADLINE_EXCEEDED" || got.FinishedAt == nil {
			t.Fatalf("unexpected worker skipped run: %+v", got)
		}
		if got := execCalls.Load(); got != 0 {
			t.Fatalf("expected execute not called, got %d", got)
		}
		persisted, err := svc.Get(context.Background(), run.ID)
		if err != nil || persisted.Status != "skipped" || persisted.ErrorCode != "DEADLINE_EXCEEDED" {
			t.Fatalf("persisted run mismatch: %+v, err=%v", persisted, err)
		}
	})
}

func TestPersistedCursorSurvivesPruningAndRestart(t *testing.T) {
	t.Run("scheduled_cursor_blocks_replay_after_run_log_pruning_and_restart", func(t *testing.T) {
		db := openTestDB(t)
		task := intervalTask("sched-cursor", 60, true)
		svc1, _ := newTestService(t, db, baseTaskConfig(task), nil)

		due := time.Unix(1_700_000_040, 0).UTC()
		slot := svc1.byID[task.ID].schedule.slot(due)
		run := svc1.newRun(svc1.byID[task.ID], securefs.ID(), "scheduled", due, due)
		inserted, err := svc1.repo.insert(context.Background(), run, slot, due)
		if err != nil || !inserted {
			t.Fatalf("initial insert = (%v, %v), want (true, nil)", inserted, err)
		}

		// Simulate log retention pruning deleting task_runs while preserving task_cursors.
		if _, err := db.ExecContext(context.Background(), "DELETE FROM task_runs"); err != nil {
			t.Fatalf("delete task_runs failed: %v", err)
		}
		svc1.Close()

		// Open a new Service on the same SQLite DB.
		svc2, _ := newTestService(t, db, baseTaskConfig(task), nil)
		for _, candidateDue := range []time.Time{due, due.Add(-60 * time.Second)} {
			dup := svc2.newRun(svc2.byID[task.ID], securefs.ID(), "scheduled", candidateDue, candidateDue)
			ok, err := svc2.repo.insert(context.Background(), dup, svc2.byID[task.ID].schedule.slot(candidateDue), candidateDue)
			if err != nil || ok {
				t.Fatalf("insert(%s) after pruning/restart = (%v, %v), want (false, nil)", candidateDue, ok, err)
			}
		}
	})

	t.Run("manual_cooldown_and_cursor_anti_resurrection_across_restart", func(t *testing.T) {
		db := openTestDB(t)
		task := intervalTask("manual-cursor", 60, true)
		cfg := baseTaskConfig(task)

		svc1, rec1 := newTestService(t, db, cfg, nil)
		if err := svc1.Start(); err != nil {
			t.Fatalf("svc1 Start failed: %v", err)
		}
		rev := svc1.Snapshot().Revision
		now := time.Now().UTC()
		reqNewest := makeManualID(now)
		run1, err := svc1.Manual(context.Background(), task.ID, reqNewest, rev)
		if err != nil {
			t.Fatalf("Manual failed: %v", err)
		}
		rec1.waitRunStatus(t, run1.ID, "succeeded")
		svc1.Close()

		// New Service on same DB immediately within 10s must enforce persisted cooldown.
		svc2, _ := newTestService(t, db, cfg, nil)
		if err := svc2.Start(); err != nil {
			t.Fatalf("svc2 Start failed: %v", err)
		}
		if _, err := svc2.Manual(context.Background(), task.ID, makeManualID(now.Add(2*time.Second)), rev); !fault.Is(err, "RATE_LIMITED") {
			t.Fatalf("expected persisted RATE_LIMITED across restart, got %v", err)
		}

		// Delete task_runs row (simulating pruning) and verify older or identical requestID cannot resurrect.
		if _, err := db.ExecContext(context.Background(), "DELETE FROM task_runs"); err != nil {
			t.Fatalf("delete task_runs failed: %v", err)
		}
		svc2.mu.Lock()
		svc2.byID[task.ID].lastManual = time.Time{} // clear in-memory rate limit to isolate DB cursor
		svc2.mu.Unlock()
		if _, err := db.ExecContext(context.Background(), "UPDATE task_cursors SET last_manual_at=0"); err != nil {
			t.Fatalf("reset last_manual_at failed: %v", err)
		}

		olderReq := makeManualID(now.Add(-30 * time.Second))
		if _, err := svc2.Manual(context.Background(), task.ID, olderReq, rev); !fault.Is(err, "REVISION_CONFLICT") {
			t.Fatalf("expected REVISION_CONFLICT for older timestamp after pruning, got %v", err)
		}
		if _, err := svc2.Manual(context.Background(), task.ID, reqNewest, rev); !fault.Is(err, "REVISION_CONFLICT") {
			t.Fatalf("expected REVISION_CONFLICT for pruned request_id, got %v", err)
		}
	})

	t.Run("startup_recovery_marks_queued_canceled_and_running_unknown", func(t *testing.T) {
		db := openTestDB(t)
		cfg := baseTaskConfig(intervalTask("rec-task", 60, true))
		nowMs := time.Now().UTC().UnixMilli()

		_, err := db.ExecContext(context.Background(), `INSERT INTO task_runs(id,task_id,task_name,revision,action_kind,target_id,trigger,request_key,scheduled_at,created_at,started_at,finished_at,status,error_code,message)
			VALUES('q-run','rec-task','Task rec-task','rev1','command.execute','survival','manual','k1',?,?,NULL,NULL,'queued','',''),
			      ('r-run','rec-task','Task rec-task','rev1','command.execute','survival','manual','k2',?,?,?,NULL,'running','','')`,
			nowMs, nowMs, nowMs, nowMs, nowMs)
		if err != nil {
			t.Fatalf("seed task_runs failed: %v", err)
		}

		svc, _ := newTestService(t, db, cfg, nil)
		if err := svc.Start(); err != nil {
			t.Fatalf("Start recovery failed: %v", err)
		}

		qRun, err := svc.Get(context.Background(), "q-run")
		if err != nil {
			t.Fatalf("Get q-run failed: %v", err)
		}
		if qRun.Status != "canceled" || qRun.ErrorCode != "CANCELED" || qRun.FinishedAt == nil {
			t.Fatalf("recovered q-run = %+v, want canceled/CANCELED with finished_at", qRun)
		}

		rRun, err := svc.Get(context.Background(), "r-run")
		if err != nil {
			t.Fatalf("Get r-run failed: %v", err)
		}
		if rRun.Status != "unknown" || rRun.ErrorCode != "RESULT_UNKNOWN" || rRun.FinishedAt == nil {
			t.Fatalf("recovered r-run = %+v, want unknown/RESULT_UNKNOWN with finished_at", rRun)
		}
	})
}

func TestManualIdempotencyRevisionConflictsAndGuards(t *testing.T) {
	t.Run("idempotency_and_cross_task_conflict", func(t *testing.T) {
		db := openTestDB(t)
		started := make(chan struct{})
		release := make(chan struct{})
		var execCount int
		var mu sync.Mutex

		cfg := baseTaskConfig(
			intervalTask("t1", 60, true),
			dailyTask("t2", "09:00", "UTC", true),
		)
		svc, rec := newTestService(t, db, cfg, func(_ context.Context, task config.Task, _ string) error {
			mu.Lock()
			execCount++
			mu.Unlock()
			close(started)
			<-release
			return nil
		})
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		rev := svc.Snapshot().Revision
		reqID := makeManualID(time.Now())

		first, err := svc.Manual(context.Background(), "t1", reqID, rev)
		if err != nil {
			t.Fatalf("first Manual failed: %v", err)
		}
		if first.Trigger != "manual" || first.TargetID != "survival" || first.Revision != rev {
			t.Fatalf("unexpected first run metadata: %+v", first)
		}
		<-started

		// Replaying same request_id while in-flight returns existing run without re-executing or BUSY.
		inFlightReplay, err := svc.Manual(context.Background(), "t1", reqID, "any-stale-rev")
		if err != nil || inFlightReplay.ID != first.ID {
			t.Fatalf("in-flight idempotent Manual = (%+v, %v), want ID %s", inFlightReplay, err, first.ID)
		}

		// Same request_id on a different task returns REVISION_CONFLICT.
		if _, err := svc.Manual(context.Background(), "t2", reqID, rev); !fault.Is(err, "REVISION_CONFLICT") {
			t.Fatalf("expected REVISION_CONFLICT for request_id reused on t2, got %v", err)
		}

		// Different request_id while t1 is running returns BUSY.
		if _, err := svc.Manual(context.Background(), "t1", makeManualID(time.Now().Add(time.Second)), rev); !fault.Is(err, "BUSY") {
			t.Fatalf("expected BUSY while task is running, got %v", err)
		}

		close(release)
		rec.waitRunStatus(t, first.ID, "succeeded")

		// Replaying same request_id after completion & Close() still returns the recorded Run.
		svc.Close()
		afterClose, err := svc.Manual(context.Background(), "t1", reqID, "stale-rev")
		if err != nil || afterClose.ID != first.ID || afterClose.Status != "succeeded" {
			t.Fatalf("post-close idempotent Manual = (%+v, %v), want succeeded run %s", afterClose, err, first.ID)
		}

		mu.Lock()
		calls := execCount
		mu.Unlock()
		if calls != 1 {
			t.Fatalf("expected execute called exactly once, got %d", calls)
		}
	})

	t.Run("revision_conflict_across_config_change", func(t *testing.T) {
		db := openTestDB(t)
		cfg1 := baseTaskConfig(intervalTask("t1", 60, true))
		svc1, _ := newTestService(t, db, cfg1, nil)
		if err := svc1.Start(); err != nil {
			t.Fatalf("svc1 Start failed: %v", err)
		}
		oldRev := svc1.Snapshot().Revision
		svc1.Close()

		tModified := intervalTask("t1", 60, true)
		tModified.Action.Text = "say updated"
		cfg2 := baseTaskConfig(tModified)
		svc2, _ := newTestService(t, db, cfg2, nil)
		if err := svc2.Start(); err != nil {
			t.Fatalf("svc2 Start failed: %v", err)
		}
		newRev := svc2.Snapshot().Revision
		if newRev == oldRev {
			t.Fatalf("expected revision to change after task config update")
		}

		if _, err := svc2.Manual(context.Background(), "t1", makeManualID(time.Now()), oldRev); !fault.Is(err, "REVISION_CONFLICT") {
			t.Fatalf("expected REVISION_CONFLICT with old revision, got %v", err)
		}
		if _, err := svc2.Manual(context.Background(), "t1", makeManualID(time.Now()), ""); !fault.Is(err, "REVISION_CONFLICT") {
			t.Fatalf("expected REVISION_CONFLICT with empty revision, got %v", err)
		}
	})

	t.Run("validation_guards_rate_limit_and_queue_full", func(t *testing.T) {
		db := openTestDB(t)
		cfg := baseTaskConfig(
			intervalTask("enabled", 60, true),
			dailyTask("disabled", "09:00", "UTC", false),
		)
		svc, rec := newTestService(t, db, cfg, nil)
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		rev := svc.Snapshot().Revision

		badIDs := []string{
			"",
			"not-a-valid-id",
			"123456789012-" + securefs.ID(),
			fmt.Sprintf("%013d-%s", time.Now().UnixMilli(), strings.ToUpper(securefs.ID())),
		}
		for _, id := range badIDs {
			if _, err := svc.Manual(context.Background(), "enabled", id, rev); !fault.Is(err, "INVALID_INPUT") {
				t.Fatalf("requestID=%q: expected INVALID_INPUT, got %v", id, err)
			}
		}

		// Clock skew & expired timestamp bounds (>5m past or >30s future).
		if _, err := svc.Manual(context.Background(), "enabled", makeManualID(time.Now().Add(-6*time.Minute)), rev); !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for expired request timestamp, got %v", err)
		}
		if _, err := svc.Manual(context.Background(), "enabled", makeManualID(time.Now().Add(45*time.Second)), rev); !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for future request timestamp, got %v", err)
		}

		if _, err := svc.Manual(context.Background(), "missing", makeManualID(time.Now()), rev); !fault.Is(err, "NOT_FOUND") {
			t.Fatalf("expected NOT_FOUND, got %v", err)
		}
		if _, err := svc.Manual(context.Background(), "disabled", makeManualID(time.Now()), rev); !fault.Is(err, "FORBIDDEN") {
			t.Fatalf("expected FORBIDDEN for disabled task, got %v", err)
		}

		// Canceled caller ctx before commit.
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := svc.Manual(canceledCtx, "enabled", makeManualID(time.Now()), rev); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}

		// Execute one successful manual run, then immediate second manual run hits RATE_LIMITED.
		run1, err := svc.Manual(context.Background(), "enabled", makeManualID(time.Now()), rev)
		if err != nil {
			t.Fatalf("Manual failed: %v", err)
		}
		rec.waitRunStatus(t, run1.ID, "succeeded")
		if _, err := svc.Manual(context.Background(), "enabled", makeManualID(time.Now().Add(time.Second)), rev); !fault.Is(err, "RATE_LIMITED") {
			t.Fatalf("expected RATE_LIMITED within 10s, got %v", err)
		}

		// Queue limit check (len(s.queue) >= queueLimit).
		svc2, _ := newTestService(t, openTestDB(t), baseTaskConfig(intervalTask("qtask", 60, true)), nil)
		svc2.mu.Lock()
		svc2.started = true
		for i := range queueLimit {
			svc2.queue <- Run{ID: fmt.Sprintf("fill-%d", i), TaskID: "qtask"}
		}
		svc2.mu.Unlock()
		if _, err := svc2.Manual(context.Background(), "qtask", makeManualID(time.Now()), svc2.Snapshot().Revision); !fault.Is(err, "BUSY") {
			t.Fatalf("expected BUSY when queue is full, got %v", err)
		}
		// Drain dummy queue items cleanly before t.Cleanup calls Close.
		for range queueLimit {
			<-svc2.queue
		}
	})
}

func TestPauseAndResumeLifecycle(t *testing.T) {
	t.Run("snapshot_before_start_after_start_and_after_close", func(t *testing.T) {
		db := openTestDB(t)
		cfg := baseTaskConfig(
			intervalTask("enabled-task", 60, true),
			dailyTask("disabled-task", "09:00", "UTC", false),
		)
		svc, _ := newTestService(t, db, cfg, nil)

		before := svc.Snapshot()
		if !before.Paused || before.Reason == "" || len(before.Items) != 2 {
			t.Fatalf("unexpected pre-start snapshot: %+v", before)
		}
		if before.Items[0].NextAt != nil || before.Items[1].NextAt != nil {
			t.Fatalf("expected nil NextAt while paused before Start")
		}
		if _, err := svc.Manual(context.Background(), "enabled-task", makeManualID(time.Now()), before.Revision); !fault.Is(err, "UNAVAILABLE") {
			t.Fatalf("expected UNAVAILABLE before Start, got %v", err)
		}

		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		// Calling Start twice must fail with UNAVAILABLE.
		if err := svc.Start(); !fault.Is(err, "UNAVAILABLE") {
			t.Fatalf("expected UNAVAILABLE on second Start, got %v", err)
		}

		active := svc.Snapshot()
		if active.Paused || active.Reason != "" {
			t.Fatalf("unexpected active snapshot: %+v", active)
		}
		if active.Items[0].NextAt == nil || active.Items[1].NextAt != nil {
			t.Fatalf("expected NextAt set only for enabled task, got %+v", active.Items)
		}

		svc.Close()
		closedSnap := svc.Snapshot()
		if !closedSnap.Paused || closedSnap.Items[0].NextAt != nil {
			t.Fatalf("expected paused snapshot after Close, got %+v", closedSnap)
		}
		if _, err := svc.Manual(context.Background(), "enabled-task", makeManualID(time.Now()), active.Revision); !fault.Is(err, "UNAVAILABLE") {
			t.Fatalf("expected UNAVAILABLE after Close, got %v", err)
		}
	})

	t.Run("storage_failure_pauses_service_and_restart_resumes", func(t *testing.T) {
		rawDB := openTestDB(t)
		fdb := &faultyDB{Store: rawDB}
		cfg := baseTaskConfig(
			intervalTask("t1", 60, true),
			intervalTask("t2", 60, true),
		)

		svc1, rec1 := newTestService(t, fdb, cfg, nil)
		if err := svc1.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		rev := svc1.Snapshot().Revision

		// First run succeeds so we have a persisted ID for idempotent check even while paused.
		okID := makeManualID(time.Now())
		okRun, err := svc1.Manual(context.Background(), "t1", okID, rev)
		if err != nil {
			t.Fatalf("initial Manual failed: %v", err)
		}
		rec1.waitRunStatus(t, okRun.ID, "succeeded")

		// Trigger storage failure on next Manual commit using t2 (no cooldown active).
		diskErr := errors.New("disk full")
		fdb.mu.Lock()
		fdb.failNextTx = diskErr
		fdb.mu.Unlock()
		if _, err := svc1.Manual(context.Background(), "t2", makeManualID(time.Now()), rev); !errors.Is(err, diskErr) {
			t.Fatalf("expected %v from Manual commit failure, got %v", diskErr, err)
		}

		pausedSnap := svc1.Snapshot()
		if !pausedSnap.Paused || pausedSnap.Items[0].NextAt != nil || pausedSnap.Items[1].NextAt != nil {
			t.Fatalf("expected Paused=true and NextAt=nil after storage failure, got %+v", pausedSnap)
		}
		if got := rec1.countTopic("tasks.paused"); got != 1 {
			t.Fatalf("expected 1 tasks.paused event, got %d", got)
		}
		if _, err := svc1.Manual(context.Background(), "t2", makeManualID(time.Now().Add(time.Second)), rev); !fault.Is(err, "UNAVAILABLE") {
			t.Fatalf("expected UNAVAILABLE while paused, got %v", err)
		}
		// Existing run ID lookup still works idempotently while paused.
		if got, err := svc1.Manual(context.Background(), "t1", okID, rev); err != nil || got.ID != okID {
			t.Fatalf("expected idempotent lookup to succeed while paused, got (%+v, %v)", got, err)
		}
		// tick() is a no-op while paused.
		svc1.mu.Lock()
		svc1.byID["t1"].next = time.Now().UTC().Add(-time.Second)
		svc1.mu.Unlock()
		svc1.tick()
		runs, err := svc1.List(context.Background(), "", 10, 0)
		if err != nil || len(runs) != 1 {
			t.Fatalf("expected tick while paused not to insert runs, got len=%d err=%v", len(runs), err)
		}
		svc1.Close()

		// "Resume" by starting a new Service once storage is healthy again.
		svc2, rec2 := newTestService(t, rawDB, cfg, nil)
		if err := svc2.Start(); err != nil {
			t.Fatalf("svc2 Start failed: %v", err)
		}
		resumed := svc2.Snapshot()
		if resumed.Paused || resumed.Items[0].NextAt == nil || resumed.Items[1].NextAt == nil {
			t.Fatalf("expected resumed active snapshot, got %+v", resumed)
		}
		nextRun, err := svc2.Manual(context.Background(), "t2", makeManualID(time.Now()), resumed.Revision)
		if err != nil {
			t.Fatalf("Manual after resume failed: %v", err)
		}
		rec2.waitRunStatus(t, nextRun.ID, "succeeded")
	})

	t.Run("start_storage_failure_pauses_without_dispatching", func(t *testing.T) {
		rawDB := openTestDB(t)
		fdb := &faultyDB{Store: rawDB}
		var execCalls atomic.Int64
		svc, rec := newTestService(t, fdb, baseTaskConfig(intervalTask("t1", 60, true)), func(context.Context, config.Task, string) error {
			execCalls.Add(1)
			return nil
		})
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		// Inject failure specifically for UPDATE task_runs SET status='running'.
		fdb.mu.Lock()
		fdb.failExecSub = "status='running'"
		fdb.failExecErr = errors.New("io error on start")
		fdb.mu.Unlock()

		run, err := svc.Manual(context.Background(), "t1", makeManualID(time.Now()), svc.Snapshot().Revision)
		if err != nil {
			t.Fatalf("Manual failed: %v", err)
		}

		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for !svc.Snapshot().Paused {
			select {
			case <-rec.ch:
			case <-deadline.C:
				t.Fatal("timed out waiting for service to pause after start failure")
			}
		}
		if got := execCalls.Load(); got != 0 {
			t.Fatalf("expected execute not called on start failure, got %d", got)
		}
		svc.mu.Lock()
		stillRunning := svc.byID["t1"].running
		svc.mu.Unlock()
		if stillRunning {
			t.Fatal("expected item.running cleared after start failure")
		}
		// Record remains queued until recovery on Close/restart.
		got, err := svc.Get(context.Background(), run.ID)
		if err != nil || got.Status != "queued" {
			t.Fatalf("expected run to remain queued before recovery, got %+v (err=%v)", got, err)
		}
		svc.Close()
		recovered, err := svc.Get(context.Background(), run.ID)
		if err != nil || recovered.Status != "canceled" || recovered.ErrorCode != "CANCELED" {
			t.Fatalf("expected Close recovery to cancel queued run, got %+v (err=%v)", recovered, err)
		}
	})
}

func TestWorkerStatusTransitions(t *testing.T) {
	t.Run("succeeded_failed_and_unknown_transitions", func(t *testing.T) {
		db := openTestDB(t)

		type outcomeCase struct {
			taskID     string
			err        error
			doPanic    bool
			wantStatus string
			wantCode   string
		}

		cases := []outcomeCase{
			{taskID: "ok", err: nil, wantStatus: "succeeded", wantCode: ""},
			// All stable local/pre-dispatch fault codes -> failed.
			{taskID: "f-invalid", err: fault.New("INVALID_INPUT", "secret"), wantStatus: "failed", wantCode: "INVALID_INPUT"},
			{taskID: "f-forbidden", err: fault.New("FORBIDDEN", "secret"), wantStatus: "failed", wantCode: "FORBIDDEN"},
			{taskID: "f-unsup", err: fault.New("UNSUPPORTED_CAPABILITY", "secret"), wantStatus: "failed", wantCode: "UNSUPPORTED_CAPABILITY"},
			{taskID: "f-offline", err: fault.New("NODE_OFFLINE", "secret"), wantStatus: "failed", wantCode: "NODE_OFFLINE"},
			{taskID: "f-unavail", err: fault.New("UNAVAILABLE", "secret"), wantStatus: "failed", wantCode: "UNAVAILABLE"},
			{taskID: "f-busy", err: fault.New("BUSY", "secret"), wantStatus: "failed", wantCode: "BUSY"},
			{taskID: "f-rate", err: fault.New("RATE_LIMITED", "secret"), wantStatus: "failed", wantCode: "RATE_LIMITED"},
			{taskID: "f-notfound", err: fault.New("NOT_FOUND", "secret"), wantStatus: "failed", wantCode: "NOT_FOUND"},
			{taskID: "f-cap", err: fault.New("CAPACITY_EXCEEDED", "secret"), wantStatus: "failed", wantCode: "CAPACITY_EXCEEDED"},
			// Ambiguous/unknown fault codes & raw errors & panics -> unknown.
			{taskID: "u-res", err: fault.New("RESULT_UNKNOWN", "secret"), wantStatus: "unknown", wantCode: "RESULT_UNKNOWN"},
			{taskID: "u-deadline", err: fault.New("DEADLINE_EXCEEDED", "secret"), wantStatus: "unknown", wantCode: "DEADLINE_EXCEEDED"},
			{taskID: "u-cancel", err: fault.New("CANCELED", "secret"), wantStatus: "unknown", wantCode: "CANCELED"},
			{taskID: "u-internal", err: fault.New("INTERNAL", "secret"), wantStatus: "unknown", wantCode: "INTERNAL"},
			{taskID: "u-badresp", err: fault.New("INVALID_RESPONSE", "secret"), wantStatus: "unknown", wantCode: "INVALID_RESPONSE"},
			{taskID: "u-ctx-deadline", err: context.DeadlineExceeded, wantStatus: "unknown", wantCode: "DEADLINE_EXCEEDED"},
			{taskID: "u-ctx-cancel", err: context.Canceled, wantStatus: "unknown", wantCode: "CANCELED"},
			{taskID: "u-raw", err: errors.New("raw remote failure secret"), wantStatus: "unknown", wantCode: "INTERNAL"},
			{taskID: "u-weird", err: fault.New("SOMETHING_NEW", "secret"), wantStatus: "unknown", wantCode: "RESULT_UNKNOWN"},
			{taskID: "u-panic", doPanic: true, wantStatus: "unknown", wantCode: "RESULT_UNKNOWN"},
		}

		byID := make(map[string]outcomeCase, len(cases))
		tasks := make([]config.Task, 0, len(cases))
		for _, tc := range cases {
			byID[tc.taskID] = tc
			tasks = append(tasks, intervalTask(tc.taskID, 60, true))
		}

		svc, rec := newTestService(t, db, baseTaskConfig(tasks...), func(_ context.Context, task config.Task, _ string) error {
			tc := byID[task.ID]
			if tc.doPanic {
				panic("unexpected panic in executor")
			}
			return tc.err
		})
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		rev := svc.Snapshot().Revision
		now := time.Now().UTC()

		runIDs := make(map[string]string, len(cases))
		for _, tc := range cases {
			run, err := svc.Manual(context.Background(), tc.taskID, makeManualID(now), rev)
			if err != nil {
				t.Fatalf("Manual(%s) failed: %v", tc.taskID, err)
			}
			runIDs[tc.taskID] = run.ID
		}

		for _, tc := range cases {
			got := rec.waitRunStatus(t, runIDs[tc.taskID], tc.wantStatus)
			if got.ErrorCode != tc.wantCode {
				t.Fatalf("case %s: ErrorCode = %q, want %q", tc.taskID, got.ErrorCode, tc.wantCode)
			}
			if got.StartedAt == nil || got.FinishedAt == nil {
				t.Fatalf("case %s: expected StartedAt and FinishedAt to be set: %+v", tc.taskID, got)
			}
			if strings.Contains(got.Message, "secret") {
				t.Fatalf("case %s: remote error text leaked into Message: %q", tc.taskID, got.Message)
			}
			persisted, err := svc.Get(context.Background(), runIDs[tc.taskID])
			if err != nil || persisted.Status != tc.wantStatus || persisted.ErrorCode != tc.wantCode {
				t.Fatalf("case %s: persisted mismatch %+v (err=%v)", tc.taskID, persisted, err)
			}
		}

		// Verify running -> succeeded emitted full status progression for "ok".
		rec.waitRunStatus(t, runIDs["ok"], "running")
		for _, item := range svc.Snapshot().Items {
			if item.Running {
				t.Fatalf("expected item %s Running=false after completion", item.Config.ID)
			}
		}
	})

	t.Run("canceled_when_paused_before_worker_dispatch", func(t *testing.T) {
		db := openTestDB(t)
		var execCalls atomic.Int64
		svc, rec := newTestService(t, db, baseTaskConfig(intervalTask("c1", 60, true)), func(context.Context, config.Task, string) error {
			execCalls.Add(1)
			return nil
		})
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		due := time.Now().UTC()
		run := svc.newRun(svc.byID["c1"], securefs.ID(), "scheduled", due, due)
		if ok, err := svc.repo.insert(context.Background(), run, svc.byID["c1"].schedule.slot(due), due); err != nil || !ok {
			t.Fatalf("insert failed: ok=%v err=%v", ok, err)
		}

		svc.mu.Lock()
		svc.byID["c1"].running = true
		svc.pauseLocked()
		svc.mu.Unlock()

		svc.work(run)

		got := rec.waitRunStatus(t, run.ID, "canceled")
		if got.ErrorCode != "CANCELED" || got.StartedAt != nil || got.FinishedAt == nil {
			t.Fatalf("unexpected canceled run: %+v", got)
		}
		if got := execCalls.Load(); got != 0 {
			t.Fatalf("expected execute not called on paused canceled run, got %d", got)
		}
	})

	t.Run("canceled_queued_overflow_run_on_close", func(t *testing.T) {
		db := openTestDB(t)
		// Occupy all 4 workers while a 5th run stays queued in s.queue until Close().
		tasks := []config.Task{
			intervalTask("w1", 60, true),
			intervalTask("w2", 60, true),
			intervalTask("w3", 60, true),
			intervalTask("w4", 60, true),
			intervalTask("w5", 60, true),
		}
		allBusy := make(chan struct{})
		var entered int
		var mu sync.Mutex
		svc, _ := newTestService(t, db, baseTaskConfig(tasks...), func(ctx context.Context, task config.Task, _ string) error {
			mu.Lock()
			entered++
			if entered == workerCount {
				close(allBusy)
			}
			mu.Unlock()
			<-ctx.Done()
			return ctx.Err()
		})
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		rev := svc.Snapshot().Revision
		now := time.Now().UTC()
		for _, id := range []string{"w1", "w2", "w3", "w4"} {
			if _, err := svc.Manual(context.Background(), id, makeManualID(now), rev); err != nil {
				t.Fatalf("Manual(%s) failed: %v", id, err)
			}
		}
		<-allBusy

		// Queue w5 while all 4 workers are blocked inside execute.
		w5Run, err := svc.Manual(context.Background(), "w5", makeManualID(now), rev)
		if err != nil {
			t.Fatalf("Manual(w5) failed: %v", err)
		}

		svc.Close()

		gotW5, err := svc.Get(context.Background(), w5Run.ID)
		if err != nil {
			t.Fatalf("Get(w5) failed: %v", err)
		}
		if gotW5.Status != "canceled" || gotW5.ErrorCode != "CANCELED" || gotW5.FinishedAt == nil {
			t.Fatalf("expected queued w5 run to be canceled on Close, got %+v", gotW5)
		}
	})
}

func TestGetAndListValidationAndOrdering(t *testing.T) {
	db := openTestDB(t)
	cfg := baseTaskConfig(
		intervalTask("alpha", 60, true),
		dailyTask("beta", "10:00", "UTC", true),
	)
	svc, rec := newTestService(t, db, cfg, nil)
	if err := svc.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	rev := svc.Snapshot().Revision
	now := time.Now().UTC()

	rAlpha, err := svc.Manual(context.Background(), "alpha", makeManualID(now), rev)
	if err != nil {
		t.Fatalf("Manual(alpha) failed: %v", err)
	}
	rBeta, err := svc.Manual(context.Background(), "beta", makeManualID(now.Add(time.Millisecond)), rev)
	if err != nil {
		t.Fatalf("Manual(beta) failed: %v", err)
	}
	rec.waitRunStatus(t, rAlpha.ID, "succeeded")
	rec.waitRunStatus(t, rBeta.ID, "succeeded")

	if rBeta.TargetID != "main-group" {
		t.Fatalf("bot.message TargetID = %q, want main-group", rBeta.TargetID)
	}

	if _, err := svc.Get(context.Background(), ""); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for empty ID, got %v", err)
	}
	if _, err := svc.Get(context.Background(), strings.Repeat("a", 65)); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for 65-char ID, got %v", err)
	}
	if _, err := svc.Get(context.Background(), "nonexistent-id"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND, got %v", err)
	}

	for _, args := range []struct {
		taskID string
		limit  int
		offset int
	}{
		{strings.Repeat("a", 65), 10, 0},
		{"", 0, 0},
		{"", 1001, 0},
		{"", 10, -1},
	} {
		if _, err := svc.List(context.Background(), args.taskID, args.limit, args.offset); !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("List(%+v): expected INVALID_INPUT, got %v", args, err)
		}
	}

	all, err := svc.List(context.Background(), "", 10, 0)
	if err != nil || len(all) != 2 {
		t.Fatalf("List all = (%d, %v), want 2", len(all), err)
	}
	if !all[0].CreatedAt.After(all[1].CreatedAt) && (all[0].CreatedAt.Equal(all[1].CreatedAt) && all[0].ID < all[1].ID) {
		t.Fatalf("List ordering not DESC: %+v", all)
	}

	page2, err := svc.List(context.Background(), "", 1, 1)
	if err != nil || len(page2) != 1 || page2[0].ID != all[1].ID {
		t.Fatalf("List offset=1 = (%+v, %v), want [%s]", page2, err, all[1].ID)
	}

	onlyBeta, err := svc.List(context.Background(), "beta", 10, 0)
	if err != nil || len(onlyBeta) != 1 || onlyBeta[0].ID != rBeta.ID {
		t.Fatalf("List(beta) = (%+v, %v), want [%s]", onlyBeta, err, rBeta.ID)
	}
}

func TestNewRejectsInvalidTaskSchedule(t *testing.T) {
	db := openTestDB(t)
	badTask := intervalTask("bad", 10, true) // < 60 seconds
	if _, err := New(context.Background(), db, baseTaskConfig(badTask), nil, func(string, any) {}, testLogger()); err == nil {
		t.Fatal("expected New to fail for invalid task schedule")
	}
}

func TestScheduledTickDispatchDuplicateAndStorageFailure(t *testing.T) {
	t.Run("tick_dispatches_due_run_and_skips_duplicate_cursor", func(t *testing.T) {
		db := openTestDB(t)
		var execCalls int
		var mu sync.Mutex
		svc, rec := newTestService(t, db, baseTaskConfig(intervalTask("tick-ok", 60, true)), func(context.Context, config.Task, string) error {
			mu.Lock()
			execCalls++
			mu.Unlock()
			return nil
		})
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		due := time.Now().UTC().Add(-2 * time.Second).Truncate(time.Second)
		svc.mu.Lock()
		svc.byID["tick-ok"].next = due
		svc.mu.Unlock()

		svc.tick()

		runs, err := svc.List(context.Background(), "tick-ok", 10, 0)
		if err != nil || len(runs) != 1 {
			t.Fatalf("expected 1 scheduled run after tick, got %d (err=%v)", len(runs), err)
		}
		if runs[0].Trigger != "scheduled" {
			t.Fatalf("Trigger = %q, want scheduled", runs[0].Trigger)
		}
		got := rec.waitRunStatus(t, runs[0].ID, "succeeded")
		if got.Status != "succeeded" {
			t.Fatalf("unexpected run status: %+v", got)
		}

		// Re-setting item.next to the same due timestamp must be ignored via persisted cursor.
		svc.mu.Lock()
		svc.byID["tick-ok"].next = due
		svc.mu.Unlock()
		svc.tick()

		runsAfter, err := svc.List(context.Background(), "tick-ok", 10, 0)
		if err != nil || len(runsAfter) != 1 {
			t.Fatalf("expected duplicate due tick to be ignored, got %d runs (err=%v)", len(runsAfter), err)
		}
		mu.Lock()
		calls := execCalls
		mu.Unlock()
		if calls != 1 {
			t.Fatalf("expected execute called once, got %d", calls)
		}
	})

	t.Run("tick_storage_failure_pauses_service", func(t *testing.T) {
		rawDB := openTestDB(t)
		fdb := &faultyDB{Store: rawDB}
		svc, rec := newTestService(t, fdb, baseTaskConfig(intervalTask("tick-fail", 60, true)), nil)
		if err := svc.Start(); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		fdb.mu.Lock()
		fdb.failNextTx = errors.New("db write error during tick")
		fdb.mu.Unlock()

		svc.mu.Lock()
		svc.byID["tick-fail"].next = time.Now().UTC().Add(-2 * time.Second)
		svc.mu.Unlock()

		svc.tick()

		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for !svc.Snapshot().Paused || rec.countTopic("tasks.paused") < 1 {
			select {
			case <-rec.ch:
			case <-deadline.C:
				t.Fatalf("timed out waiting for paused state and tasks.paused event (paused=%v, events=%d)", svc.Snapshot().Paused, rec.countTopic("tasks.paused"))
			}
		}
		if got := rec.countTopic("tasks.paused"); got != 1 {
			t.Fatalf("expected 1 tasks.paused event, got %d", got)
		}
	})
}

func TestWorkerFinishStorageFailurePausesService(t *testing.T) {
	rawDB := openTestDB(t)
	fdb := &faultyDB{Store: rawDB}
	svc, rec := newTestService(t, fdb, baseTaskConfig(intervalTask("fin-fail", 60, true)), func(context.Context, config.Task, string) error {
		// Arm failure right before finish runs UPDATE task_runs SET status=?...
		fdb.mu.Lock()
		fdb.failExecSub = "finished_at=?"
		fdb.failExecErr = errors.New("io error on finish")
		fdb.mu.Unlock()
		return nil
	})
	if err := svc.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	if _, err := svc.Manual(context.Background(), "fin-fail", makeManualID(time.Now()), svc.Snapshot().Revision); err != nil {
		t.Fatalf("Manual failed: %v", err)
	}

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for !svc.Snapshot().Paused || rec.countTopic("tasks.paused") < 1 {
		select {
		case <-rec.ch:
		case <-deadline.C:
			t.Fatalf("timed out waiting for service to pause after finish storage failure (paused=%v, events=%d)", svc.Snapshot().Paused, rec.countTopic("tasks.paused"))
		}
	}
	if got := rec.countTopic("tasks.paused"); got != 1 {
		t.Fatalf("expected 1 tasks.paused event, got %d", got)
	}
}

func TestRepositoryCleanupRetention(t *testing.T) {
	db := openTestDB(t)
	svc, _ := newTestService(t, db, baseTaskConfig(intervalTask("cl", 60, true)), nil)
	now := time.Now().UTC()

	insertSeed := func(id string, created time.Time, finished *time.Time, status string) {
		t.Helper()
		var fin any
		if finished != nil {
			fin = finished.UnixMilli()
		}
		_, err := db.ExecContext(context.Background(), `INSERT INTO task_runs(id,task_id,task_name,revision,action_kind,target_id,trigger,request_key,scheduled_at,created_at,finished_at,status,error_code,message)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, "cl", "Task cl", "rev", "command.execute", "survival", "manual", "k-"+id, created.UnixMilli(), created.UnixMilli(), fin, status, "", "")
		if err != nil {
			t.Fatalf("seed %s failed: %v", id, err)
		}
	}

	oldFin := now.Add(-31 * 24 * time.Hour)
	midFin := now.Add(-20 * time.Minute)
	freshFin := now.Add(-2 * time.Minute)

	insertSeed("expired-finished", now.Add(-31*24*time.Hour), &oldFin, "succeeded")
	insertSeed("expired-unfinished", now.Add(-31*24*time.Hour), nil, "running")
	insertSeed("recent-within-10k", now.Add(-20*time.Minute), &midFin, "succeeded")
	insertSeed("fresh-young", now.Add(-2*time.Minute), &freshFin, "succeeded")

	if err := svc.repo.cleanup(context.Background()); err != nil {
		t.Fatalf("repo.cleanup failed: %v", err)
	}

	if _, err := svc.Get(context.Background(), "expired-finished"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected >30d finished run to be deleted, got err=%v", err)
	}
	for _, kept := range []string{"expired-unfinished", "recent-within-10k", "fresh-young"} {
		if _, err := svc.Get(context.Background(), kept); err != nil {
			t.Fatalf("expected %s to be preserved by cleanup, got err=%v", kept, err)
		}
	}
}

func TestReconcileDeleteAndReaddPreventsOverlapAndPreservesRevision(t *testing.T) {
	db := openTestDB(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	svc, rec := newTestService(t, db, baseTaskConfig(intervalTask("t-readd", 300, true)), func(context.Context, config.Task, string) error {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			close(started)
			<-release
		}
		return nil
	})
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}

	revBefore := svc.Snapshot().Revision
	// Unrelated config change must NOT alter task revision.
	otherCfg := baseTaskConfig(intervalTask("t-readd", 300, true))
	otherCfg.Binding.MaxPlayersPerIdentity = 11
	if err := svc.Reconcile(otherCfg); err != nil {
		t.Fatal(err)
	}
	if got := svc.Snapshot().Revision; got != revBefore {
		t.Fatalf("unrelated config change altered task revision: got %s, want %s", got, revBefore)
	}

	// Start a manual run and block inside execute.
	run1, err := svc.Manual(context.Background(), "t-readd", makeManualID(time.Now()), revBefore)
	if err != nil {
		t.Fatalf("Manual run1 failed: %v", err)
	}
	<-started

	// Delete the task while run1 is executing, then re-add the same ID immediately.
	if err := svc.Reconcile(baseTaskConfig()); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reconcile(baseTaskConfig(intervalTask("t-readd", 300, true))); err != nil {
		t.Fatal(err)
	}

	snap := svc.Snapshot()
	if len(snap.Items) != 1 || !snap.Items[0].Running {
		t.Fatalf("expected re-added task to remain marked running while old worker executes, got %+v", snap.Items)
	}
	if _, err := svc.Manual(context.Background(), "t-readd", makeManualID(time.Now()), snap.Revision); !fault.Is(err, "BUSY") {
		t.Fatalf("expected BUSY on re-added task while old worker executes, got %v", err)
	}

	close(release)
	rec.waitRunStatus(t, run1.ID, "succeeded")

	// Still within 10s manual cooldown after old run completed.
	if _, err := svc.Manual(context.Background(), "t-readd", makeManualID(time.Now()), snap.Revision); !fault.Is(err, "RATE_LIMITED") {
		t.Fatalf("expected RATE_LIMITED cooldown preserved across delete+readd, got %v", err)
	}

	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("expected execute called exactly once, got %d", gotCalls)
	}
}
