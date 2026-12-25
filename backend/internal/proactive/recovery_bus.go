package proactive

import "sync"

type ReminderRecoveryBus struct {
	mu          sync.Mutex
	nextID      int64
	subscribers map[int64]reminderRecoverySubscriber
}

type reminderRecoverySubscriber struct {
	userID func() string
	items  chan string
}

func NewReminderRecoveryBus() *ReminderRecoveryBus {
	return &ReminderRecoveryBus{subscribers: map[int64]reminderRecoverySubscriber{}}
}

func (bus *ReminderRecoveryBus) Subscribe(userID func() string) (<-chan string, func()) {
	bus.mu.Lock()
	bus.nextID++
	identifier := bus.nextID
	items := make(chan string, 1)
	bus.subscribers[identifier] = reminderRecoverySubscriber{userID: userID, items: items}
	bus.mu.Unlock()
	return items, func() {
		bus.mu.Lock()
		delete(bus.subscribers, identifier)
		bus.mu.Unlock()
	}
}

func (bus *ReminderRecoveryBus) Request(userID, reminderID string) int {
	if bus == nil {
		return 0
	}
	bus.mu.Lock()
	defer bus.mu.Unlock()
	queued := 0
	for _, subscriber := range bus.subscribers {
		if subscriber.userID == nil || subscriber.userID() != userID {
			continue
		}
		select {
		case subscriber.items <- reminderID:
			queued++
		default:
		}
	}
	return queued
}
