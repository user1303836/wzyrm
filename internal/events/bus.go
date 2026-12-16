package events

import (
	"sync"

	"github.com/user1303836/wzyrm/internal/model"
)

type Subscriber struct {
	ID       uint64
	Channels map[string]struct{} // empty = all channels
	C        chan model.Event
	Missed   chan struct{} // Coalesced notification that a durable event did not fit.
}

type Bus struct {
	mu     sync.RWMutex
	nextID uint64
	subs   map[uint64]*Subscriber
}

func NewBus() *Bus {
	return &Bus{
		subs: make(map[uint64]*Subscriber),
	}
}

func (b *Bus) Subscribe(channelIDs []string, buf int) *Subscriber {
	if buf <= 0 {
		buf = 64
	}
	chMap := make(map[string]struct{}, len(channelIDs))
	for _, id := range channelIDs {
		if id != "" {
			chMap[id] = struct{}{}
		}
	}

	b.mu.Lock()
	b.nextID++
	sub := &Subscriber{
		ID:       b.nextID,
		Channels: chMap,
		C:        make(chan model.Event, buf),
		Missed:   make(chan struct{}, 1),
	}
	b.subs[sub.ID] = sub
	b.mu.Unlock()
	return sub
}

func (b *Bus) Unsubscribe(sub *Subscriber) {
	if sub == nil {
		return
	}
	b.mu.Lock()
	if _, ok := b.subs[sub.ID]; ok {
		delete(b.subs, sub.ID)
		close(sub.C)
	}
	b.mu.Unlock()
}

func (b *Bus) Publish(ev *model.Event) {
	if ev == nil {
		return
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, sub := range b.subs {
		if len(sub.Channels) > 0 && ev.ChannelID != "" {
			if _, ok := sub.Channels[ev.ChannelID]; !ok {
				continue
			}
		}
		select {
		case sub.C <- *ev:
		default:
			if ev.Seq > 0 {
				select {
				case sub.Missed <- struct{}{}:
				default:
				}
			}
		}
	}
}
