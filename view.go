package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

var edge = lipgloss.Color("240")

func panel(title string, body []string, w, h int, focused bool) string {
	if w < 4 || h < 3 {
		return ""
	}
	color := edge
	if focused {
		color = lipgloss.Color("81")
	}
	lines := []string{accent.Render(clipLine(title, w-2))}
	// Body strings have already been clipped before applying color.
	lines = append(lines, body...)
	if len(lines) > h-2 {
		lines = lines[:h-2]
	}
	style := lipgloss.NewStyle().Width(w - 2).Height(h - 2).Border(lipgloss.RoundedBorder()).BorderForeground(color)
	return style.Render(strings.Join(lines, "\n"))
}
func addStyled(lines *[]string, style lipgloss.Style, s string, w int) {
	*lines = append(*lines, style.Render(clipLine(cleanText(s), w)))
}
func addPlain(lines *[]string, s string, w int) {
	*lines = append(*lines, clipLine(cleanText(s), w))
}

func (m dashboard) View() string {
	w, h := minInt(m.width-1, 150), m.height-1
	if w < 40 || h < 16 {
		return "NetScout — enlarge terminal (41x17 minimum).\nCtrl+C: quit"
	}
	if m.form != nil {
		return m.settingsView(w, h)
	}
	if m.invEdit != nil {
		return m.deviceEditScreen(w, h)
	}
	if m.inventoryView {
		return m.inventoryScreen(w, h)
	}
	if m.historyView {
		return m.historyScreen(w, h)
	}
	if m.detail && (w < 90 || h < 23) {
		return panel("HOST DETAILS", m.detailRows(m.visible(), w-2, h-5), w, h-2, true) + "\n" + subtle.Render(clipLine("↑↓ Ports  Esc Back  N Edit device  Q Quit", w))
	}
	var top []string
	responding := 0
	for _, host := range m.displayHosts() {
		if host.responded {
			responding++
		}
	}
	state := "WAITING"
	if m.active {
		state = "SCANNING"
	}
	if m.paused && m.active {
		state = "PAUSING"
	} else if m.paused {
		state = "PAUSED"
	}
	addStyled(&top, brand, fmt.Sprintf("NETSCOUT  /  %s  ·  %s", version, state), w)
	addPlain(&top, fmt.Sprintf("%s  |  %d ports/host  |  every %s after completion", m.cfg.target, len(m.cfg.ports), m.cfg.interval), w)
	open := m.last.Open
	label := "RESPONDING"
	if m.active && m.feed != nil {
		open = m.liveOpen
		label = "LIVE RESPONDING"
	}
	addStyled(&top, accent, fmt.Sprintf("%s %d/%d   OPEN %d   SCANS %d   NEW ALERTS %d", label, responding, len(m.cfg.ips), open, m.completed, m.alertCount), w)
	if m.active {
		planned := len(m.cfg.ips) * len(m.cfg.ports)
		done := int(m.progress.Load())
		if m.feed != nil {
			done = m.liveCompleted
		}
		barWidth := minInt(24, w-24)
		fill := 0
		if planned > 0 {
			fill = minInt(barWidth, done*barWidth/planned)
		}
		status := fmt.Sprintf("[%s%s] %d/%d", strings.Repeat("=", fill), strings.Repeat("-", barWidth-fill), done, planned)
		if m.feed != nil {
			elapsed := m.now.Sub(m.scanStarted).Round(time.Second)
			if elapsed < 0 {
				elapsed = 0
			}
			status += fmt.Sprintf(" · %s · %s", m.livePhase, elapsed)
		}
		addPlain(&top, status, w)
	} else if m.paused {
		addPlain(&top, "Paused — P to resume, R to scan once", w)
	} else {
		remaining := m.next.Sub(m.now).Round(time.Second)
		if remaining < 0 {
			remaining = 0
		}
		addPlain(&top, fmt.Sprintf("Next scan in %s  |  last scan %.1fs total", remaining, float64(m.last.ElapsedMS)/1000), w)
	}
	footer := []string{}
	addStyled(&footer, subtle, "↑↓ Move  Enter Details  Esc Back  P Pause  R Rescan  A All", w)
	addStyled(&footer, subtle, "E Settings  H History  I Inventory  N Name", w)
	addStyled(&footer, subtle, "S JSON  C CSV  B HTML  Q Quit", w)
	logHeight := 4
	if h >= 25 {
		logHeight = 6
	}
	mainHeight := h - len(top) - len(footer) - logHeight
	if mainHeight < 5 {
		mainHeight = 5
		logHeight = h - len(top) - len(footer) - mainHeight
	}
	rows := m.visible()
	var center string
	if w >= 90 {
		leftW := w * 48 / 100
		rightW := w - leftW
		center = lipgloss.JoinHorizontal(lipgloss.Top,
			panel(m.hostTitle(rows), m.hostRows(rows, leftW-2, mainHeight-3), leftW, mainHeight, !m.detail),
			panel("HOST DETAILS  ·  Enter to focus", m.detailRows(rows, rightW-2, mainHeight-3), rightW, mainHeight, m.detail))
	} else if m.detail {
		center = panel("HOST DETAILS  ·  Esc to return", m.detailRows(rows, w-2, mainHeight-3), w, mainHeight, true)
	} else {
		center = panel(m.hostTitle(rows), m.hostRows(rows, w-2, mainHeight-3), w, mainHeight, true)
	}
	var logLines []string
	if m.notice != "" {
		addStyled(&logLines, warning, m.notice, w-2)
	}
	free := maxInt(0, logHeight-3-len(logLines))
	for _, event := range m.logs[maxInt(0, len(m.logs)-free):] {
		if strings.Contains(event, "ALERT ") {
			addStyled(&logLines, warning, event, w-2)
		} else {
			addStyled(&logLines, subtle, event, w-2)
		}
	}
	logPanel := panel("ACTIVITY  ·  H for saved history", logLines, w, logHeight, false)
	return strings.Join(top, "\n") + "\n" + center + "\n" + logPanel + "\n" + strings.Join(footer, "\n")
}

