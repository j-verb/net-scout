package main

import (
	"context"
	"fmt"
	"io"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type dashboardConfig struct {
	target                 string
	ips                    []netip.Addr
	ports                  []int
	workers                int
	timeout, interval      time.Duration
	showAll                bool
	historyPath            string
	lookupNames            bool
	identify               bool
	profile, inventoryPath string
}

type hostView struct {
	ip        string
	results   []result
	open      []int
	responded bool
}

type scanFinished struct {
	report report
	names  map[string]string
	links  map[string]neighborInfo
}

// scanFeed transfers batches from the scanner goroutine to the UI event loop.
// Only the UI mutates the displayed host list; completed reports stay separate.
type scanFeed struct {
	mu      sync.Mutex
	pending []result
	phase   string
}

func (f *scanFeed) add(r result) {
	f.mu.Lock()
	f.pending = append(f.pending, r)
	f.mu.Unlock()
}

func (f *scanFeed) setPhase(phase string) {
	f.mu.Lock()
	f.phase = phase
	f.mu.Unlock()
}

func (f *scanFeed) drain() ([]result, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	batch := f.pending
	f.pending = nil
	return batch, f.phase
}

type clockTick time.Time
type saveFinished struct {
	path string
	err  error
}

type dashboard struct {
	ctx                                 context.Context
	cfg                                 dashboardConfig
	progress                            *atomic.Int64
	feed                                *scanFeed
	liveHosts                           []hostView
	liveIndex                           map[string]int
	liveOpen, liveCompleted             int
	livePhase, preferredIP              string
	scanStarted                         time.Time
	active, paused, all, detail, saving bool
	width, height                       int
	cursor, detailOffset                int
	completed                           int
	last                                report
	hosts                               []hostView
	logs                                []string
	next, now, lastAt                   time.Time
	notice                              string
	names                               map[string]string
	history                             []historyEntry
	historyView                         bool
	historyOffset                       int
	form                                *settingsForm
	inventory                           deviceStore
	inventoryView                       bool
	invCursor                           int
	invEdit                             *deviceEdit
	links                               map[string]neighborInfo
	flagged                             map[string]bool
	alertCount                          int
}

var (
	brand    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("42"))
	subtle   = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	accent   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("81"))
	warning  = lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	selected = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("24"))
)

func runDashboard(parent context.Context, stdout, stderr io.Writer, cfg dashboardConfig) int {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	m := dashboard{
		ctx: ctx, cfg: cfg, progress: &atomic.Int64{},
		width: 80, height: 24, active: len(cfg.ips) > 0, all: cfg.showAll,
		names: map[string]string{},
		now:   time.Now(),
	}
	var historyErr error
	m.history, historyErr = loadHistory(cfg.historyPath)
	var invErr error
	m.inventory, invErr = loadInventory(cfg.inventoryPath)
	if invErr != nil {
		m.notice = "Inventory unavailable; disk writes disabled: " + invErr.Error()
		m.cfg.inventoryPath = ""
	}
	if historyErr != nil {
		m.notice = "History unavailable: " + historyErr.Error()
	}
	if m.inventory == nil {
		m.inventory = deviceStore{}
	}
	if m.active {
		m.resetLive()
	} else {
		f := newForm(cfg, true)
		m.form = &f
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
	cfg, ctx, progress, names, feed := m.cfg, m.ctx, m.progress, m.names, m.feed
	return func() tea.Msg {
		start := time.Now()
		r := report{Version: version, Target: cfg.target, Hosts: len(cfg.ips), PortsPerHost: len(cfg.ports), Planned: len(cfg.ips) * len(cfg.ports)}
		results := scanWithProgress(ctx, cfg.ips, cfg.ports, cfg.workers, cfg.timeout, func(r result) {
			if feed != nil {
				feed.add(r)
			}
			progress.Add(1)
		})
		r.TCPScanMS = time.Since(start).Milliseconds()
		r.Cancelled = ctx.Err() != nil
		if cfg.identify && !r.Cancelled {
			if feed != nil {
				feed.setPhase("Protocol checks")
			}
			r.ServiceChecks = identifyOpenServices(ctx, results)
		}
		summarize(&r, results, true)
		if cfg.lookupNames && ctx.Err() == nil {
			if feed != nil {
				feed.setPhase("DNS lookup")
			}
			names = resolveNames(ctx, makeHosts(cfg.ips, results), names)
		}
		var links map[string]neighborInfo
		if ctx.Err() == nil {
			if feed != nil {
				feed.setPhase("MAC/vendor lookup")
			}
			links = neighbors()
		}
		r.Cancelled = ctx.Err() != nil
		r.Hostnames = names
		r.ElapsedMS = time.Since(start).Milliseconds()
		return scanFinished{report: r, names: names, links: links}
	}
}

func tick() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(t time.Time) tea.Msg { return clockTick(t) })
}

