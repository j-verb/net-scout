package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const version = "0.5.0-dev"
const defaultPorts = "21,22,23,25,53,80,110,139,143,443,445,631,3306,3389,5432,6379,8000,8080,8443"

type probe struct {
	IP   netip.Addr
	Port int
}

type result struct {
	IP              string `json:"ip"`
	Port            int    `json:"port"`
	Status          string `json:"status"`
	ServiceHint     string `json:"service_hint,omitempty"`
	ObservedService string `json:"observed_service,omitempty"`
	DurationMS      int64  `json:"duration_ms"`
}

type report struct {
	Version       string                  `json:"version"`
	Target        string                  `json:"target"`
	Hosts         int                     `json:"hosts"`
	PortsPerHost  int                     `json:"ports_per_host"`
	Planned       int                     `json:"planned"`
	Completed     int                     `json:"completed"`
	Open          int                     `json:"open"`
	Refused       int                     `json:"refused"`
	NoResponse    int                     `json:"no_response"`
	OtherError    int                     `json:"other_error"`
	TCPScanMS     int64                   `json:"tcp_scan_ms"`
	ElapsedMS     int64                   `json:"elapsed_ms"`
	Cancelled     bool                    `json:"cancelled"`
	Results       []result                `json:"results"`
	Hostnames     map[string]string       `json:"hostnames,omitempty"`
	Devices       map[string]deviceRecord `json:"devices,omitempty"`
	ServiceChecks int                     `json:"service_checks,omitempty"`
}

var services = map[int]string{
	21: "ftp", 22: "ssh", 23: "telnet", 25: "smtp", 53: "dns", 80: "http",
	110: "pop3", 139: "netbios", 143: "imap", 443: "https", 445: "smb",
	631: "ipp", 3306: "mysql", 3389: "rdp", 5432: "postgresql", 6379: "redis",
	8000: "http-alt", 8080: "http-alt", 8443: "https-alt",
}

func parsePorts(spec string) ([]int, error) {
	seen := make(map[int]bool)
	for _, token := range strings.Split(spec, ",") {
		parts := strings.Split(strings.TrimSpace(token), "-")
		if len(parts) > 2 {
			return nil, fmt.Errorf("invalid port or range: %q", token)
		}
		lo, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || lo < 1 || lo > 65535 {
			return nil, fmt.Errorf("invalid port: %q", token)
		}
		hi := lo
		if len(parts) == 2 {
			hi, err = strconv.Atoi(strings.TrimSpace(parts[1]))
			if err != nil || hi < lo || hi > 65535 {
				return nil, fmt.Errorf("invalid port range: %q", token)
			}
		}
		for p := lo; p <= hi; p++ {
			seen[p] = true
		}
	}
	ports := make([]int, 0, len(seen))
	for p := range seen {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	return ports, nil
}

func targets(ctx context.Context, target string) ([]netip.Addr, error) {
	target = strings.TrimSpace(target)
	if strings.Contains(target, "/") {
		prefix, err := netip.ParsePrefix(target)
		if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 24 {
			return nil, fmt.Errorf("use an IPv4 CIDR /24 through /32")
		}
		prefix = prefix.Masked()
		ips := make([]netip.Addr, 0, 256)
		for ip := prefix.Addr(); ip.IsValid() && prefix.Contains(ip); ip = ip.Next() {
			if prefix.Bits() <= 30 && (ip == prefix.Addr() || !prefix.Contains(ip.Next())) {
				continue // conventional network and broadcast addresses
			}
			ips = append(ips, ip)
		}
		return ips, nil
	}
	if ip, err := netip.ParseAddr(target); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", target)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", target, err)
	}
	seen := make(map[netip.Addr]bool)
	unique := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		ip = ip.Unmap()
		if !seen[ip] {
			unique = append(unique, ip)
			seen[ip] = true
		}
	}
	if len(unique) == 0 || len(unique) > 256 {
		return nil, fmt.Errorf("hostname must resolve to 1–256 addresses")
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i].Less(unique[j]) })
	return unique, nil
}

func check(ctx context.Context, p probe, timeout time.Duration) result {
	start := time.Now()
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(p.IP.String(), strconv.Itoa(p.Port)))
	r := result{IP: p.IP.String(), Port: p.Port, DurationMS: time.Since(start).Milliseconds()}
	switch {
	case err == nil:
		conn.Close()
		r.Status = "open"
		r.ServiceHint = services[p.Port]
	case ctx.Err() != nil:
		r.Status = "cancelled"
	case errors.Is(err, syscall.ECONNREFUSED):
		r.Status = "refused"
	default:
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			r.Status = "no_response"
		} else {
			r.Status = "other_error"
		}
	}
	return r
}

