// Package probe measures server latency with TCP connect timing. ICMP would
// need elevated privileges on most platforms; TCP connect RTT is an honest,
// unprivileged approximation and is labelled as such in the UI.
package probe

import (
	"context"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Target is a server to measure.
type Target struct {
	ID   string `json:"id"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Result is one measurement.
type Result struct {
	ID     string   `json:"server_id"`
	RTTMS  *float64 `json:"rtt_ms"`
	Failed bool     `json:"failed"`
	Error  string   `json:"error,omitempty"`
}

// Measure runs up to `concurrency` probes in parallel, taking the best of
// `samples` connects per target.
func Measure(ctx context.Context, targets []Target, samples, concurrency int, timeout time.Duration) []Result {
	if samples <= 0 {
		samples = 2
	}
	if concurrency <= 0 {
		concurrency = 16
	}
	results := make([]Result, len(targets))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(i int, t Target) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = measureOne(ctx, t, samples, timeout)
		}(i, t)
	}
	wg.Wait()
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].RTTMS == nil || results[j].RTTMS == nil {
			return results[j].RTTMS == nil && results[i].RTTMS != nil
		}
		return *results[i].RTTMS < *results[j].RTTMS
	})
	return results
}

func measureOne(ctx context.Context, t Target, samples int, timeout time.Duration) Result {
	res := Result{ID: t.ID}
	addr := net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	var best time.Duration
	var lastErr error
	for i := 0; i < samples; i++ {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		start := time.Now()
		var d net.Dialer
		c, err := d.DialContext(cctx, "tcp", addr)
		rtt := time.Since(start)
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		_ = c.Close()
		if best == 0 || rtt < best {
			best = rtt
		}
	}
	if best == 0 {
		res.Failed = true
		if lastErr != nil {
			res.Error = lastErr.Error()
		}
		return res
	}
	ms := float64(best.Microseconds()) / 1000
	res.RTTMS = &ms
	return res
}