func (m dashboard) hostTitle(rows []hostView) string {
	if m.all {
		return fmt.Sprintf("ALL TARGETS  %d", len(rows))
	}
	return fmt.Sprintf("RESPONDING HOSTS  %d", len(rows))
}

func (m dashboard) hostRows(rows []hostView, w, capacity int) []string {
	var lines []string
	if len(rows) == 0 {
		if m.active {
			addPlain(&lines, "Waiting for TCP responses...", w)
		} else {
			addPlain(&lines, "No TCP responses; press A for all targets.", w)
		}
		return lines
	}
	ipWidth := minInt(19, maxInt(12, w/2))
	addStyled(&lines, subtle, fmt.Sprintf("  %-*s %5s  %s", ipWidth, "ADDRESS", "OPEN", "DEVICE / PTR"), w)
	limit := maxInt(1, capacity-2)
	start := maxInt(0, m.cursor-limit+1)
	for i := start; i < minInt(len(rows), start+limit); i++ {
		host := rows[i]
		name := m.names[host.ip]
		if d, ok := m.inventory[deviceKey(m.cfg.target, host.ip)]; ok && d.Name != "" {
			name = d.Name
		}
		if name == "" {
			name = "-"
		}
		if !host.responded {
			name = "unconfirmed"
			if m.active && len(host.results) < len(m.cfg.ports) {
				name = "pending"
			}
		}
		prefix := "  "
		if m.flagged[host.ip] {
			prefix = "! "
		}
		if i == m.cursor {
			if m.flagged[host.ip] {
				prefix = ">!"
			} else {
				prefix = "> "
			}
		}
		row := fmt.Sprintf("%s%-*s %5d  %s", prefix, ipWidth, clipLine(host.ip, ipWidth), len(host.open), name)
		if i == m.cursor {
			addStyled(&lines, selected, row, w)
		} else if m.flagged[host.ip] {
			addStyled(&lines, warning, row, w)
		} else {
			addPlain(&lines, row, w)
		}
	}
	if len(rows) > limit {
		addStyled(&lines, subtle, fmt.Sprintf("%d–%d of %d", start+1, minInt(len(rows), start+limit), len(rows)), w)
	}
	return lines
}

