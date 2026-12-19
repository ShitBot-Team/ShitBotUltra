package task

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
)

const (
	workerCount = 4
	queueLimit  = 64
	maxDelay    = 30 * time.Second
)

type Execute func(context.Context, config.Task, string) error

type entry struct {
	config     config.Task
	schedule   schedule
	next       time.Time
	running    bool // Mirror of activeRuns[id] > 0; includes queued work.
	lastManual time.Time
	generation uint64
}

type Item struct {
	Config  config.Task `json:"config"`
	NextAt  *time.Time  `json:"next_at,omitempty"`
	Running bool        `json:"running"`
}

type Snapshot struct {
	Revision string `json:"revision"`
	Paused   bool   `json:"paused"`
	Reason   string `json:"reason"`
	Items    []Item `json:"items"`
}

type Service struct {
	mu             sync.Mutex
	ctx            context.Context
	cancel         context.CancelFunc
	repo           repository
	entries        []*entry
	byID           map[string]*entry
	activeRuns     map[string]int
	lastManual     map[string]time.Time
	queuedReserved int
	nextGen        uint64
	revision       string
	execute        Execute
	emit           func(string, any)
	logger         *slog.Logger
	queue          chan Run
	wg             sync.WaitGroup
	started        bool
	closed         bool
	storageFailed  bool
	closeOnce      sync.Once
}

func taskRevision(tasks []config.Task) (string, error) {
	normalized := tasks
	if normalized == nil {
		normalized = []config.Task{}
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func New(ctx context.Context, db storage.Database, cfg config.Config, execute Execute, emit func(string, any), logger *slog.Logger) (*Service, error) {
	rev, err := taskRevision(cfg.Tasks)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Service{
		ctx:        ctx,
		cancel:     cancel,
		repo:       repository{db: db},
		byID:       map[string]*entry{},
		activeRuns: map[string]int{},
		lastManual: map[string]time.Time{},
		revision:   rev,
		execute:    execute,
		emit:       emit,
		logger:     logger,
		queue:      make(chan Run, queueLimit),
	}
	for _, task := range cfg.Tasks {
		plan, err := newSchedule(task.Schedule)
		if err != nil {
			cancel()
			return nil, err
		}
		s.nextGen++
		item := &entry{config: task, schedule: plan, generation: s.nextGen}
		s.entries = append(s.entries, item)
		s.byID[task.ID] = item
	}
	return s, nil
}

func (s *Service) emitEvent(topic string, payload any) {
	if s.emit != nil {
		s.emit(topic, payload)
	}
}

func (s *Service) isRunningLocked(taskID string, item *entry) bool {
	return s.activeRuns[taskID] > 0 || (item != nil && item.running)
}

func (s *Service) releaseRunLocked(taskID string) {
	if n := s.activeRuns[taskID]; n > 1 {
		s.activeRuns[taskID] = n - 1
	} else {
		delete(s.activeRuns, taskID)
	}
	if cur := s.byID[taskID]; cur != nil {
		cur.running = s.activeRuns[taskID] > 0
	}
}

func (s *Service) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started || s.closed || s.ctx.Err() != nil {
		return fault.New("UNAVAILABLE", "定时任务不能重复启动或在关闭后启动")
	}
	if err := s.repo.recover(s.ctx); err != nil {
		return err
	}
	now := time.Now()
	for _, item := range s.entries {
		if item.config.Enabled {
			item.next = item.schedule.next(now)
		}
	}
	s.started = true
	s.wg.Add(workerCount + 1)
	for range workerCount {
		go s.worker()
	}
	go s.loop()
	return nil
}

func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.cancel()
		s.mu.Unlock()
		s.wg.Wait()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.repo.recover(ctx); err != nil {
			s.logger.Warn("定时任务关闭记录未完成；下次启动将恢复未完成状态")
		}
	})
}

