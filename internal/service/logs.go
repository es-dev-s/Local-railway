package service

import (
	"sync"
	"time"

	"github.com/mase/mase-server/internal/model"
)

const defaultLogCapacity = 1000

type LogBuffer struct {
	mu    sync.RWMutex
	lines []model.LogLine
	cap   int
	subs  map[chan model.LogLine]struct{}
}

func NewLogBuffer(capacity int) *LogBuffer {
	if capacity <= 0 {
		capacity = defaultLogCapacity
	}
	return &LogBuffer{
		lines: make([]model.LogLine, 0, capacity),
		cap:   capacity,
		subs:  make(map[chan model.LogLine]struct{}),
	}
}

func (b *LogBuffer) Append(stream, message string) {
	line := model.LogLine{
		Timestamp: time.Now().UTC(),
		Stream:    stream,
		Message:   message,
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.lines) >= b.cap {
		b.lines = append(b.lines[1:], line)
	} else {
		b.lines = append(b.lines, line)
	}

	for ch := range b.subs {
		select {
		case ch <- line:
		default:
		}
	}
}

func (b *LogBuffer) Snapshot() []model.LogLine {
	b.mu.RLock()
	defer b.mu.RUnlock()

	out := make([]model.LogLine, len(b.lines))
	copy(out, b.lines)
	return out
}

func (b *LogBuffer) Subscribe() (<-chan model.LogLine, func()) {
	ch := make(chan model.LogLine, 64)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()

	cancel := func() {
		b.mu.Lock()
		delete(b.subs, ch)
		close(ch)
		b.mu.Unlock()
	}
	return ch, cancel
}

type LogManager struct {
	mu      sync.RWMutex
	buffers map[string]*LogBuffer
}

func NewLogManager() *LogManager {
	return &LogManager{buffers: make(map[string]*LogBuffer)}
}

func (m *LogManager) ForApp(appID string) *LogBuffer {
	m.mu.RLock()
	buf, ok := m.buffers[appID]
	m.mu.RUnlock()
	if ok {
		return buf
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if buf, ok = m.buffers[appID]; ok {
		return buf
	}
	buf = NewLogBuffer(defaultLogCapacity)
	m.buffers[appID] = buf
	return buf
}

func (m *LogManager) Remove(appID string) {
	m.mu.Lock()
	delete(m.buffers, appID)
	m.mu.Unlock()
}