func (m dashboard) detailRows(rows []hostView, w, capacity int) []string {
	var lines []string
	if m.cursor >= len(rows) {
		addPlain(&lines, "Select a responding host.", w)
		return lines
	}
	host := rows[m.cursor]
	d := m.inventory[deviceKey(m.cfg.target, host.ip)]
	title := host.ip
	if d.Name != "" {
		title += "  ·  " + d.Name
	}
	addStyled(&lines, brand, title, w)
	name := m.names[host.ip]
	if name == "" {
		name = "not resolved"
	}
	addPlain(&lines, "PTR: "+name, w)
	link := m.links[host.ip]
	if link.MAC == "" && d.MAC != "" {
		link = neighborInfo{MAC: d.MAC, Vendor: d.Vendor + " (last seen)"}
	}
	if link.MAC != "" {
		addPlain(&lines, "MAC: "+link.MAC+"  "+link.Vendor, w)
	}
	if len(d.Expected) > 0 {
		addPlain(&lines, "Expected: "+portText(d.Expected), w)
	}
	state := "unconfirmed"
	if m.active && len(host.results) < len(m.cfg.ports) {
		state = "pending"
	}
	if host.responded {
		state = "responding"
	}
	addPlain(&lines, fmt.Sprintf("%s  |  %d open of %d", state, len(host.open), len(host.results)), w)
	addStyled(&lines, subtle, fmt.Sprintf("%-6s %-13s %s", "PORT", "STATUS", "OBSERVED / HINT"), w)
	limit := maxInt(0, capacity-len(lines))
	start := minInt(m.detailOffset, maxInt(0, len(host.results)-limit))
	for _, r := range host.results[start:minInt(len(host.results), start+limit)] {
		hint := r.ServiceHint
		if r.ObservedService != "" {
			hint = r.ObservedService
		} else if hint != "" {
			hint += "*"
		}
		if hint == "" {
			hint = "-"
		}
		row := fmt.Sprintf("%-6d %-13s %s", r.Port, r.Status, hint)
		if r.Status == "open" && len(d.Expected) > 0 && !containsPort(d.Expected, r.Port) {
			addStyled(&lines, warning, row+" !", w)
		} else if r.Status == "open" {
			addStyled(&lines, brand, row, w)
		} else {
			addPlain(&lines, row, w)
		}
	}
	return lines
}

func (m dashboard) settingsView(w, h int) string {
	f := m.form
	var lines []string
	addPlain(&lines, "Select an authorized network before starting.", w-2)
	addStyled(&lines, subtle, "Tab fields · Ctrl+U clear · F2 subnet · F3 profile · F4 checks", w-2)
	for i, label := range fieldNames {
		prefix := "  "
		if i == f.field {
			prefix = "> "
		}
		value := f.values[i]
		available := maxInt(4, w-25)
		r := []rune(value)
		if i == f.field && len(r) > available {
			value = "…" + string(r[len(r)-available+1:])
		}
		row := fmt.Sprintf("%s%-17s %s", prefix, label, value)
		if i == f.field {
			addStyled(&lines, selected, row+"▏", w-2)
		} else {
			addPlain(&lines, row, w-2)
		}
	}
	if len(f.choices) > 0 {
		c := f.choices[f.choice]
		addStyled(&lines, subtle, "Local suggestion: "+c.target+"  ("+c.label+")", w-2)
	}
	checks := "OFF"
	if f.identify {
		checks = "ON"
	}
	addStyled(&lines, accent, "Profile: "+f.profile+"  ·  Protocol checks: "+checks, w-2)
	addPlain(&lines, "Larger networks are auto-limited to local /24.", w-2)
	if f.err != "" {
		lines = append([]string{warning.Render(clipLine(cleanText(f.err), w-2))}, lines...)
	}
	if f.validating {
		addStyled(&lines, accent, "Validating target...", w-2)
	}
	if m.active {
		addStyled(&lines, subtle, "Current scan finishes before new settings can apply.", w-2)
	}
	return panel("NETSCOUT  /  SCAN SETTINGS", lines, w, h-2, true) + "\n" + subtle.Render(clipLine("Enter Apply & start  ·  Esc Back/quit  ·  Ctrl+C Quit", w))
}

