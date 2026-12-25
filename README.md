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
`netscout` directory, and run:

```bash
go mod tidy
go build -o netscout .
./netscout -help
```

For a system-wide command available from your own account, optionally run:

```bash
mkdir -p ~/.local/bin
install -m 755 netscout ~/.local/bin/netscout
```

Make sure ~/.local/bin is on your PATH before using the command without ./.

## Live dashboard (new in v0.2)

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
and completed scans. The host table is refreshed at the end of each scan.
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
| S | Save latest complete scan as a unique JSON file in current directory |
| Q or Ctrl+C | Quit and stop active scanning |

The activity log records transitions in observed TCP responses and open ports.
A port disappearing from the open list is reported as **no longer observed
open**, not necessarily closed; a timeout can be caused by filtering or loss.
The log retains up to 100 messages in memory, displaying the most recent
entries. It is reset when you restart NetScout. Saved files contain the latest
complete scan, including unsuccessful probes, and are not overwritten.

The terminal needs at least 40 columns and 13 rows; 100x30 or larger is ideal.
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
| -target | Required IP, hostname, or IPv4 CIDR /24–/32 | none |
| -ports | Ports, ranges, or a combination | 19 common TCP ports |
| -workers | Max simultaneous connection attempts (1–64) | 16 |
| -timeout | Maximum duration per connection (50ms–30s) | 750ms |
| -all | Show non-open results (CLI) or all targets initially (dashboard) | false |
| -tui / -watch | Open live continuous dashboard | false |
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
change detection, pause/resume transitions, and small-window rendering. They do not require scanning another computer.

## Scope

Use only on systems you own or have explicit permission to assess. Even a
basic TCP connect scan can be logged by the destination or network.

Version 0.2.0 adds continuous monitoring, a keyboard-controlled terminal
dashboard, TCP response and open-port change detection, and JSON snapshots.
The original one-time CLI scan remains the default. Future extensions could
include configurable profiles, persistent scan history and more detailed
diagnostics.