func ValidateTasks(cfg config.Config) error {
	for _, t := range cfg.Tasks {
		if _, err := newSchedule(t.Schedule); err != nil {
			return err
		}
	}
	return nil
}

// Reconcile atomically reloads the scheduler's task definitions, preserving
// active run tracking, manual cooldowns, and next fire time for unchanged enabled schedules.
func (s *Service) Reconcile(cfg config.Config) error {
	plans := make([]schedule, len(cfg.Tasks))
	for i, t := range cfg.Tasks {
		plan, err := newSchedule(t.Schedule)
		if err != nil {
			return err
		}
		plans[i] = plan
	}
	newRevision, err := taskRevision(cfg.Tasks)
	if err != nil {
		return err
	}

	now := time.Now()
	s.mu.Lock()
	entries := make([]*entry, 0, len(cfg.Tasks))
	byID := make(map[string]*entry, len(cfg.Tasks))
	for i, t := range cfg.Tasks {
		item := &entry{
			config:     t,
			schedule:   plans[i],
			running:    s.activeRuns[t.ID] > 0,
			lastManual: s.lastManual[t.ID],
		}
		if old := s.byID[t.ID]; old != nil {
			if old.config == t {
				item.generation = old.generation
			} else {
				s.nextGen++
				item.generation = s.nextGen
			}
			if t.Enabled && old.config.Enabled && old.config.Schedule == t.Schedule && !old.next.IsZero() {
				item.next = old.next
			}
		} else {
			s.nextGen++
			item.generation = s.nextGen
		}
		if t.Enabled && item.next.IsZero() && s.started {
			item.next = item.schedule.next(now)
		}
		if !t.Enabled {
			item.next = time.Time{}
		}
		entries = append(entries, item)
		byID[t.ID] = item
	}
	s.entries = entries
	s.byID = byID
	s.revision = newRevision
	s.mu.Unlock()
	s.emitEvent("tasks.reloaded", map[string]string{"revision": newRevision})
	return nil
}

func (s *Service) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := Snapshot{Revision: s.revision, Items: []Item{}}
	if s.storageFailed {
		result.Paused, result.Reason = true, "任务记录写入失败，已停止接收新任务；检查存储并重启宿主"
	} else if !s.started || s.closed || s.ctx.Err() != nil {
		result.Paused, result.Reason = true, "调度器尚未启动或正在关闭"
	}
	for _, item := range s.entries {
		value := Item{Config: item.config, Running: s.isRunningLocked(item.config.ID, item)}
		if !result.Paused && !item.next.IsZero() {
			at := item.next
			value.NextAt = &at
		}
		result.Items = append(result.Items, value)
	}
	return result
}

var manualID = regexp.MustCompile(`^([0-9]{13})-[a-f0-9]{32}$`)

