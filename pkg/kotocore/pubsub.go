package kotocore

import (
	"sync"
	"sync/atomic"
)

// Subscription is a non-blocking, drop-counted live event stream for in-process
// BYOA agents, UI overlays, or continuity drivers. A slow consumer NEVER stalls
// recording or audio threads.
type Subscription struct {
	id        uint64
	sessionID string // empty = all sessions
	ch        chan Event
	dropped   atomic.Uint64
	closeOnce sync.Once
	onClose   func(uint64)
}

// C returns the read-only event channel.
func (s *Subscription) C() <-chan Event { return s.ch }

// Dropped returns how many events were skipped because this consumer fell behind.
func (s *Subscription) Dropped() uint64 { return s.dropped.Load() }

// Close unsubscribes and closes the channel safely.
func (s *Subscription) Close() {
	s.closeOnce.Do(func() {
		if s.onClose != nil {
			s.onClose(s.id)
		}
		close(s.ch)
	})
}

func (s *Subscription) trySend(ev Event) {
	select {
	case s.ch <- ev:
	default:
		s.dropped.Add(1)
	}
}

// Subscribe streams events for [sessionID] into a bounded non-blocking channel.
func (st *Store) Subscribe(sessionID string, bufferSize int) *Subscription {
	return st.addSubscription(sessionID, bufferSize)
}

// SubscribeAll streams events across every session in this Store.
func (st *Store) SubscribeAll(bufferSize int) *Subscription {
	return st.addSubscription("", bufferSize)
}

func (st *Store) addSubscription(sessionID string, bufferSize int) *Subscription {
	if bufferSize <= 0 {
		bufferSize = 32
	}
	st.subMu.Lock()
	st.nextSubID++
	id := st.nextSubID
	sub := &Subscription{
		id:        id,
		sessionID: sessionID,
		ch:        make(chan Event, bufferSize),
		onClose: func(subID uint64) {
			st.subMu.Lock()
			delete(st.subs, subID)
			st.subMu.Unlock()
		},
	}
	if st.subs == nil {
		st.subs = make(map[uint64]*Subscription)
	}
	st.subs[id] = sub
	st.subMu.Unlock()
	return sub
}

func (st *Store) broadcastEvent(ev Event) {
	st.subMu.RLock()
	for _, sub := range st.subs {
		if sub.sessionID == "" || sub.sessionID == ev.SessionID {
			sub.trySend(ev)
		}
	}
	st.subMu.RUnlock()
}
