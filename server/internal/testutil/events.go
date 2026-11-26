package testutil

import (
	"sync"

	"baton/server/internal/service"
)

type RecordingPublisher struct {
	mu     sync.Mutex
	events []service.Event
}

func (p *RecordingPublisher) Publish(event service.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, event)
}

// Drain returns all recorded events in publication order.
func (p *RecordingPublisher) Drain() []service.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	events := p.events
	p.events = nil
	return events
}
