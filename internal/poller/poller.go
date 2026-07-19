package poller

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/mouloud/upwork-tracker/internal/config"
	"github.com/mouloud/upwork-tracker/internal/matcher"
	"github.com/mouloud/upwork-tracker/internal/model"
	"github.com/mouloud/upwork-tracker/internal/notifier"
)

type Fetcher interface {
	Fetch(ctx context.Context) ([]model.Job, error)
}

type Store interface {
	IsNew(ctx context.Context, jobID string) (bool, error)
	MarkProcessed(ctx context.Context, jobID string, job model.Job) error
}

type Poller struct {
	cfgManager  *config.Manager
	fetcher     Fetcher
	store       Store
	notifierMap map[string]notifier.INotifier
	logger      *slog.Logger

	done   chan struct{}
	mu     sync.Mutex
	running bool
}

func New(
	cfgManager *config.Manager,
	fetcher Fetcher,
	store Store,
	notifierMap map[string]notifier.INotifier,
	logger *slog.Logger,
) *Poller {
	if logger == nil {
		logger = slog.Default()
	}
	return &Poller{
		cfgManager:  cfgManager,
		fetcher:     fetcher,
		store:       store,
		notifierMap: notifierMap,
		logger:      logger,
		done:        make(chan struct{}),
	}
}

func (p *Poller) Start(ctx context.Context) error {
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return nil
	}
	p.running = true
	p.mu.Unlock()

	cfg := p.cfgManager.Get()
	interval := time.Duration(cfg.PollIntervalSeconds) * time.Second

	p.logger.Info("poller started", "interval", interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			p.logger.Info("poller context canceled, stopping")
			return ctx.Err()
		case <-p.done:
			p.logger.Info("poller stopped")
			return nil
		case <-ticker.C:
			p.runCycle(ctx)

			newCfg := p.cfgManager.Get()
			newInterval := time.Duration(newCfg.PollIntervalSeconds) * time.Second
			if newInterval != interval {
				interval = newInterval
				ticker.Reset(interval)
				p.logger.Info("poller interval changed", "interval", interval)
			}
		}
	}
}

func (p *Poller) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running {
		p.running = false
		close(p.done)
	}
}

func (p *Poller) runCycle(ctx context.Context) {
	cfg := p.cfgManager.Get()
	dispatchTimeout := time.Duration(cfg.PollIntervalSeconds) * time.Second
	if dispatchTimeout > 30*time.Second {
		dispatchTimeout = 30 * time.Second
	}

	p.logger.Debug("poll cycle starting")

	jobs, err := p.fetcher.Fetch(ctx)
	if err != nil {
		p.logger.Error("fetch failed, skipping cycle", "error", err)
		return
	}

	if len(jobs) == 0 {
		p.logger.Debug("no jobs in feed")
		return
	}

	now := time.Now()
	newJobs := 0

	for _, job := range jobs {
		isNew, err := p.store.IsNew(ctx, job.ID)
		if err != nil {
			p.logger.Error("dedup check failed", "job_id", job.ID, "error", err)
			continue
		}
		if !isNew {
			continue
		}
		newJobs++

		rules := matcher.Match(job, cfg.Rules, now)
		if len(rules) == 0 {
			if err := p.store.MarkProcessed(ctx, job.ID, job); err != nil {
				p.logger.Error("mark processed failed", "job_id", job.ID, "error", err)
			}
			continue
		}

		p.dispatch(ctx, job, rules, dispatchTimeout)

		processedJob := job
		matchedKeywords := p.collectKeywords(rules, job)
		processedJob.MatchedKeywords = matchedKeywords
		if err := p.store.MarkProcessed(ctx, job.ID, processedJob); err != nil {
			p.logger.Error("mark processed failed", "job_id", job.ID, "error", err)
		}
	}

	p.logger.Debug("poll cycle complete", "total", len(jobs), "new", newJobs)
}

func (p *Poller) dispatch(ctx context.Context, job model.Job, rules []config.Rule, timeout time.Duration) {
	notifierSet := make(map[string]struct{})
	for _, rule := range rules {
		for _, name := range rule.NotifierNames {
			notifierSet[name] = struct{}{}
		}
	}

	if len(notifierSet) == 0 {
		return
	}

	dispatchCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var wg sync.WaitGroup

	for name := range notifierSet {
		n, ok := p.notifierMap[name]
		if !ok {
			p.logger.Warn("notifier not found", "name", name)
			continue
		}

		wg.Add(1)
		go func(nn notifier.INotifier) {
			defer wg.Done()
			if err := nn.Notify(dispatchCtx, job); err != nil {
				p.logger.Error("notifier error", "name", nn.Name(), "error", err)
			}
		}(n)
	}

	wg.Wait()
}

func (p *Poller) collectKeywords(rules []config.Rule, job model.Job) []string {
	seen := make(map[string]struct{})
	var keywords []string
	for _, rule := range rules {
		for _, kw := range rule.Keywords {
			if _, ok := seen[kw]; !ok {
				seen[kw] = struct{}{}
				keywords = append(keywords, kw)
			}
		}
	}
	return keywords
}