func (m dashboard) Init() tea.Cmd {
	if m.active {
		return tea.Batch(m.scanCmd(), tick())
	}
	return tick()
}

func (m *dashboard) resetLive() {
	m.preferredIP = m.picked()
	m.feed = &scanFeed{phase: "TCP checks"}
	m.liveHosts = makeHosts(m.cfg.ips, nil)
	m.liveIndex = make(map[string]int, len(m.liveHosts))
	for i, h := range m.liveHosts {
		m.liveIndex[h.ip] = i
	}
	m.liveOpen, m.liveCompleted = 0, 0
	m.livePhase = "TCP checks"
	m.scanStarted = time.Now()
	m.now = m.scanStarted
	m.progress.Store(0)
	m.cursor, m.detailOffset = 0, 0
}

func (m *dashboard) begin() tea.Cmd {
	m.resetLive()
	m.active = true
	m.notice = ""
	return m.scanCmd()
}

func (m dashboard) displayHosts() []hostView {
	if m.active && m.feed != nil {
		return m.liveHosts
	}
	return m.hosts
}

// Tick updates coalesce probe results instead of rendering once per connection.
func (m *dashboard) applyLive() {
	if !m.active || m.feed == nil {
		return
	}
	batch, phase := m.feed.drain()
	m.livePhase = phase
	if len(batch) == 0 {
		return
	}
	ip := m.picked()
	if m.preferredIP != "" {
		ip = m.preferredIP
	}
	touched := make(map[int]bool)
	for _, r := range batch {
		i, ok := m.liveIndex[r.IP]
		if !ok {
			continue
		}
		h := &m.liveHosts[i]
		h.results = append(h.results, r)
		if r.Status == "open" {
			h.open = append(h.open, r.Port)
			m.liveOpen++
		}
		if r.Status == "open" || r.Status == "refused" {
			h.responded = true
		}
		m.liveCompleted++
		touched[i] = true
	}
	for i := range touched {
		h := &m.liveHosts[i]
		sort.Ints(h.open)
		sort.Slice(h.results, func(a, b int) bool { return h.results[a].Port < h.results[b].Port })
	}
	m.restoreSelection(ip)
	if m.picked() == m.preferredIP {
		m.preferredIP = ""
	}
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
		if !ok {
			continue
		}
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
		sort.Slice(hosts[i].results, func(a, b int) bool {
			return hosts[i].results[a].Port < hosts[i].results[b].Port
		})
	}
	return hosts
}