func scan(ctx context.Context, ips []netip.Addr, ports []int, workers int, timeout time.Duration) []result {
	return scanWithProgress(ctx, ips, ports, workers, timeout, nil)
}

func scanWithProgress(ctx context.Context, ips []netip.Addr, ports []int, workers int, timeout time.Duration, onResult func(result)) []result {
	jobs := make(chan probe)
	out := make(chan result)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				if ctx.Err() != nil {
					return
				}
				r := check(ctx, p, timeout)
				if r.Status != "cancelled" {
					out <- r
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, ip := range ips {
			for _, port := range ports {
				select {
				case <-ctx.Done():
					return
				case jobs <- probe{IP: ip, Port: port}:
				}
			}
		}
	}()
	go func() {
		wg.Wait()
		close(out)
	}()
	results := make([]result, 0)
	for r := range out {
		results = append(results, r)
		if onResult != nil {
			onResult(r)
		}
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].IP == results[j].IP {
			return results[i].Port < results[j].Port
		}
		return netip.MustParseAddr(results[i].IP).Less(netip.MustParseAddr(results[j].IP))
	})
	return results
}

func summarize(r *report, results []result, all bool) {
	r.Results = make([]result, 0)
	r.Completed = len(results)
	for _, v := range results {
		switch v.Status {
		case "open":
			r.Open++
		case "refused":
			r.Refused++
		case "no_response":
			r.NoResponse++
		case "other_error":
			r.OtherError++
		}
		if all || v.Status == "open" {
			r.Results = append(r.Results, v)
		}
	}
}

