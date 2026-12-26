# NetScout

A small, concurrent TCP port scanner written in Go for your own home lab and
authorized networks. It uses ordinary TCP connections, not raw packets.
No root privileges are required. The core scanner uses the standard library;
the interactive dashboard adds Bubble Tea and Lip Gloss.

## Install and build on Ubuntu

Install the Go toolchain if you do not have it already:

```bash
sudo apt update
sudo apt install golang-go
go version
```

Use Go 1.23 or later. Extract the project ZIP, open a terminal in the
project directory (net-scout if cloned), and run:

```bash
go build -o netscout .
./netscout -help
```

For a system-wide command available from your own account, optionally run:

```bash
mkdir -p ~/.local/bin
install -m 755 netscout ~/.local/bin/netscout
```

Make sure ~/.local/bin is on your PATH before using the command without ./.

## What's new in v0.5.0

- Clean-clone builds include the generated Go module checksums. No new direct dependencies.
- Live host and port counts update every dashboard tick during TCP scanning. Each scan begins with a fresh live view; the previous completed result remains available for exports. Newly discovered devices can be edited once the scan completes.
- Scan progress distinguishes TCP checks, optional service identification, DNS and MAC/vendor lookup. JSON reports record both `tcp_scan_ms` and total `elapsed_ms`.
- Monitoring still compares only completed scans, and the existing key bindings and scan defaults are unchanged.

## Launch NetScout

Run the executable with no arguments to open the new interactive setup:

```bash
./netscout
```

NetScout suggests a local IPv4 subnet from your active network interfaces,
preferring the default-route interface on Linux. If the actual subnet is
larger than /24, it suggests only the /24 around your local address. Press F2
to cycle the available local network suggestions, including loopback.
Confirm the authorized target and press Enter to begin. Nothing is scanned
until you confirm the setup. Enter any explicit address or hostname instead
if the suggestion is wrong.

The setup also accepts a port list or range, refresh interval, worker count,
and connection timeout. Tab or Up/Down switches fields, Ctrl+U clears a
field, and Backspace edits the end. Press E during monitoring to return to
settings; the existing scan finishes before changes can be applied. Enter
validates and begins a new scan with the updated configuration. Esc cancels
editing. Changing configuration resets the comparison baseline so unrelated
networks are not treated as disappearances.

On wider terminals (90+ usable columns), hosts and port details appear in
side-by-side bordered panels. On narrower terminals, Enter switches to the
details screen and Esc returns. The selected host stays highlighted. Enter
focuses port details for scrolling, and Esc restores host navigation.

Reverse DNS (PTR) is attempted for responding hosts, with bounded parallel
lookups and short per-address timeouts. Names are cached for the current
configuration (including unsuccessful lookups); a name may be missing,
stale, or misleading, and is not verified device identity. Run with -no-dns
to skip this phase.

### Persistent history

Press H to see recent activity (newest first). The application appends
completed-scan summaries and detected TCP changes to:

```text
~/.local/state/netscout/history.jsonl
```

If XDG_STATE_HOME is set to an absolute directory, the path is
$XDG_STATE_HOME/netscout/history.jsonl instead. Each line is a JSON object
with time, target, and message. The history screen loads up to 300 recent
events from the last 256 KiB; older events remain in the file. The log is
local, is not automatically rotated, and may contain private network IPs and
port information. You can choose an alternative path with -history or disable
disk persistence with -no-history. Live in-memory activity still works.

Existing -target commands without -tui remain one-time scans; explicit
dashboard launches still work as before.

## What's new in v0.4

### Scan profiles and service checks

Press **F3** on the setup/settings screen to switch Quick, Standard,
Detailed and Custom. F4 toggles optional service checking. Edit any
scan parameter to customize the selected profile.

| Profile | Scope | Refresh delay | Service checks |
| --- | --- | --- | --- |
| Quick | 7 common TCP ports | 15s | Off |
| Standard | Original 19 common TCP ports | 15s | Off |
| Detailed | Expanded curated TCP list | 45s | On |
| Custom | Your own requested ports/settings | Your choice | Your choice |

Profiles can also be selected at launch:

```bash
./netscout -profile quick
./netscout -target 192.168.1.0/24 -tui -profile detailed
./netscout -target 127.0.0.1 -ports 22,80,443 -identify
```

Explicit flags override preset settings. Service checks make extra TCP
connections to up to 128 open ports per scan, with at most eight concurrent
checks and a 1.2-second connection/read deadline. They look for bounded
server-first greetings (including SSH, FTP/SMTP, POP3, and IMAP) or make an
HTTP HEAD request on conventional web ports. HTTPS checks negotiate TLS but
do not validate certificate trust, send credentials, or follow redirects.
Some servers do not return a recognizable greeting; blank means unverified.
These checks identify observed protocol responses, not software versions,
vulnerabilities or authenticated identities. Leave checks off for quiet
monitoring; use them only against systems you are permitted to assess.

