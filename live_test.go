package main

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLiveResultsRemainSeparate(t *testing.T) {
	ips := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("127.0.0.2")}
	previous := []result{{IP: "127.0.0.2", Port: 22, Status: "open"}}
	m := dashboard{ctx: context.Background(), progress: &atomic.Int64{},
		cfg:   dashboardConfig{target: "lab", ips: ips, ports: []int{22, 80}, interval: 15 * time.Second},
		hosts: makeHosts(ips, previous), last: report{Open: 1, Results: previous}, completed: 1,
		width: 120, height: 30}
	m.begin()
	m.feed.add(result{IP: "127.0.0.1", Port: 80, Status: "open"})
	model, _ := m.Update(clockTick(time.Now()))
	m = model.(dashboard)
	if len(m.visible()) != 1 || m.liveOpen != 1 || m.liveCompleted != 1 || m.picked() != "127.0.0.1" {
		t.Fatalf("wrong live display: %+v", m.visible())
	}
	if m.completed != 1 || len(m.last.Results) != 1 || m.last.Results[0].IP != "127.0.0.2" || len(m.logs) != 0 || len(m.inventory) != 0 {
		t.Fatal("partial results changed completed state")
	}
	if !strings.Contains(m.View(), "LIVE RESPONDING 1/2") {
		t.Fatal("missing live label")
	}
	m.feed.add(result{IP: "127.0.0.2", Port: 22, Status: "refused"})
	m.feed.setPhase("DNS lookup")
	model, _ = m.Update(clockTick(time.Now()))
	m = model.(dashboard)
	if len(m.visible()) != 2 || m.picked() != "127.0.0.2" || m.livePhase != "DNS lookup" {
		t.Fatalf("selection or phase not updated: %q %q", m.picked(), m.livePhase)
	}
	model, _ = m.Update(clockTick(time.Now()))
	m = model.(dashboard)
	if m.liveCompleted != 2 {
		t.Fatal("duplicate results from repeated tick")
	}
	completed := report{Open: 1, Completed: 2, Results: []result{{IP: "127.0.0.1", Port: 80, Status: "open"}, {IP: "127.0.0.2", Port: 22, Status: "refused"}}}
	model, _ = m.Update(scanFinished{report: completed})
	m = model.(dashboard)
	if m.active || m.feed != nil || m.completed != 2 || m.picked() != "127.0.0.2" || len(m.inventory) != 2 {
		t.Fatal("completed scan did not replace live state")
	}
}

func TestScanFeedConcurrentDrain(t *testing.T) {
	feed := &scanFeed{phase: "TCP checks"}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				feed.add(result{IP: "127.0.0.1", Port: 80, Status: "open"})
			}
		}()
	}
	n := 0
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	for {
		batch, _ := feed.drain()
		n += len(batch)
		select {
		case <-done:
			batch, _ = feed.drain()
			n += len(batch)
			if n != 800 {
				t.Fatalf("received %d results, want 800", n)
			}
			return
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func TestScanReportsIncrementalResults(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	var observed []result
	got := scanWithProgress(context.Background(), []netip.Addr{netip.MustParseAddr("127.0.0.1")}, []int{port}, 2, time.Second, func(r result) { observed = append(observed, r) })
	if len(got) != 1 || len(observed) != 1 || got[0] != observed[0] || observed[0].Status != "open" {
		t.Fatalf("got %v, observed %v", got, observed)
	}
}
