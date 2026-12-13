package harness

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Duke1616/etask/internal/ai"
)

// WrapProvider 使用观测器装饰 ai.Provider，无侵入地统计每轮模型调用耗时、TTFT 与 Token 消耗。
func WrapProvider(inner ai.Provider, observers ...LoopObserver) ai.Provider {
	obs := NewCompositeObserver(observers...)
	if inner == nil || len(obs.observers) == 0 {
		return inner
	}
	return &observedProvider{
		Provider: inner,
		observer: obs,
	}
}

type observedProvider struct {
	ai.Provider // 匿名内嵌接口，非增强方法（Name/Model）自动透传
	observer    LoopObserver
	round       atomic.Int64
}

func (p *observedProvider) Stream(ctx context.Context, request ai.Request) (ai.Stream, error) {
	step := int(p.round.Add(1))
	model := p.Model()
	if err := p.observer.OnModelStart(ctx, step, model); err != nil {
		return nil, err
	}

	startedAt := time.Now()
	stream, err := p.Provider.Stream(ctx, request)
	if err != nil {
		_ = p.observer.OnModelEnd(ctx, ModelStepResult{
			Step:       step,
			Model:      model,
			DurationMs: time.Since(startedAt).Milliseconds(),
			Err:        err,
		})
		return nil, err
	}
	return &observedStream{
		Stream:    stream,
		ctx:       ctx,
		observer:  p.observer,
		step:      step,
		model:     model,
		startedAt: startedAt,
	}, nil
}

type observedStream struct {
	ai.Stream // 匿名内嵌接口，Current/Err 自动透传
	ctx       context.Context
	observer  LoopObserver
	step      int
	model     string
	startedAt time.Time

	ttftMs    int64
	usage     ai.Usage
	streamErr error
	once      sync.Once
}

func (s *observedStream) Next() bool {
	if s.Stream.Next() {
		ev := s.Current()
		if s.ttftMs == 0 && ((ev.Type == ai.EventTypeTextDelta && ev.Text != "") ||
			(ev.Type == ai.EventTypeReasoningDelta && ev.Reasoning != "")) {
			s.ttftMs = time.Since(s.startedAt).Milliseconds()
		}
		if ev.Type == ai.EventTypeCompleted {
			s.usage = ev.Usage
			s.finish(nil)
		} else if ev.Type == ai.EventTypeFailed {
			s.streamErr = ev.Err
			s.finish(ev.Err)
		}
		return true
	}
	if err := s.Err(); err != nil {
		s.streamErr = err
		s.finish(err)
	} else {
		s.finish(nil)
	}
	return false
}

func (s *observedStream) Close() error {
	s.finish(s.streamErr)
	return s.Stream.Close()
}

func (s *observedStream) finish(err error) {
	s.once.Do(func() {
		_ = s.observer.OnModelEnd(s.ctx, ModelStepResult{
			Step:       s.step,
			Model:      s.model,
			DurationMs: time.Since(s.startedAt).Milliseconds(),
			TTFTMs:     s.ttftMs,
			Usage:      s.usage,
			Err:        err,
		})
	})
}

var (
	_ ai.Provider = (*observedProvider)(nil)
	_ ai.Stream   = (*observedStream)(nil)
)
