package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func TestParsePorts(t *testing.T) {
	got, err := parsePorts("443,22,80-82, 80")
	if err != nil || !reflect.DeepEqual(got, []int{22,80,81,82,443}) {
		t.Fatalf("ports = %v, err = %v", got, err)
	}
	for _, bad := range []string{"", "0", "65536", "80-79", "22,", "a", "1-2-3"} {
		if _, err := parsePorts(bad); err == nil {
			t.Errorf("accepted invalid ports %q", bad)
		}
	}
}

func TestTargets(t *testing.T) {
	ctx := context.Background()
	got, err := targets(ctx, "192.168.7.2/30")
	if err != nil || len(got) != 2 || got[0].String() != "192.168.7.1" || got[1].String() != "192.168.7.2" {
		t.Fatalf("targets = %v, err = %v", got, err)
	}
	for _, tc := range []struct{ target string; count int }{
		{"192.168.1.0/24",254}, {"192.168.1.0/31",2}, {"192.168.1.1/32",1}, {"::1",1},
	} {
		got, err := targets(ctx, tc.target)
		if err != nil || len(got) != tc.count {
			t.Errorf("%q: got %v, err = %v", tc.target, got, err)
		}
	}
	if _, err := targets(ctx, "192.168.1.0/16"); err == nil {
		t.Error("accepted oversized network")
	}
}

func TestLocalScan(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	ips := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	results := scan(context.Background(), ips, []int{port}, 2, time.Second)
	if len(results) != 1 || results[0].Status != "open" {
		t.Fatalf("unexpected results: %+v", results)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"-target","127.0.0.1","-ports",strconv.Itoa(port),"-json"}, &stdout, &stderr)
	var r report
	if err := json.Unmarshal(stdout.Bytes(), &r); code != 0 || err != nil || r.Open != 1 || r.Completed != 1 {
		t.Fatalf("code=%d report=%s err=%v stderr=%s", code, stdout.String(), err, stderr.String())
	}
}

func TestCancelledScan(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results := scan(ctx, []netip.Addr{netip.MustParseAddr("127.0.0.1")}, []int{22,80}, 2, time.Second)
	if len(results) != 0 {
		t.Fatalf("unexpected results: %+v", results)
	}
}
