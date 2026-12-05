package security

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const securityEventQueueCapacity = 4096

type eventPersister struct {
	store   Store
	queue   chan EventAggregate
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
	dropped atomic.Int64
}

func newEventPersister(store Store) *eventPersister {
	p := &eventPersister{store: store, queue: make(chan EventAggregate, securityEventQueueCapacity), stop: make(chan struct{}), done: make(chan struct{})}
	go p.run()
	return p
}

func (p *eventPersister) enqueue(item EventAggregate) bool {
	select {
	case p.queue <- item:
		return true
	default:
		return false
	}
}

func (p *eventPersister) Close(ctx context.Context) error {
	p.once.Do(func() { close(p.stop) })
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *eventPersister) run() {
	defer close(p.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	pending := make(map[string]EventAggregate)
	flush := func() {
		if len(pending) == 0 {
			return
		}
		items := make([]EventAggregate, 0, len(pending))
		for _, item := range pending {
			items = append(items, item)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if p.store.IncrementEvents(ctx, items) == nil {
			clear(pending)
		}
	}
	for {
		select {
		case event := <-p.queue:
			p.aggregate(pending, event)
		case <-ticker.C:
			flush()
		case <-p.stop:
			for {
				select {
				case event := <-p.queue:
					p.aggregate(pending, event)
				default:
					flush()
					return
				}
			}
		}
	}
}

func (p *eventPersister) aggregate(pending map[string]EventAggregate, incoming EventAggregate) {
	key := incoming.key()
	item, ok := pending[key]
	if ok {
		item.merge(incoming)
		pending[key] = item
		return
	}
	if len(pending) >= securityEventQueueCapacity {
		p.dropped.Add(incoming.Count)
		return
	}
	// User-Agent belongs to the live event snapshot, as before.
	incoming.UserAgent = ""
	pending[key] = incoming
}
