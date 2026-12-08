package main

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type historySubscribers struct {
	mu    sync.Mutex
	users map[int64]map[chan struct{}]struct{}
}

func (s *historySubscribers) subscribe(userID int64) (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.users == nil {
		s.users = make(map[int64]map[chan struct{}]struct{})
	}
	if s.users[userID] == nil {
		s.users[userID] = make(map[chan struct{}]struct{})
	}
	updates := make(chan struct{}, 1)
	s.users[userID][updates] = struct{}{}
	return updates, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.users[userID], updates)
		if len(s.users[userID]) == 0 {
			delete(s.users, userID)
		}
	}
}

func (s *historySubscribers) notify(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for updates := range s.users[userID] {
		select {
		case updates <- struct{}{}:
		default:
		}
	}
}

func (app *application) historySocketHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := app.requireUser(w, r)
	if !ok {
		return
	}
	updates, unsubscribe := app.history.subscribe(user.ID)
	defer unsubscribe()

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	log.Println("WebSocket connected: /api/history/ws")
	defer conn.CloseNow()
	ctx := conn.CloseRead(r.Context())
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		var update bool
		select {
		case <-ctx.Done():
			return
		case <-updates:
			update = true
		case <-ticker.C:
		}

		requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		current, err := app.currentUser(r.WithContext(requestCtx))
		if err != nil || current.ID != user.ID {
			cancel()
			conn.Close(websocket.StatusPolicyViolation, "session expired")
			return
		}
		if update {
			err = conn.Write(requestCtx, websocket.MessageText, []byte("history_changed"))
		} else {
			err = conn.Ping(requestCtx)
		}
		cancel()
		if err != nil {
			return
		}
		if update {
			log.Println("WebSocket sent: history_changed")
		}
	}
}
