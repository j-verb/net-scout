package main

import (
	"context"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestHostChanges(t *testing.T) {
	ips := []netip.Addr{netip.MustParseAddr("127.0.0.1"),netip.MustParseAddr("127.0.0.2")}
	before := makeHosts(ips,[]result{{IP:"127.0.0.1",Port:22,Status:"open"}})
	after := makeHosts(ips,[]result{
		{IP:"127.0.0.1",Port:22,Status:"refused"},
		{IP:"127.0.0.2",Port:80,Status:"open"},
	})
	if !after[0].responded || len(after[0].open)!=0 || !after[1].responded {
		t.Fatalf("incorrect host aggregation: %+v",after)
	}
	got := strings.Join(changes(before,after),"\n")
	for _,want := range []string{"127.0.0.1:22 no longer observed open","127.0.0.2 responded","127.0.0.2:80 now open"} {
		if !strings.Contains(got,want) { t.Errorf("missing %q in %s",want,got) }
	}
}

func TestDashboardPauseResume(t *testing.T) {
	m := dashboard{ctx:context.Background(),progress:&atomic.Int64{},cfg:dashboardConfig{interval:15*time.Second},paused:true}
	model,cmd := m.Update(tea.KeyMsg{Type:tea.KeyRunes,Runes:[]rune{'p'}})
	resumed := model.(dashboard)
	if resumed.paused || !resumed.active || cmd==nil {
		t.Fatalf("did not resume: %+v",resumed)
	}
	model,_ = resumed.Update(tea.KeyMsg{Type:tea.KeyRunes,Runes:[]rune{'p'}})
	if !model.(dashboard).paused {
		t.Fatal("did not pause")
	}
}

func TestDashboardSmallWindow(t *testing.T) {
	m := dashboard{width:45,height:18,progress:&atomic.Int64{},cfg:dashboardConfig{ips:[]netip.Addr{netip.MustParseAddr("127.0.0.1")},ports:[]int{22}},active:true}
	got := m.View()
	if !strings.Contains(got,"Q Quit") { t.Fatalf("missing quit control: %s",got) }
	if len(strings.Split(got,"\n"))>17 { t.Fatalf("view exceeds window: %s",got) }
}

func TestContinuousScheduling(t *testing.T) {
	cfg := dashboardConfig{
		ips:[]netip.Addr{netip.MustParseAddr("127.0.0.1")},
		ports:[]int{22}, interval:15*time.Second,
	}
	m := dashboard{ctx:context.Background(),cfg:cfg,progress:&atomic.Int64{},active:true}
	model,cmd := m.Update(scanFinished{report:report{Completed:1,Open:1,Results:[]result{{IP:"127.0.0.1",Port:22,Status:"open"}}}})
	done := model.(dashboard)
	if done.active || done.completed != 1 || cmd != nil {
		t.Fatal("completion should schedule the next scan, not start it")
	}
	model,_ = done.Update(clockTick(done.next.Add(-time.Second)))
	if model.(dashboard).active { t.Fatal("started too soon") }
	model,cmd = done.Update(clockTick(done.next))
	if !model.(dashboard).active || cmd == nil { t.Fatal("did not start next scan") }
	done.paused = true
	model,_ = done.Update(clockTick(done.next.Add(time.Hour)))
	if model.(dashboard).active { t.Fatal("started while paused") }
}
