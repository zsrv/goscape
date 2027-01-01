package friends

import (
	"context"
	"sync"
	"time"
)

// background is the work that no caller waits for. The zero value is ready.
type background struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup
}

// run does f after a while, on its own, unless stop comes first.
func (b *background) run(after time.Duration, f func(context.Context)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()
	ctx := b.ctx
	if ctx.Err() != nil {
		return
	}
	b.work.Go(func() {
		select {
		case <-ctx.Done():
		case <-time.After(after):
			f(ctx)
		}
	})
}

func (b *background) init() {
	if b.ctx == nil {
		b.ctx, b.cancel = context.WithCancel(context.Background())
	}
}

// stop ends what is running and waits for it. Nothing starts afterwards.
func (b *background) stop() {
	b.mu.Lock()
	b.init()
	b.cancel()
	b.mu.Unlock()
	b.work.Wait()
}