func (m dashboard) historyScreen(w, h int) string {
	var body []string
	path := m.cfg.historyPath
	if path == "" {
		path = "disabled (session only)"
	}
	addStyled(&body, subtle, "File: "+path, w-2)
	addPlain(&body, fmt.Sprintf("Most recent %d loaded events; complete history stays in the file.", len(m.history)), w-2)
	if len(m.history) == 0 {
		addPlain(&body, "No recorded events yet.", w-2)
	}
	limit := maxInt(1, h-8)
	start := minInt(m.historyOffset, maxInt(0, len(m.history)-limit))
	for i := start; i < minInt(len(m.history), start+limit); i++ {
		e := m.history[len(m.history)-1-i]
		if strings.HasPrefix(e.Message, "ALERT ") {
			addStyled(&body, warning, e.Time.Local().Format("01-02 15:04:05")+"  "+e.Target+"  "+e.Message, w-2)
		} else {
			addPlain(&body, e.Time.Local().Format("01-02 15:04:05")+"  "+e.Target+"  "+e.Message, w-2)
		}
	}
	return panel("NETWORK HISTORY  /  newest first", body, w, h-2, true) + "\n" + subtle.Render(clipLine("↑↓ Scroll  ·  H/Esc Back  ·  Q Quit", w))
}

func (m dashboard) inventoryScreen(w, h int) string {
	var body []string
	keys := inventoryKeys(m.inventory)
	addPlain(&body, fmt.Sprintf("%d known devices · persistent by target and IP", len(keys)), w-2)
	if len(keys) == 0 {
		addPlain(&body, "No responding devices inventoried yet.", w-2)
	}
	limit := maxInt(1, h-7)
	start := maxInt(0, m.invCursor-limit+1)
	for i := start; i < minInt(len(keys), start+limit); i++ {
		d := m.inventory[keys[i]]
		name := d.Name
		if name == "" {
			name = d.PTR
		}
		if name == "" {
			name = "unnamed"
		}
		row := fmt.Sprintf("%-16s %-18s %s · %s", d.IP, clipLine(name, 18), d.MAC, d.Target)
		if i == m.invCursor {
			addStyled(&body, selected, "> "+row, w-2)
		} else {
			addPlain(&body, "  "+row, w-2)
		}
	}
	if m.notice != "" {
		addStyled(&body, warning, m.notice, w-2)
	}
	return panel("DEVICE INVENTORY", body, w, h-2, true) + "\n" + subtle.Render(clipLine("↑↓ Select · Enter Edit · I/Esc Back · Q Quit", w))
}

func (m dashboard) deviceEditScreen(w, h int) string {
	var body []string
	e := m.invEdit
	d := m.inventory[e.key]
	addStyled(&body, brand, d.IP+"  ·  "+d.Target, w-2)
	addPlain(&body, "MAC: "+d.MAC+"  "+d.Vendor, w-2)
	addPlain(&body, "First seen: "+d.FirstSeen.Local().Format("2006-01-02 15:04"), w-2)
	addPlain(&body, "Last seen:  "+d.LastSeen.Local().Format("2006-01-02 15:04"), w-2)
	for i, label := range []string{"Name", "Notes", "Expected TCP"} {
		val := e.values[i]
		if i == e.field {
			r := []rune(val)
			n := maxInt(4, w-20)
			if len(r) > n {
				val = "…" + string(r[len(r)-n+1:])
			}
			addStyled(&body, selected, fmt.Sprintf("> %-12s %s▏", label, val), w-2)
		} else {
			addPlain(&body, fmt.Sprintf("  %-12s %s", label, val), w-2)
		}
	}
	addStyled(&body, subtle, "Expected: blank = baseline only; otherwise e.g. 22,443.", w-2)
	if e.err != "" {
		addStyled(&body, warning, e.err, w-2)
	}
	return panel("EDIT DEVICE", body, w, h-2, true) + "\n" + subtle.Render(clipLine("Tab fields · Ctrl+U clear · Enter Save · Esc Cancel", w))
}
