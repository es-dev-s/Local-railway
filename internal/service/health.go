package service

import (
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
)

var listenPortPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)Local:\s+https?://[\d.a-zA-Z-]+:(\d+)`),
	regexp.MustCompile(`(?i)Network:\s+https?://[\d.a-zA-Z.:]+:(\d+)`),
	regexp.MustCompile(`(?i)listening on (?:port )?(\d+)`),
	regexp.MustCompile(`(?i)started server on [\d.a-zA-Z.:]+:(\d+)`),
}

func waitForPort(host string, port int, timeout time.Duration) error {
	return waitForPortListening(host, port, timeout, nil)
}

func waitForPortListening(host string, port int, timeout time.Duration, logs func() []string) error {
	if port <= 0 {
		return fmt.Errorf("invalid port")
	}

	deadline := time.Now().Add(timeout)
	addr := net.JoinHostPort(host, strconvItoa(port))

	for time.Now().Before(deadline) {
		candidates := candidatePorts(port, logs)

		for _, candidate := range candidates {
			candidateAddr := net.JoinHostPort(host, strconvItoa(candidate))
			conn, err := net.DialTimeout("tcp", candidateAddr, 500*time.Millisecond)
			if err == nil {
				_ = conn.Close()
				if candidate != port {
					return fmt.Errorf(
						"app is listening on port %d but Mase allocated port %d — remove hardcoded -p/--port from package.json start script or redeploy",
						candidate, port,
					)
				}
				return nil
			}
		}

		time.Sleep(250 * time.Millisecond)
	}

	return fmt.Errorf("nothing listening on %s after %s", addr, timeout)
}

func candidatePorts(port int, logs func() []string) []int {
	candidates := []int{port}
	seen := map[int]struct{}{port: {}}

	if logs == nil {
		return candidates
	}

	for _, line := range logs() {
		for _, pattern := range listenPortPatterns {
			if matches := pattern.FindStringSubmatch(line); len(matches) > 1 {
				if p, err := parsePort(matches[1]); err == nil {
					if _, ok := seen[p]; !ok {
						seen[p] = struct{}{}
						candidates = append(candidates, p)
					}
				}
			}
		}
	}

	return candidates
}

func parsePort(raw string) (int, error) {
	var port int
	_, err := fmt.Sscanf(strings.TrimSpace(raw), "%d", &port)
	if err != nil || port <= 0 || port > 65535 {
		return 0, fmt.Errorf("invalid port %q", raw)
	}
	return port, nil
}

func strconvItoa(v int) string {
	return fmt.Sprintf("%d", v)
}