// Manual uses a caller-generated timestamp + random ID. Reusing it returns the
// same run. A missing, old ID cannot become a fresh action after log retention.
func (s *Service) Manual(ctx context.Context, taskID, requestID, revision string) (Run, error) {
	match := manualID.FindStringSubmatch(requestID)
	if match == nil {
		return Run{}, fault.New("INVALID_INPUT", "request_id 必须是 13 位 Unix 毫秒时间戳、连字符和 32 位随机小写十六进制")
	}
	previous, err := s.repo.get(ctx, requestID)
	if err == nil {
		if previous.TaskID != taskID {
			return Run{}, fault.New("REVISION_CONFLICT", "request_id 已用于其他任务")
		}
		return previous, nil
	}
	if !fault.Is(err, "NOT_FOUND") {
		return Run{}, err
	}

	stamp, _ := strconv.ParseInt(match[1], 10, 64)
	at := time.UnixMilli(stamp)

	s.mu.Lock()
	if !s.started || s.closed || s.storageFailed || s.ctx.Err() != nil {
		s.mu.Unlock()
		return Run{}, fault.New("UNAVAILABLE", "调度器当前不接收新任务")
	}
	item := s.byID[taskID]
	if item == nil {
		s.mu.Unlock()
		return Run{}, fault.New("NOT_FOUND", "未找到指定的定时任务")
	}
	if revision != s.revision {
		s.mu.Unlock()
		return Run{}, fault.New("REVISION_CONFLICT", "运行配置已变化，请重新读取正在运行的任务")
	}
	if !item.config.Enabled {
		s.mu.Unlock()
		return Run{}, fault.New("FORBIDDEN", "禁用的任务不能手动执行")
	}
	now := time.Now().UTC()
	if now.Sub(at) > 5*time.Minute || at.After(now.Add(30*time.Second)) {
		s.mu.Unlock()
		return Run{}, fault.New("INVALID_INPUT", "此次请求已过期或客户端时钟偏差过大；先确认执行记录，不要直接重发")
	}
	if s.isRunningLocked(taskID, item) || s.queuedReserved+len(s.queue) >= queueLimit {
		s.mu.Unlock()
		return Run{}, fault.New("BUSY", "任务仍在排队或执行，或全局任务队列已满")
	}
	if now.Sub(s.lastManual[taskID]) < 10*time.Second {
		s.mu.Unlock()
		return Run{}, fault.New("RATE_LIMITED", "同一任务手动提交至少间隔 10 秒")
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return Run{}, err
	}
	run := s.newRun(item, requestID, "manual", now, now)
	prevManual := s.lastManual[taskID]
	s.activeRuns[taskID]++
	s.queuedReserved++
	item.running = true
	s.lastManual[taskID] = now
	item.lastManual = now
	s.mu.Unlock()

	// Acceptance is owned by Core once begun. Losing the browser connection
	// cannot cancel the commit between its reservation and the queue handoff.
	acceptCtx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	inserted, err := s.repo.insert(acceptCtx, run, "manual:"+requestID, at)
	cancel()

	rollbackReservation := func() {
		s.queuedReserved--
		s.releaseRunLocked(taskID)
		if s.lastManual[taskID].Equal(now) {
			if prevManual.IsZero() {
				delete(s.lastManual, taskID)
			} else {
				s.lastManual[taskID] = prevManual
			}
			if cur := s.byID[taskID]; cur != nil {
				cur.lastManual = prevManual
			}
		}
	}

	if err != nil {
		emitPaused := false
		s.mu.Lock()
		rollbackReservation()
		if !fault.Is(err, "RATE_LIMITED") {
			emitPaused = s.pauseLocked()
		}
		s.mu.Unlock()
		if emitPaused {
			s.emitEvent("tasks.paused", map[string]string{"code": "STORAGE_UNAVAILABLE"})
		}
		return Run{}, err
	}
	if !inserted {
		s.mu.Lock()
		rollbackReservation()
		s.mu.Unlock()
		return Run{}, fault.New("REVISION_CONFLICT", "请求不新于已受理的手动请求，请核对执行记录与客户端时间")
	}

	s.mu.Lock()
	s.queuedReserved--
	if s.closed || s.storageFailed || s.ctx.Err() != nil {
		s.releaseRunLocked(taskID)
		s.mu.Unlock()
		return run, nil
	}
	s.queue <- run // Capacity is bounded by queuedReserved + len(queue) <= queueLimit.
	s.mu.Unlock()
	s.emitEvent("tasks.changed", run)
	return run, nil
}

func (s *Service) Get(ctx context.Context, id string) (Run, error) {
	if len(id) < 1 || len(id) > 64 {
		return Run{}, fault.New("INVALID_INPUT", "任务记录 ID 无效")
	}
	return s.repo.get(ctx, id)
}

func (s *Service) List(ctx context.Context, taskID string, limit, offset int) ([]Run, error) {
	if len(taskID) > 64 || limit < 1 || limit > 1000 || offset < 0 {
		return nil, fault.New("INVALID_INPUT", "任务查询参数无效")
	}
	return s.repo.list(ctx, taskID, limit, offset)
}

