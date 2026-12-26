package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type dashboardConfig struct {
	target string
	ips []netip.Addr
	ports []int
	workers int
	timeout, interval time.Duration
	showAll bool
	historyPath string
	lookupNames bool
}

type hostView struct {
	ip string
	results []result
	open []int
	responded bool
}

type scanFinished struct {
	report report
	names map[string]string
}
type clockTick time.Time
type saveFinished struct {
	path string
	err error
}

type dashboard struct {
	ctx context.Context
	cfg dashboardConfig
	progress *atomic.Int64
	active, paused, all, detail, saving bool
	width, height int
	cursor, detailOffset int
	completed int
	last report
	hosts []hostView
	logs []string
	next, now, lastAt time.Time
	notice string
	names map[string]string
	history []historyEntry
	historyView bool
	historyOffset int
	form *settingsForm
}

var (
	brand = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("42"))
	subtle = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	accent = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81"))
	warning = lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	selected = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("24"))
)

func runDashboard(parent context.Context, stdout, stderr io.Writer, cfg dashboardConfig) int {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	m := dashboard{
		ctx: ctx, cfg: cfg, progress: &atomic.Int64{},
		width: 80, height: 24, active: len(cfg.ips)>0, all: cfg.showAll,
		names: map[string]string{},
		now: time.Now(),
	}
	var historyErr error
	m.history,historyErr=loadHistory(cfg.historyPath)
	if historyErr!=nil {m.notice="History unavailable: "+historyErr.Error()}
	if !m.active {
		f:=newForm(cfg,true)
		m.form=&f
	}
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithContext(ctx), tea.WithOutput(stdout))
	if _, err := p.Run(); err != nil {
		if parent.Err() != nil {
			return 130
		}
		fmt.Fprintln(stderr, "Dashboard:", err)
		return 1
	}
	return 0
}

func (m dashboard) scanCmd() tea.Cmd {
	cfg, ctx, progress, names := m.cfg, m.ctx, m.progress, m.names
	return func() tea.Msg {
		start := time.Now()
		r := report{Version:version, Target:cfg.target, Hosts:len(cfg.ips), PortsPerHost:len(cfg.ports), Planned:len(cfg.ips)*len(cfg.ports)}
		results := scanWithProgress(ctx, cfg.ips, cfg.ports, cfg.workers, cfg.timeout, func() {
			progress.Add(1)
		})
		r.ElapsedMS = time.Since(start).Milliseconds()
		r.Cancelled = ctx.Err() != nil
		summarize(&r, results, true)
		if cfg.lookupNames && !r.Cancelled {
			names = resolveNames(ctx,makeHosts(cfg.ips,results),names)
		}
		r.Cancelled=ctx.Err()!=nil
		r.Hostnames=names
		return scanFinished{report:r,names:names}
	}
}

func tick() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(t time.Time) tea.Msg { return clockTick(t) })
}

func (m dashboard) Init() tea.Cmd {
	if m.active {return tea.Batch(m.scanCmd(), tick())}
	return tick()
}

func (m *dashboard) begin() tea.Cmd {
	m.progress.Store(0)
	m.active = true
	m.notice = ""
	return m.scanCmd()
}

func makeHosts(ips []netip.Addr, results []result) []hostView {
	hosts := make([]hostView, len(ips))
	index := make(map[string]int, len(ips))
	for i, ip := range ips {
		index[ip.String()] = i
		hosts[i].ip = ip.String()
	}
	for _, r := range results {
		i, ok := index[r.IP]
		if !ok { continue }
		h := &hosts[i]
		h.results = append(h.results, r)
		if r.Status == "open" {
			h.open = append(h.open, r.Port)
		}
		if r.Status == "open" || r.Status == "refused" {
			h.responded = true
		}
	}
	for i := range hosts {
		sort.Ints(hosts[i].open)
		sort.Slice(hosts[i].results, func(a,b int) bool {
			return hosts[i].results[a].Port < hosts[i].results[b].Port
		})
	}
	return hosts
}