### Inventory and alerts

Press I to open the saved device inventory. Select a device and press Enter
to edit its name, notes, and optional expected TCP ports. You can also press
N on the dashboard to name the highlighted responding device.

Inventory records are keyed by the target string and IP, not a guaranteed
stable device identity. A different target expression creates a separate
scope. The record includes first/last seen time, custom labels and notes,
last observed TCP statuses, and available PTR and MAC information.
MAC changes generate alerts; a reused DHCP address may represent a different
device, so review the assigned name if its MAC changes.

An expected port list (e.g. 22,443) is optional. Blank uses the last observed
status as a baseline. New responding IPs, a changed MAC, and newly observed
open ports from prior tested non-open statuses are highlighted. An open port
outside an explicit expected list is flagged while observed. Alerts are
recorded in the activity history. Alerts are observations, not proof of
intrusion; a previous timeout or firewall change may account for them.

On Linux, NetScout reads the local ARP cache and interface addresses. Remote
routed targets and uncached or IPv6 neighbors may not have an available MAC.
Manufacturer lookup uses an existing local IEEE OUI or Nmap prefix file,
never a cloud lookup. On Ubuntu you can optionally install an OUI database
with:

```bash
sudo apt install ieee-data
```

A MAC with the locally administered bit set is labeled as such (often a
randomized address or VM). Manufacturer matches are best-effort assignments,
not verified hardware brands. No root privileges are required for NetScout.

Inventory defaults to ~/.local/state/netscout/inventory.json (or XDG_STATE_HOME
if set). Files are local and new files are private to your account. Use
-inventory PATH for another location, or -no-inventory for session-only
records. Use one NetScout process per inventory file to avoid conflicting
writes. Keep backups if you rely on the device notes.

### Export reports

After a completed dashboard scan, press S for JSON, C for CSV, or B for a
self-contained HTML report. The unique report file is saved in your current
working directory, never overwriting an earlier report. Reports include
the latest scan results and available device metadata. Open HTML in your
browser or import CSV into a spreadsheet. CSV protects formula-like text
fields and HTML escapes display data. Files can contain private IPs, names,
notes and MAC addresses; share only if appropriate.

## Live dashboard

Start NetScout in continuous monitoring mode:

```bash
./netscout -target 192.168.1.0/24 -ports 22,80,443,5432 -tui
```

Replace the IP range with your own authorized lab network. For the first test,
use your own computer:

```bash
./netscout -target 127.0.0.1 -tui -interval 5s
```

The dashboard runs until you quit. Each scan must finish before the next one
starts, and the default delay is 15 seconds **after completion**. For example,
a 10-second scan followed by a 15-second delay starts the next round about
25 seconds after the previous one began.

```bash
./netscout -target 192.168.1.0/24 -tui -interval 30s -workers 8 -timeout 1s
```

The upper panel shows live probe progress, responsive targets, open ports,
and completed scans. The host table and open-port counts update in batches during the scan.
Activity history, inventory alerts and exports still use completed scans only.
During enrichment, the progress bar shows the current phase (protocol checks,
DNS or MAC/vendor lookup).
A responsive target is one where at least one tested TCP connection was open
or explicitly refused; this is not proof of device identity or uptime.
By default, unconfirmed hosts are hidden. Press A to show them.

| Key | Action |
| --- | --- |
| Up / Down or J / K | Move through hosts, or scroll port details |
| Enter | Toggle detailed port view for selected host |
| Esc | Return from details |
| P or Space | Pause after current scan; resume immediately |
| R | Start a scan now (once if paused; ignored during an active scan) |
| A | Toggle all targets / responsive hosts |
| E | Edit scan settings |
| H | Show saved activity history |
| I | Open persistent device inventory |
| N | Edit selected responding device |
| S | Save latest scan as JSON |
| C | Save as CSV |
| B | Save as HTML |
| Q or Ctrl+C | Quit and stop active scanning |

The activity log records transitions in observed TCP responses and open ports.
A port disappearing from the open list is reported as **no longer observed
open**, not necessarily closed; a timeout can be caused by filtering or loss.
The live log retains up to 100 messages in memory. Completed-scan changes also
go to persistent history unless disabled. Saved files contain the latest
complete scan, including unsuccessful probes and available PTR names, and
are not overwritten.

The terminal needs at least 41 columns and 17 rows; 110x30 or larger is ideal.
The terminal's color capabilities determine the rendered colors. Use a local
interactive terminal, rather than redirecting the dashboard to a file.