func (s *Service) newRun(item *entry, id, trigger string, due, now time.Time) Run {
	target := item.config.Action.NodeID
	if item.config.Action.Kind == "bot.message" {
		target = item.config.Action.RouteID
	}
	return Run{
		ID:          id,
		TaskID:      item.config.ID,
		TaskName:    item.config.Name,
		Revision:    s.revision,
		ActionKind:  item.config.Action.Kind,
		TargetID:    target,
		Trigger:     trigger,
		ScheduledAt: due.UTC(),
		CreatedAt:   now.UTC(),
		Status:      "queued",
		Generation:  item.generation,
	}
}

func (s *Service) pauseLocked() bool {
	if !s.storageFailed {
		s.storageFailed = true
		s.logger.Warn("任务记录写入失败，调度器已暂停接收新任务")
		return true
	}
	return false
}

func (s *Service) loop() {
	defer s.wg.Done()
	tick := time.NewTicker(time.Second)
	cleanup := time.NewTicker(time.Minute)
	defer tick.Stop()
	defer cleanup.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			s.tick()
		case <-cleanup.C:
			ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
			err := s.repo.cleanup(ctx)
			cancel()
			if err != nil && s.ctx.Err() == nil {
				s.logger.Warn("定时任务记录清理未完成")
			}
		}
	}
}

type dueTask struct {
	run      Run
	slot     string
	due      time.Time
	reserved bool
}

func (s *Service) tick() {
	now := time.Now().UTC()
	var dueItems []dueTask

	s.mu.Lock()
	if s.closed || s.storageFailed || s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	for _, item := range s.entries {
		if item.next.IsZero() || item.next.After(now) {
			continue
		}
		due := item.next
		item.next = item.schedule.next(now)
		run := s.newRun(item, securefs.ID(), "scheduled", due, now)
		reserved := false
		if now.Sub(due) > maxDelay {
			run.Status, run.ErrorCode, run.Message = "skipped", "DEADLINE_EXCEEDED", "错过计划时点超过 30 秒，未补发"
		} else if s.isRunningLocked(item.config.ID, item) || s.queuedReserved+len(s.queue) >= queueLimit {
			run.Status, run.ErrorCode, run.Message = "skipped", "BUSY", "同一任务尚未完成或任务队列已满，未补发"
		} else {
			s.activeRuns[item.config.ID]++
			s.queuedReserved++
			item.running = true
			reserved = true
		}
		if run.Status == "skipped" {
			run.FinishedAt = &now
		}
		dueItems = append(dueItems, dueTask{
			run:      run,
			slot:     item.schedule.slot(due),
			due:      due,
			reserved: reserved,
		})
	}
	s.mu.Unlock()

	for _, item := range dueItems {
		ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
		inserted, err := s.repo.insert(ctx, item.run, item.slot, item.due)
		cancel()
		if err != nil {
			emitPaused := false
			s.mu.Lock()
			if item.reserved {
				s.queuedReserved--
				s.releaseRunLocked(item.run.TaskID)
			}
			emitPaused = s.pauseLocked()
			s.mu.Unlock()
			if emitPaused {
				s.emitEvent("tasks.paused", map[string]string{"code": "STORAGE_UNAVAILABLE"})
			}
			return
		}
		if !inserted {
			if item.reserved {
				s.mu.Lock()
				s.queuedReserved--
				s.releaseRunLocked(item.run.TaskID)
				s.mu.Unlock()
			}
			continue
		}
		if item.reserved {
			s.mu.Lock()
			s.queuedReserved--
			if s.closed || s.storageFailed || s.ctx.Err() != nil {
				s.releaseRunLocked(item.run.TaskID)
				s.mu.Unlock()
				continue
			}
			s.queue <- item.run
			s.mu.Unlock()
		}
		s.emitEvent("tasks.changed", item.run)
	}
}