func changes(before, after []hostView) []string {
	old := make(map[string]hostView, len(before))
	for _, h := range before { old[h.ip] = h }
	var out []string
	for _, h := range after {
		b, existed := old[h.ip]
		if h.responded && (!existed || !b.responded) {
			out = append(out, h.ip+" responded")
		} else if existed && b.responded && !h.responded {
			out = append(out, h.ip+" no longer responds to tested ports")
		}
		was := make(map[int]bool, len(b.open))
		is := make(map[int]bool, len(h.open))
		for _, p := range b.open { was[p] = true }
		for _, p := range h.open {
			is[p] = true
			if !was[p] { out = append(out, fmt.Sprintf("%s:%d now open", h.ip,p)) }
		}
		for _, p := range b.open {
			if !is[p] { out = append(out, fmt.Sprintf("%s:%d no longer observed open", h.ip,p)) }
		}
	}
	return out
}

func (m *dashboard) log(message string) {
	m.logs = append(m.logs, time.Now().Format("15:04:05")+"  "+message)
	if len(m.logs) > 100 {
		m.logs = append([]string(nil), m.logs[len(m.logs)-100:]...)
	}
}

func (m dashboard) visible() []hostView {
	if m.all { return m.hosts }
	out := make([]hostView, 0, len(m.hosts))
	for _, h := range m.hosts {
		if h.responded { out = append(out, h) }
	}
	return out
}

func (m dashboard) picked() string {
	rows := m.visible()
	if m.cursor >= 0 && m.cursor < len(rows) { return rows[m.cursor].ip }
	return ""
}

func (m *dashboard) restoreSelection(ip string) {
	rows := m.visible()
	if len(rows) == 0 { m.detail = false }
	for i,h := range rows {
		if h.ip == ip { m.cursor = i; return }
	}
	if m.cursor >= len(rows) { m.cursor = len(rows)-1 }
	if m.cursor < 0 { m.cursor = 0 }
	m.detailOffset = 0
}

func saveReport(r report) tea.Cmd {
	return func() tea.Msg {
		f, err := os.CreateTemp(".", "netscout-"+time.Now().Format("20060102-150405")+"-*.json")
		if err != nil { return saveFinished{err:err} }
		name := f.Name()
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		err = enc.Encode(r)
		closeErr := f.Close()
		if err == nil { err = closeErr }
		if err != nil {
			os.Remove(name)
			return saveFinished{err:err}
		}
		return saveFinished{path:name}
	}
}

