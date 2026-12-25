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
}

type hostView struct {
	ip string
	results []result
	open []int
	responded bool
}

type scanFinished struct {
	report report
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
		width: 80, height: 24, active: true, all: cfg.showAll,
		now: time.Now(),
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
	cfg, ctx, progress := m.cfg, m.ctx, m.progress
	return func() tea.Msg {
		start := time.Now()
		r := report{Version:version, Target:cfg.target, Hosts:len(cfg.ips), PortsPerHost:len(cfg.ports), Planned:len(cfg.ips)*len(cfg.ports)}
		results := scanWithProgress(ctx, cfg.ips, cfg.ports, cfg.workers, cfg.timeout, func() {
			progress.Add(1)
		})
		r.ElapsedMS = time.Since(start).Milliseconds()
		r.Cancelled = ctx.Err() != nil
		summarize(&r, results, true)
		return scanFinished{report:r}
	}
}

func tick() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(t time.Time) tea.Msg { return clockTick(t) })
}

func (m dashboard) Init() tea.Cmd {
	return tea.Batch(m.scanCmd(), tick())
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
		if !m.active && !m.paused && !m.now.Before(m.next) {
			cmd := m.begin()
			return m, tea.Batch(cmd, tick())
		}
		return m, tick()
	case scanFinished:
		m.active = false
		if v.report.Cancelled { return m, tea.Quit }
		ip := m.picked()
		newHosts := makeHosts(m.cfg.ips, v.report.Results)
		for _, e := range changes(m.hosts,newHosts) { m.log(e) }
		m.hosts = newHosts
		m.restoreSelection(ip)
		m.last = v.report
		m.completed++
		m.lastAt = time.Now()
		m.next = m.lastAt.Add(m.cfg.interval)
		m.log(fmt.Sprintf("Scan %d complete: %d open ports",m.completed,m.last.Open))
	case saveFinished:
		m.saving = false
		if v.err != nil {
			m.notice = "Save failed: "+v.err.Error()
		} else {
			m.notice = "Saved "+v.path
		}
		m.log(m.notice)
	case tea.KeyMsg:
		switch v.String() {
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

func (m dashboard) View() string {
	w,h := m.width,m.height
	if w < 40 || h < 13 {
		return "NetScout — enlarge terminal (40x13 minimum).\nQ: quit"
	}
	w = minInt(w-1,120)
	var lines []string
	line := func(s string) { lines = append(lines,clipLine(s,w)) }
	styleLine := func(style lipgloss.Style, s string) { lines = append(lines,style.Render(clipLine(s,w))) }
	rule := func() { styleLine(subtle,strings.Repeat("─",w)) }
	detected := 0
	for _, host := range m.hosts { if host.responded { detected++ } }
	state := "WAITING"
	if m.active { state = "SCANNING" }
	if m.paused && m.active { state = "PAUSING AFTER SCAN" } else if m.paused { state = "PAUSED" }
	styleLine(brand,fmt.Sprintf("NETSCOUT  /  v%s  ·  %s",version,state))
	line(fmt.Sprintf("%s  |  %d ports/host  |  refresh %s",m.cfg.target,len(m.cfg.ports),m.cfg.interval))
	rule()
	styleLine(accent,fmt.Sprintf("RESPONDING %d/%d   OPEN %d   SCANS %d",detected,len(m.cfg.ips),m.last.Open,m.completed))
	planned := len(m.cfg.ips)*len(m.cfg.ports)
	if m.active {
		done := int(m.progress.Load())
		barWidth := minInt(18,w-24)
		fill := done*barWidth/planned
		if fill > barWidth { fill = barWidth }
		line(fmt.Sprintf("[%s%s] %d/%d",strings.Repeat("=",fill),strings.Repeat("-",barWidth-fill),done,planned))
	} else if m.paused {
		line("Paused — P to resume, R to scan once")
	} else {
		remaining := m.next.Sub(m.now).Round(time.Second)
		if remaining < 0 { remaining = 0 }
		line(fmt.Sprintf("Next scan in %s  |  last: %.1fs",remaining,float64(m.last.ElapsedMS)/1000))
	}
	rule()

	rows := m.visible()
	if m.detail && m.cursor < len(rows) {
		host := rows[m.cursor]
		styleLine(accent,"HOST DETAILS  /  "+host.ip)
		line(fmt.Sprintf("TCP ports tested: %d  |  Open: %d",len(host.results),len(host.open)))
		styleLine(subtle,fmt.Sprintf("%-7s %-14s %-12s %s","PORT","STATUS","SERVICE*","TIME"))
		limit := h-len(lines)-5
		if limit < 1 { limit=1 }
		start := minInt(m.detailOffset,maxInt(0,len(host.results)-limit))
		for _,r := range host.results[start:minInt(len(host.results),start+limit)] {
			label := r.ServiceHint
			if label == "" { label = "-" }
			row := fmt.Sprintf("%-7d %-14s %-12s %dms",r.Port,r.Status,label,r.DurationMS)
			if r.Status == "open" { styleLine(brand,row) } else { line(row) }
		}
		line("* Port-based service hints, not verified.")
	} else {
		filter := "RESPONDING HOSTS"
		if m.all { filter = "ALL TARGETS" }
		styleLine(accent,fmt.Sprintf("%s  (%d)",filter,len(rows)))
		ipWidth := 19
		if w >= 88 { ipWidth = 40 }
		styleLine(subtle,fmt.Sprintf("  %-*s %-12s %s",ipWidth,"ADDRESS","TCP STATE","OPEN PORTS"))
		logBudget := 4
		if h < 20 { logBudget = 2 }
		limit := maxInt(1,h-len(lines)-logBudget-4)
		start := 0
		if m.cursor >= limit { start = m.cursor-limit+1 }
		if len(rows)==0 {
			if m.completed==0 { line("Waiting for first scan...") } else { line("No responding hosts; press A to see all targets.") }
		}
		for i:=start; i<minInt(len(rows),start+limit); i++ {
			host := rows[i]
			status := "unconfirmed"
			if host.responded { status = "responding" }
			prefix := "  "
			if i==m.cursor { prefix = "> " }
			row := fmt.Sprintf("%s%-*s %-12s %s",prefix,ipWidth,clipLine(host.ip,ipWidth),status,portText(host.open))
			if i==m.cursor { styleLine(selected,row) } else { line(row) }
		}
		if len(rows)>limit { styleLine(subtle,fmt.Sprintf("Showing %d-%d of %d",start+1,minInt(len(rows),start+limit),len(rows))) }
		rule()
		styleLine(accent,"ACTIVITY")
		for _,event := range m.logs[maxInt(0,len(m.logs)-logBudget+1):] { styleLine(subtle,event) }
	}
	rule()
	if m.notice!="" && len(lines)<h-2 { styleLine(warning,m.notice) }
	if w>=80 {
		styleLine(subtle,"↑↓/JK Move · Enter Detail · Esc Back · P Pause · R Rescan · A All · S Save · Q Quit")
	} else {
		styleLine(subtle,"↑↓/JK Move  Enter Detail  Esc Back  P Pause")
		styleLine(subtle,"R Rescan  A All  S Save  Q Quit")
	}
	// Reserve the last line so the terminal renderer does not scroll.
	if len(lines)>h-1 {
		footer := 1
		if w<80 { footer=2 }
		lines = append(append([]string(nil),lines[:h-1-footer]...),lines[len(lines)-footer:]...)
	}
	return strings.Join(lines,"\n")
}

func minInt(a,b int) int { if a<b {return a}; return b }
func maxInt(a,b int) int { if a>b {return a}; return b }
