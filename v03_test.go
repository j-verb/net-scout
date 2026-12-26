package main

import (
	"context"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestLocalTarget(t *testing.T) {
	for _,tc:=range []struct{prefix,want string}{
		{"10.1.8.34/16","10.1.8.0/24"},
		{"192.168.0.67/26","192.168.0.64/26"},
		{"192.168.1.4/32","192.168.1.4/32"},
	} {
		if got:=localTarget(netip.MustParsePrefix(tc.prefix));got!=tc.want {t.Errorf("%s: got %s, want %s",tc.prefix,got,tc.want)}
	}
}

func TestHistoryRoundTrip(t *testing.T) {
	p:=filepath.Join(t.TempDir(),"nested","history.jsonl")
	event:=historyEntry{Time:time.Now(),Target:"127.0.0.1",Message:"port 22 observed open"}
	if err:=appendHistory(p,[]historyEntry{event});err!=nil {t.Fatal(err)}
	if err:=appendHistory(p,[]historyEntry{event});err!=nil {t.Fatal(err)}
	got,err:=loadHistory(p)
	if err!=nil || len(got)!=2 || got[0].Message!=event.Message {t.Fatalf("history=%+v err=%v",got,err)}
}

func TestSettingsValidate(t *testing.T) {
	f:=settingsForm{values:[5]string{"127.0.0.1","22,80","5s","2","750ms"}}
	r:=f.validate(context.Background(),dashboardConfig{})().(configChecked)
	if r.err!=nil || len(r.cfg.ips)!=1 || len(r.cfg.ports)!=2 || r.cfg.interval!=5*time.Second {t.Fatalf("bad config: %+v",r)}
	f.values[2]="1s"
	if r:=f.validate(context.Background(),dashboardConfig{})().(configChecked);r.err==nil {t.Fatal("accepted invalid refresh")}
}

func TestSettingsSuspendsScheduling(t *testing.T){
	m:=dashboard{ctx:context.Background(),cfg:dashboardConfig{interval:5*time.Second},progress:&atomic.Int64{},form:&settingsForm{},next:time.Now().Add(-time.Second)}
	v,_:=m.Update(clockTick(time.Now()))
	if v.(dashboard).active {t.Fatal("started scan during settings edit")}
	model,_:=m.Update(tea.KeyMsg{Type:tea.KeyRunes,Runes:[]rune{'q'}})
	if model.(dashboard).form.values[0]!="q" {t.Fatal("q should edit settings rather than quit")}
}

func TestWideView(t *testing.T) {
	m:=dashboard{width:110,height:30,progress:&atomic.Int64{},cfg:dashboardConfig{ips:[]netip.Addr{netip.MustParseAddr("127.0.0.1")},ports:[]int{22}},active:true}
	v:=m.View()
	for _,want:=range []string{"RESPONDING HOSTS","HOST DETAILS","E Settings","H History"} {
		if !strings.Contains(v,want) {t.Errorf("missing %q in dashboard",want)}
	}
	if len(strings.Split(v,"\n"))>29 {t.Fatal("dashboard too tall")}
}