func printReport(w io.Writer, r report) {
	fmt.Fprintf(w, "\n%-40s %6s  %-13s %-12s %s\n", "HOST", "PORT", "STATUS", "SERVICE* / OBSERVED", "TIME")
	fmt.Fprintln(w, strings.Repeat("-", 87))
	for _, v := range r.Results {
		hint := v.ServiceHint
		if v.ObservedService != "" {
			hint = v.ObservedService
		}
		if hint == "" {
			hint = "-"
		}
		fmt.Fprintf(w, "%-40s %6d  %-13s %-12s %d ms\n", v.IP, v.Port, v.Status, hint, v.DurationMS)
	}
	if len(r.Results) == 0 {
		fmt.Fprintln(w, "No matching results. A host without open ports may still be online.")
	}
	fmt.Fprintln(w, strings.Repeat("-", 87))
	fmt.Fprintf(w, "Completed %d/%d | Open: %d | Refused: %d | No response: %d | Other errors: %d\n",
		r.Completed, r.Planned, r.Open, r.Refused, r.NoResponse, r.OtherError)
	fmt.Fprintf(w, "Elapsed: %.2fs\n", float64(r.ElapsedMS)/1000)
	if r.Cancelled {
		fmt.Fprintln(w, "Interrupted: partial results.")
	}
	fmt.Fprintln(w, "* Port names are hints; optional observed responses are protocol indications, not version verification.")
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("netscout", flag.ContinueOnError)
	fs.SetOutput(stderr)
	target := fs.String("target", "", "IP, hostname or IPv4 CIDR (/24–/32)")
	portSpec := fs.String("ports", defaultPorts, "comma-separated ports and ranges")
	workers := fs.Int("workers", 16, "concurrent TCP connections (1–64)")
	timeout := fs.Duration("timeout", 750*time.Millisecond, "per-connection timeout (e.g. 1s)")
	all := fs.Bool("all", false, "include non-open results")
	asJSON := fs.Bool("json", false, "output JSON instead of a table")
	showVersion := fs.Bool("version", false, "show version")
	tui := fs.Bool("tui", false, "open continuous monitoring dashboard")
	watch := fs.Bool("watch", false, "alias for -tui")
	interval := fs.Duration("interval", 15*time.Second, "delay between dashboard scans (5s–24h)")
	once := fs.Bool("once", false, "force a one-time CLI scan")
	history := fs.String("history", defaultHistoryPath(), "persistent dashboard history file")
	noHistory := fs.Bool("no-history", false, "disable persistent activity history")
	noDNS := fs.Bool("no-dns", false, "skip reverse-DNS hostnames in dashboard")
	profile := fs.String("profile", "standard", "quick, standard, detailed or custom scan profile")
	identify := fs.Bool("identify", false, "optional bounded protocol checks on open TCP ports")
	inventory := fs.String("inventory", defaultInventoryPath(), "persistent device inventory JSON file")
	noInventory := fs.Bool("no-inventory", false, "keep device inventory in memory only")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "NetScout — TCP network scanner for authorized networks")
		fmt.Fprintln(stderr, "Usage: netscout [options]")
		fmt.Fprintln(stderr, "No target: interactive dashboard with local-network setup.")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "Example: netscout -target 192.168.1.10 -ports 22,80,443")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "NetScout "+version)
		return 0
	}
	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	if p, ok := findProfile(*profile); ok {
		if !explicit["ports"] {
			*portSpec = p.ports
		}
		if !explicit["interval"] {
			*interval, _ = time.ParseDuration(p.interval)
		}
		if !explicit["workers"] {
			*workers, _ = strconv.Atoi(p.workers)
		}
		if !explicit["timeout"] {
			*timeout, _ = time.ParseDuration(p.timeout)
		}
		if !explicit["identify"] {
			*identify = p.identify
		}
		if explicit["ports"] || explicit["interval"] || explicit["workers"] || explicit["timeout"] || explicit["identify"] {
			*profile = "custom"
		}
	} else if *profile != "custom" {
		fmt.Fprintln(stderr, "Unknown profile; use quick, standard, detailed or custom.")
		return 2
	}
	if fs.NArg() != 0 || *workers < 1 || *workers > 64 || *timeout < 50*time.Millisecond || *timeout > 30*time.Second {
		fmt.Fprintln(stderr, "Invalid options: use 1–64 workers and a timeout of 50ms–30s.")
		fs.Usage()
		return 2
	}
	dashboardMode := !*once && !*asJSON && (*tui || *watch || strings.TrimSpace(*target) == "")
	if (*tui || *watch) && (*once || *asJSON) {
		fmt.Fprintln(stderr, "-tui/-watch cannot be combined with -once or -json.")
		return 2
	}
	if !dashboardMode && strings.TrimSpace(*target) == "" {
		fmt.Fprintln(stderr, "One-time CLI or JSON scans require -target.")
		return 2
	}
	if dashboardMode && (*interval < 5*time.Second || *interval > 24*time.Hour) {
		fmt.Fprintln(stderr, "Dashboard requires an interval of 5s–24h and cannot be combined with -json.")
		return 2
	}
	ports, err := parsePorts(*portSpec)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	cfg := dashboardConfig{target: strings.TrimSpace(*target), ports: ports, workers: *workers,
		timeout: *timeout, interval: *interval, showAll: *all, historyPath: *history, lookupNames: !*noDNS, identify: *identify, profile: *profile, inventoryPath: *inventory}
	if *noHistory {
		cfg.historyPath = ""
	}
	if *noInventory {
		cfg.inventoryPath = ""
	}
	if dashboardMode && cfg.inventoryPath != "" && cfg.historyPath != "" {
		a, _ := filepath.Abs(cfg.inventoryPath)
		b, _ := filepath.Abs(cfg.historyPath)
		if a == b {
			fmt.Fprintln(stderr, "History and inventory must use different files.")
			return 2
		}
	}
	if dashboardMode && cfg.target == "" {
		return runDashboard(ctx, stdout, stderr, cfg)
	}
	resolveCtx, resolveCancel := context.WithTimeout(ctx, 10*time.Second)
	ips, err := targets(resolveCtx, *target)
	resolveCancel()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if len(ips)*len(ports) > 100000 {
		fmt.Fprintln(stderr, "Scan exceeds 100,000 connection attempts; choose fewer hosts or ports.")
		return 2
	}
	if dashboardMode {
		cfg.ips = ips
		return runDashboard(ctx, stdout, stderr, cfg)
	}
	r := report{Version: version, Target: *target, Hosts: len(ips), PortsPerHost: len(ports), Planned: len(ips) * len(ports)}
	if !*asJSON {
		fmt.Fprintf(stdout, "NETSCOUT v%s | %s\n", version, *target)
	}
	fmt.Fprintf(stderr, "Scanning %d host(s), %d port(s) each, %d workers. Ctrl+C to stop.\n", len(ips), len(ports), *workers)
	start := time.Now()
	results := scan(ctx, ips, ports, *workers, *timeout)
	r.TCPScanMS = time.Since(start).Milliseconds()
	if *identify && ctx.Err() == nil {
		r.ServiceChecks = identifyOpenServices(ctx, results)
	}
	r.ElapsedMS = time.Since(start).Milliseconds()
	r.Cancelled = ctx.Err() != nil
	summarize(&r, results, *all)
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(r); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else {
		printReport(stdout, r)
	}
	if r.Cancelled {
		return 130
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