func (m dashboard) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
	case clockTick:
		m.now = time.Time(v)
		if m.form==nil && !m.active && !m.paused && !m.now.Before(m.next) {
			cmd := m.begin()
			return m, tea.Batch(cmd, tick())
		}
		return m, tick()
	case scanFinished:
		m.active = false
		if v.report.Cancelled { return m, tea.Quit }
		ip := m.picked()
		newHosts := makeHosts(m.cfg.ips, v.report.Results)
		events:=changes(m.hosts,newHosts)
		m.names=v.names
		for _, e := range events[maxInt(0,len(events)-99):] { m.log(e) }
		m.hosts = newHosts
		m.restoreSelection(ip)
		m.last = v.report
		m.completed++
		m.lastAt = time.Now()
		m.next = m.lastAt.Add(m.cfg.interval)
		summary:=fmt.Sprintf("Scan %d complete: %d open ports",m.completed,m.last.Open)
		m.log(summary)
		now:=time.Now()
		entries:=make([]historyEntry,0,len(events)+1)
		for _,e:=range events {entries=append(entries,historyEntry{Time:now,Target:m.cfg.target,Message:e})}
		entries=append(entries,historyEntry{Time:now,Target:m.cfg.target,Message:summary})
		m.history=keepHistory(m.history,entries...)
		if err:=appendHistory(m.cfg.historyPath,entries);err!=nil {m.notice="History save failed: "+err.Error()}
	case configChecked:
		if m.form==nil {return m,nil}
		m.form.validating=false
		if v.err!=nil {m.form.err=v.err.Error();return m,nil}
		m.cfg=v.cfg
		m.form=nil
		m.hosts=nil
		m.names=map[string]string{}
		m.cursor,m.detailOffset,m.completed=0,0,0
		m.detail,m.paused,m.historyView=false,false,false
		m.last=report{}
		m.logs=nil
		m.log("Settings applied; starting new scan")
		cmd:=m.begin()
		return m,cmd
	case saveFinished:
		m.saving = false
		if v.err != nil {
			m.notice = "Save failed: "+v.err.Error()
		} else {
			m.notice = "Saved "+v.path
		}
		m.log(m.notice)
	case tea.KeyMsg:
		if v.String()=="ctrl+c" {return m,tea.Quit}
		if m.form!=nil {
			f:=m.form
			if f.validating {return m,nil}
			switch v.String(){
			case "esc":
				if !f.ready {return m,tea.Quit}
				m.form=nil
			case "tab","down": f.field=(f.field+1)%len(f.values)
			case "shift+tab","up": f.field=(f.field+len(f.values)-1)%len(f.values)
			case "f2":
				f.choice=(f.choice+1)%len(f.choices)
				f.values[0]=f.choices[f.choice].target
			case "ctrl+u": f.values[f.field]=""
			case "backspace","delete":
				r:=[]rune(f.values[f.field]);if len(r)>0 {f.values[f.field]=string(r[:len(r)-1])}
			case "enter":
				if m.active {f.err="Wait for the current scan to finish, then Enter again";return m,nil}
				f.err="";f.validating=true
				return m,f.validate(m.ctx,m.cfg)
			default:
				if v.Type==tea.KeyRunes && len([]rune(f.values[f.field]))+len(v.Runes)<=8192 {f.values[f.field]+=string(v.Runes)}
				if v.String()==" " && v.Type!=tea.KeyRunes && len(f.values[f.field])<8192 {f.values[f.field]+=" "}
			}
			return m,nil
		}
		if m.historyView {
			switch v.String(){
			case "q":return m,tea.Quit
			case "esc","h":m.historyView=false
			case "up","k":if m.historyOffset>0 {m.historyOffset--}
			case "down","j":if m.historyOffset+1<len(m.history){m.historyOffset++}
			}
			return m,nil
		}
		switch v.String() {
		case "e":
			f:=newForm(m.cfg,false);m.form=&f
		case "h":
			m.historyView=true;m.historyOffset=0
		case "q", "ctrl+c":
			return m, tea.Quit
		case "esc":
			m.detail = false
		case "p", " ":
			m.paused = !m.paused
			if m.paused {
				m.log("Paused; current scan, if any, will finish")
			} else {
				m.log("Monitoring resumed")
				if !m.active { cmd := m.begin(); return m, cmd }
			}
		case "r":
			if !m.active { cmd := m.begin(); return m, cmd }
			m.notice = "A scan is already running"
		case "a":
			ip := m.picked()
			m.all = !m.all
			m.restoreSelection(ip)
		case "s":
			if m.completed == 0 {
				m.notice = "Wait for the first scan to finish"
			} else if !m.saving {
				m.saving = true
				m.notice = "Saving last completed scan..."
				return m, saveReport(m.last)
			}
		case "enter":
			if len(m.visible()) > 0 {
				m.detail = !m.detail
				m.detailOffset = 0
			}
		case "up","k":
			if m.detail {
				if m.detailOffset > 0 { m.detailOffset-- }
			} else if m.cursor > 0 { m.cursor-- }
		case "down","j":
			rows := m.visible()
			if m.detail {
				if m.cursor < len(rows) && m.detailOffset+1 < len(rows[m.cursor].results) { m.detailOffset++ }
			} else if m.cursor+1 < len(rows) { m.cursor++ }
		}
	}
	return m, nil
}

func clipLine(s string, w int) string {
	if w <= 0 { return "" }
	rs := []rune(s)
	if len(rs) <= w { return s }
	if w <= 3 { return string(rs[:w]) }
	return string(rs[:w-3])+"..."
}

func portText(ports []int) string {
	if len(ports) == 0 { return "-" }
	items := make([]string,len(ports))
	for i,p := range ports { items[i] = fmt.Sprint(p) }
	return strings.Join(items,", ")
}

func minInt(a,b int) int { if a<b {return a}; return b }
func maxInt(a,b int) int { if a>b {return a}; return b }
