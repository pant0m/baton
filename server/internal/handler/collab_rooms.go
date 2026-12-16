package handler

import (
	"encoding/binary"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"baton/server/internal/service"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// Hocuspocus frames start with the room name as a lib0 varString, followed by
// a varUint message type. Connection-level ping and pong are a single byte.
const (
	collabAuthMessage  = 2
	collabCloseMessage = 7
	collabPingMessage  = 9
	collabPongMessage  = 10
	collabMaxRoomName  = 256
)

func readCollabFrame(data []byte) (room string, kind uint64, ok bool) {
	size, n := binary.Uvarint(data)
	if n <= 0 || size > collabMaxRoomName || uint64(len(data)-n) < size {
		return "", 0, false
	}
	name := data[n : n+int(size)]
	if !utf8.Valid(name) {
		return "", 0, false
	}
	kind, m := binary.Uvarint(data[n+int(size):])
	if m <= 0 {
		return "", 0, false
	}
	return string(name), kind, true
}

func connectionLevelFrame(data []byte) bool {
	return len(data) == 1 && (data[0] == collabPingMessage || data[0] == collabPongMessage)
}

func collabCloseFrame(room, reason string) []byte {
	frame := binary.AppendUvarint(nil, uint64(len(room)))
	frame = append(frame, room...)
	frame = binary.AppendUvarint(frame, collabCloseMessage)
	frame = binary.AppendUvarint(frame, uint64(len(reason)))
	return append(frame, reason...)
}

// One browser connection multiplexes several rooms. Each room carries its
// own ticket and is authorized, re-validated and closed independently; all
// rooms on a connection belong to the member who opened the first one.
type liveRoom struct {
	ticket        atomic.Pointer[liveTicket]
	notifiedScope *service.CollabDraftScope // guarded by liveSocket.mu
	closed        bool                      // guarded by liveSocket.mu
}

type liveSocket struct {
	client, target *websocket.Conn
	clientWrite    sync.Mutex
	targetWrite    sync.Mutex
	mu             sync.Mutex
	member         uuid.UUID
	rooms          map[string]*liveRoom
	closeOnce      sync.Once
}

func newLiveSocket(client, target *websocket.Conn) *liveSocket {
	return &liveSocket{client: client, target: target, rooms: map[string]*liveRoom{}}
}

func (s *liveSocket) close(reason string) {
	s.closeOnce.Do(func() {
		if reason != "" {
			s.client.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, reason), time.Now().Add(100*time.Millisecond))
		}
		s.client.Close()
		s.target.Close()
	})
}

func (s *liveSocket) memberID() uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.member
}

func (s *liveSocket) room(name string) *liveRoom {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rooms[name]
}

func (s *liveSocket) isClosed(r *liveRoom) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return r.closed
}

// bind records the ticket the sidecar presented for a room. Only a load may
// open a room; a token renewal must match the open room's grant.
func (s *liveSocket) bind(t liveTicket, open bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.member != uuid.Nil && s.member != t.ID {
		return false
	}
	name := t.room()
	r := s.rooms[name]
	if r != nil && r.closed {
		return false
	}
	if r == nil {
		if !open {
			return false
		}
		r = &liveRoom{}
		s.rooms[name] = r
	} else if prior := r.ticket.Load(); prior != nil && (prior.Workspace != t.Workspace || prior.ID != t.ID) {
		return false
	}
	r.ticket.Store(&t)
	if t.Scope != nil {
		copied := *t.Scope
		r.notifiedScope = &copied
	} else {
		r.notifiedScope = nil
	}
	s.member = t.ID
	return true
}

func (s *liveSocket) shouldNotifyScope(name string, target service.CollabDraftScope) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rooms[name]
	if r == nil || r.closed {
		return false
	}
	if r.notifiedScope != nil && service.SameCollabDraftScope(*r.notifiedScope, target) {
		return false
	}
	copied := target
	r.notifiedScope = &copied
	return true
}

func (s *liveSocket) clearNotifiedScope(name string, target service.CollabDraftScope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rooms[name]
	if r != nil && r.notifiedScope != nil && service.SameCollabDraftScope(*r.notifiedScope, target) {
		r.notifiedScope = nil
	}
}

// A fresh authentication for a room closed by the relay starts it over.
func (s *liveSocket) forgetClosed(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.rooms[name]; r != nil && r.closed {
		delete(s.rooms, name)
	}
}

func (s *liveSocket) openRooms() map[string]*liveTicket {
	s.mu.Lock()
	defer s.mu.Unlock()
	rooms := make(map[string]*liveTicket, len(s.rooms))
	for name, r := range s.rooms {
		if t := r.ticket.Load(); t != nil && !r.closed {
			rooms[name] = t
		}
	}
	return rooms
}

// closeRoom ends one room and leaves the others on the connection running.
func (s *liveSocket) closeRoom(name, reason string) {
	s.clientWrite.Lock()
	s.mu.Lock()
	r := s.rooms[name]
	if r == nil || r.closed {
		s.mu.Unlock()
		s.clientWrite.Unlock()
		return
	}
	r.closed = true
	s.mu.Unlock()
	deadline := time.Now().Add(100 * time.Millisecond)
	s.client.SetWriteDeadline(deadline)
	err := s.client.WriteMessage(websocket.BinaryMessage, collabCloseFrame(name, reason))
	s.clientWrite.Unlock()
	if err == nil {
		s.targetWrite.Lock()
		s.target.SetWriteDeadline(time.Now().Add(time.Second))
		err = s.target.WriteMessage(websocket.BinaryMessage, collabCloseFrame(name, reason))
		s.targetWrite.Unlock()
	}
	if err != nil {
		s.close("")
	}
}

// write sends one frame. Frames addressed to a room closed in the meantime
// are dropped.
func (s *liveSocket) write(dst *websocket.Conn, kind int, data []byte, r *liveRoom, timeout time.Duration) error {
	lock := &s.targetWrite
	if dst == s.client {
		lock = &s.clientWrite
	}
	lock.Lock()
	defer lock.Unlock()
	if r != nil && s.isClosed(r) {
		return nil
	}
	if err := dst.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	return dst.WriteMessage(kind, data)
}

// route decides whether one frame may cross the relay. It returns false when
// the connection has to end.
func (h *Handler) route(socket *liveSocket, dst *websocket.Conn, kind int, data []byte, timeout time.Duration) bool {
	if connectionLevelFrame(data) {
		return socket.write(dst, kind, data, nil, timeout) == nil
	}
	name, message, ok := readCollabFrame(data)
	if !ok {
		socket.close("rejected")
		return false
	}
	r := socket.room(name)
	if dst == socket.client {
		if r == nil {
			// Before the sidecar has presented a ticket for a room, only the
			// authentication result and a close may reach the browser.
			if message != collabAuthMessage && message != collabCloseMessage {
				return true
			}
		} else if socket.isClosed(r) || !h.checkLiveRoom(socket, name, r.ticket.Load()) {
			return true
		}
	} else if r != nil {
		if socket.isClosed(r) {
			if message != collabAuthMessage {
				return true
			}
			socket.forgetClosed(name)
			r = nil
		} else if t := r.ticket.Load(); t != nil && t.Exp <= h.deps.Now().Unix() {
			socket.closeRoom(name, "ticket_expired")
			return true
		}
	}
	if err := socket.write(dst, kind, data, r, timeout); err != nil {
		socket.close("")
		return false
	}
	return true
}
