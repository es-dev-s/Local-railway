package service

import (
	"fmt"
	"net"
	"sync"
)

type PortAllocator struct {
	minPort int
	maxPort int
	mu      sync.Mutex
	used    map[int]string
}

func NewPortAllocator(minPort, maxPort int) *PortAllocator {
	return &PortAllocator{
		minPort: minPort,
		maxPort: maxPort,
		used:    make(map[int]string),
	}
}

func (p *PortAllocator) Reserve(appID string, preferred int) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if preferred > 0 {
		if owner, taken := p.used[preferred]; taken && owner != appID {
			return 0, fmt.Errorf("port %d already in use", preferred)
		}
		if err := checkPortFree(preferred); err != nil {
			return 0, err
		}
		p.used[preferred] = appID
		return preferred, nil
	}

	for port := p.minPort; port <= p.maxPort; port++ {
		if _, taken := p.used[port]; taken {
			continue
		}
		if err := checkPortFree(port); err != nil {
			continue
		}
		p.used[port] = appID
		return port, nil
	}

	return 0, fmt.Errorf("no free ports in range %d-%d", p.minPort, p.maxPort)
}

func (p *PortAllocator) Release(port int) {
	if port <= 0 {
		return
	}
	p.mu.Lock()
	delete(p.used, port)
	p.mu.Unlock()
}

func (p *PortAllocator) Sync(appID string, port int) {
	if port <= 0 {
		return
	}
	p.mu.Lock()
	p.used[port] = appID
	p.mu.Unlock()
}

func checkPortFree(port int) error {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	return ln.Close()
}