func changes(before, after []hostView) []string {
	old := make(map[string]hostView, len(before))
	for _, h := range before {
		old[h.ip] = h
	}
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
		for _, p := range b.open {
			was[p] = true
		}
		for _, p := range h.open {
			is[p] = true
			if !was[p] {
				out = append(out, fmt.Sprintf("%s:%d now open", h.ip, p))
			}
		}
		for _, p := range b.open {
			if !is[p] {
				out = append(out, fmt.Sprintf("%s:%d no longer observed open", h.ip, p))
			}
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
	hosts := m.displayHosts()
	if m.all {
		return hosts
	}
	out := make([]hostView, 0, len(hosts))
	for _, h := range hosts {
		if h.responded {
			out = append(out, h)
		}
	}
	return out
}

func (m dashboard) picked() string {
	rows := m.visible()
	if m.cursor >= 0 && m.cursor < len(rows) {
		return rows[m.cursor].ip
	}
	return ""
}

func (m *dashboard) restoreSelection(ip string) {
	rows := m.visible()
	if len(rows) == 0 {
		m.detail = false
	}
	for i, h := range rows {
		if h.ip == ip {
			m.cursor = i
			return
		}
	}
	if m.cursor >= len(rows) {
		m.cursor = len(rows) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	m.detailOffset = 0
}

func (m dashboard) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
	case clockTick:
		m.now = time.Time(v)
		m.applyLive()
		if m.form == nil && !m.active && !m.paused && !m.now.Before(m.next) {
			cmd := m.begin()
			return m, tea.Batch(cmd, tick())
		}
		return m, tick()
	case scanFinished:
		ip := m.picked()
		if m.preferredIP != "" {
			ip = m.preferredIP
		}
		m.active = false
		m.feed, m.liveHosts, m.liveIndex = nil, nil, nil
		m.preferredIP = ""
		if v.report.Cancelled {
			return m, tea.Quit
		}
		newHosts := makeHosts(m.cfg.ips, v.report.Results)
		events := changes(m.hosts, newHosts)
		m.names = v.names
		m.links = v.links
		if m.inventory == nil {
			m.inventory = deviceStore{}
		}
		alerts, flagged := inventoryUpdate(m.inventory, m.cfg.target, newHosts, v.names, v.links, time.Now())
		m.flagged, m.alertCount = flagged, len(alerts)
		events = append(events, alerts...)
		if err := saveInventory(m.cfg.inventoryPath, m.inventory); err != nil {
			m.notice = "Inventory save failed: " + err.Error()
		}
		v.report.Devices = inventorySnapshot(m.inventory, m.cfg.target, newHosts)
		for _, e := range events[maxInt(0, len(events)-99):] {
			m.log(e)
		}
		m.hosts = newHosts
		m.restoreSelection(ip)
		m.last = v.report
		m.completed++
		m.lastAt = time.Now()
		m.next = m.lastAt.Add(m.cfg.interval)
		summary := fmt.Sprintf("Scan %d complete: %d open ports", m.completed, m.last.Open)
		m.log(summary)
		now := time.Now()
		entries := make([]historyEntry, 0, len(events)+1)
		for _, e := range events {
			entries = append(entries, historyEntry{Time: now, Target: m.cfg.target, Message: e})
		}
		entries = append(entries, historyEntry{Time: now, Target: m.cfg.target, Message: summary})
		m.history = keepHistory(m.history, entries...)
		if err := appendHistory(m.cfg.historyPath, entries); err != nil {
			m.notice = "History save failed: " + err.Error()
		}
	case configChecked:
		if m.form == nil {
			return m, nil
		}
		m.form.validating = false
		if v.err != nil {
			m.form.err = v.err.Error()
			return m, nil
		}
		m.cfg = v.cfg
		m.form = nil
		m.hosts = nil
		m.names = map[string]string{}
		m.cursor, m.detailOffset, m.completed = 0, 0, 0
		m.detail, m.paused, m.historyView = false, false, false
		m.last = report{}
		m.flagged = nil
		m.alertCount = 0
		m.links = nil
		m.logs = nil
		m.log("Settings applied; starting new scan")
		cmd := m.begin()
		return m, cmd
	case saveFinished:
		m.saving = false
		if v.err != nil {
			m.notice = "Save failed: " + v.err.Error()
		} else {
			m.notice = "Saved " + v.path
		}
		m.log(m.notice)
	case tea.KeyMsg:
		if v.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.form != nil {
			f := m.form
			if f.validating {
				return m, nil
			}
			switch v.String() {
			case "esc":
				if !f.ready {
					return m, tea.Quit
				}
				m.form = nil
			case "tab", "down":
				f.field = (f.field + 1) % len(f.values)
			case "shift+tab", "up":
				f.field = (f.field + len(f.values) - 1) % len(f.values)
			case "f3":
				f.cycleProfile()
			case "f4":
				f.identify = !f.identify
				f.profile = "custom"
			case "f2":
				f.choice = (f.choice + 1) % len(f.choices)
				f.values[0] = f.choices[f.choice].target
			case "ctrl+u":
				f.values[f.field] = ""
				if f.field > 0 {
					f.profile = "custom"
				}
			case "backspace", "delete":
				r := []rune(f.values[f.field])
				if len(r) > 0 {
					f.values[f.field] = string(r[:len(r)-1])
					if f.field > 0 {
						f.profile = "custom"
					}
				}
			case "enter":
				if m.active {
					f.err = "Wait for the current scan to finish, then Enter again"
					return m, nil
				}
				f.err = ""
				f.validating = true
				return m, f.validate(m.ctx, m.cfg)
			default:
				if v.Type == tea.KeyRunes && len([]rune(f.values[f.field]))+len(v.Runes) <= 8192 {
					f.values[f.field] += string(v.Runes)
					if f.field > 0 {
						f.profile = "custom"
					}
				}
				if v.String() == " " && v.Type != tea.KeyRunes && len(f.values[f.field]) < 8192 {
					f.values[f.field] += " "
				}
			}
			return m, nil
		}
		if m.invEdit != nil {
			e := m.invEdit
			switch v.String() {
			case "esc":
				m.invEdit = nil
			case "tab", "down":
				e.field = (e.field + 1) % 3
			case "shift+tab", "up":
				e.field = (e.field + 2) % 3
			case "ctrl+u":
				e.values[e.field] = ""
			case "backspace", "delete":
				r := []rune(e.values[e.field])
				if len(r) > 0 {
					e.values[e.field] = string(r[:len(r)-1])
				}
			case "enter":
				if err := m.applyDeviceEdit(); err != nil {
					e.err = err.Error()
				} else {
					m.invEdit = nil
				}
			default:
				if v.Type == tea.KeyRunes && len([]rune(e.values[e.field]))+len(v.Runes) <= 1024 {
					e.values[e.field] += string(v.Runes)
				}
				if v.String() == " " && v.Type != tea.KeyRunes {
					e.values[e.field] += " "
				}
			}
			return m, nil
		}
		if m.inventoryView {
			keys := inventoryKeys(m.inventory)
			switch v.String() {
			case "q":
				return m, tea.Quit
			case "esc", "i":
				m.inventoryView = false
			case "up", "k":
				if m.invCursor > 0 {
					m.invCursor--
				}
			case "down", "j":
				if m.invCursor+1 < len(keys) {
					m.invCursor++
				}
			case "enter":
				if m.invCursor < len(keys) {
					m.startDeviceEdit(keys[m.invCursor])
				}
			}
			return m, nil
		}
		if m.historyView {
			switch v.String() {
			case "q":
				return m, tea.Quit
			case "esc", "h":
				m.historyView = false
			case "up", "k":
				if m.historyOffset > 0 {
					m.historyOffset--
				}
			case "down", "j":
				if m.historyOffset+1 < len(m.history) {
					m.historyOffset++
				}
			}
			return m, nil
		}
		switch v.String() {
		case "i":
			m.inventoryView = true
			m.invCursor = 0
		case "n":
			if ip := m.picked(); ip != "" {
				m.startDeviceEdit(deviceKey(m.cfg.target, ip))
			}
		case "e":
			f := newForm(m.cfg, false)
			m.form = &f
		case "h":
			m.historyView = true
			m.historyOffset = 0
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
				if !m.active {
					cmd := m.begin()
					return m, cmd
				}
			}
		case "r":
			if !m.active {
				cmd := m.begin()
				return m, cmd
			}
			m.notice = "A scan is already running"
		case "a":
			m.preferredIP = ""
			ip := m.picked()
			m.all = !m.all
			m.restoreSelection(ip)
		case "s", "c", "b":
			if m.completed == 0 {
				m.notice = "Wait for the first scan to finish"
			} else if !m.saving {
				m.saving = true
				m.notice = "Saving last completed scan..."
				format := "json"
				if v.String() == "c" {
					format = "csv"
				}
				if v.String() == "b" {
					format = "html"
				}
				r := m.last
				r.Devices = inventorySnapshot(m.inventory, m.cfg.target, m.hosts)
				return m, saveFormat(r, format)
			}
		case "enter":
			m.preferredIP = ""
			if len(m.visible()) > 0 {
				m.detail = !m.detail
				m.detailOffset = 0
			}
		case "up", "k":
			m.preferredIP = ""
			if m.detail {
				if m.detailOffset > 0 {
					m.detailOffset--
				}
			} else if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			m.preferredIP = ""
			rows := m.visible()
			if m.detail {
				if m.cursor < len(rows) && m.detailOffset+1 < len(rows[m.cursor].results) {
					m.detailOffset++
				}
			} else if m.cursor+1 < len(rows) {
				m.cursor++
			}
		}
	}
	return m, nil
}

func clipLine(s string, w int) string {
	if w <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= w {
		return s
	}
	if w <= 3 {
		return string(rs[:w])
	}
	return string(rs[:w-3]) + "..."
}

func portText(ports []int) string {
	if len(ports) == 0 {
		return "-"
	}
	items := make([]string, len(ports))
	for i, p := range ports {
		items[i] = fmt.Sprint(p)
	}
	return strings.Join(items, ", ")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