For monitoring, choose a small set of ports and a reasonable interval to avoid
unnecessary traffic. A scan of 254 addresses and 4 ports is 1,016 connections
each round, so start small. This software is for your own or explicitly
authorized systems.

## Quick start (one-time CLI scan)

Try your own computer first:

```bash
./netscout -target 127.0.0.1
```

Scan an individual machine you administer (replace the example IP):

```bash
./netscout -target 192.168.1.10 -ports 22,80,443,5432
```

Scan a small authorized subnet:

```bash
./netscout -target 192.168.1.0/24 -ports 22,80,443 -workers 16
```

The subnet scan checks each usable IPv4 address. A /24 contains 254 conventional
host addresses; /31 and /32 include all addresses. IPv6 is supported for an
individual address or a hostname resolving to IPv6, not for CIDR sweeps.

If you'd like to identify the address of your Ubuntu server, run
`ip -br addr` on that server. For your PostgreSQL server, port 5432 is a
useful first check. A refused connection could mean the database is bound only
to localhost, rather than accessible across your LAN.

## Options

| Flag | Purpose | Default |
| --- | --- | --- |
| -target | Optional IP, hostname or IPv4 CIDR /24–/32; omit for setup | none |
| -ports | Ports, ranges, or a combination | 19 common TCP ports |
| -workers | Max simultaneous connection attempts (1–64) | 16 |
| -timeout | Maximum duration per connection (50ms–30s) | 750ms |
| -all | Show non-open results (CLI) or all targets initially (dashboard) | false |
| -tui / -watch | Open live continuous dashboard with specified target | false |
| -once | Force one-time CLI scan (requires -target) | false |
| -history | Path to persistent dashboard JSONL history | local state dir |
| -no-history | Do not write persistent history | false |
| -no-dns | Skip reverse-DNS lookups | false |
| -profile | quick, standard, detailed, custom | standard |
| -identify | Enable optional protocol checks | profile dependent |
| -inventory | Persistent device inventory path | local state dir |
| -no-inventory | Keep device inventory in memory only | false |
| -interval | Delay after completed scan (5s–24h, dashboard only) | 15s |
| -json | Emit machine-readable JSON to stdout | false |
| -version | Print version | |
| -help | Print usage | |

Scan a range (you can mix ranges with individual ports):

```bash
./netscout -target 127.0.0.1 -ports 1-1024,5432,8080
```

For slower links, reduce concurrency and increase the timeout:

```bash
./netscout -target 192.168.1.10 -workers 4 -timeout 3s -all
```

The scan stops with an error if the target/port combination would exceed
100,000 connection attempts. Press Ctrl+C to cancel; completed results are
returned and the process exits with code 130.

## Reading the results

By default the table shows open ports only, followed by a count of all
completed attempts. Add -all to see the status of each connection.

- **open:** A TCP connection was established and then closed.
- **refused:** The connection was explicitly rejected; often no service is
  listening, although a firewall can also reject traffic.
- **no_response:** The attempt timed out. Filtering, routing trouble, a slow
  host or a disconnected host may cause this.
- **other_error:** Another connection failure occurred.

A service name is a hint based solely on the port number, not a verified
application or version. An absent open port does not prove a host is offline.
UDP, ICMP, OS identification, and vulnerability detection are not implemented.

## Exporting results

```bash
./netscout -target 127.0.0.1 -all -json > scan.json
```

Progress messages go to stderr, so stdout stays valid JSON. Use the summary
counts to see how many probes were completed versus planned. JSON contains
only open results unless -all is supplied.

## How the program works

1. The standard-library flag package reads user options.
2. parsePorts expands and deduplicates the requested port ranges.
3. targets parses an IP/CIDR or resolves a hostname using DNS.
4. scan creates a bounded worker pool using goroutines, channels, and a
   sync.WaitGroup. Each worker takes one host/port job at a time.
5. check attempts a TCP connection using net.Dialer and the requested timeout.
6. The coordinator collects and sorts the results, and prints a table or JSON.

The design does not use linked lists. Slices hold ports, addresses and results,
and a map removes duplicate ports. Channels pass work between goroutines.

## Development

```bash
go fmt ./...
go test ./...
go test -race ./...
go vet ./...
```

The included tests cover port parsing, CIDR expansion, a local TCP listener,
JSON output, and cancellation. Additional dashboard tests cover host aggregation,
change detection, pause/resume transitions, small-window rendering, inventory persistence, alerts, profiles, and export escaping. They do not require scanning another computer.

## Scope

Use only on systems you own or have explicit permission to assess. Even a
basic TCP connect scan can be logged by the destination or network.

Version 0.4.0 adds persistent device inventory, local MAC and vendor hints,
optional protocol checks, profiles, alerts and CSV/HTML reports. The original
one-time CLI and continuous dashboard workflows remain available.
