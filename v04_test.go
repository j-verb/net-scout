package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInventoryAlerts(t *testing.T) {
	records:=deviceStore{}
	h:=hostView{ip:"127.0.0.1",responded:true,results:[]result{{IP:"127.0.0.1",Port:22,Status:"refused"}}}
	alerts,flags:=inventoryUpdate(records,"lab",[]hostView{h},nil,nil,time.Now())
	if len(alerts)!=1 || !flags[h.ip] {t.Fatalf("expected new device alert: %v",alerts)}
	d:=records[deviceKey("lab",h.ip)];d.Name="server";d.Expected=[]int{443}
	records[deviceKey("lab",h.ip)]=d
	h.results[0].Status="open";h.open=[]int{22}
	alerts,flags=inventoryUpdate(records,"lab",[]hostView{h},nil,nil,time.Now())
	if len(alerts)!=1 || !strings.Contains(alerts[0],"unexpected") || !flags[h.ip] {t.Fatalf("missing unexpected port alert: %v",alerts)}
	alerts,flags=inventoryUpdate(records,"lab",[]hostView{h},nil,nil,time.Now())
	if len(alerts)!=0 || !flags[h.ip] {t.Fatalf("should flag but not repeat alert: %v",alerts)}
	p:=filepath.Join(t.TempDir(),"inventory.json")
	if err:=saveInventory(p,records);err!=nil {t.Fatal(err)}
	got,err:=loadInventory(p)
	if err!=nil || got[deviceKey("lab",h.ip)].Name!="server" {t.Fatalf("round trip: %+v %v",got,err)}
}

func TestNeighborParsing(t *testing.T){
	got:=parseARP("IP address HW type Flags HW address Mask Device\n192.168.1.2 0x1 0x2 00:11:22:33:44:55 * eth0\n192.168.1.3 0x1 0x0 00:00:00:00:00:00 * eth0")
	if len(got)!=1 || got["192.168.1.2"]!="00:11:22:33:44:55" {t.Fatalf("arp=%v",got)}
	if vendorFor(got["192.168.1.2"],map[string]string{"001122":"Test vendor"})!="Test vendor" {t.Fatal("vendor mismatch")}
	if vendorFor("02:11:22:33:44:55",nil)!="Locally administered" {t.Fatal("local MAC detection")}
}

func TestExports(t *testing.T) {
	r:=report{Target:"lab",Results:[]result{{IP:"127.0.0.1",Port:22,Status:"open",ObservedService:"SSH banner"}},Devices:map[string]deviceRecord{"127.0.0.1":{Name:"=1+1",Notes:"<script>alert(1)</script>"}}}
	var csv,html bytes.Buffer
	if err:=writeCSV(&csv,r);err!=nil || !strings.Contains(csv.String(),"'=1+1") {t.Fatalf("csv: %s %v",csv.String(),err)}
	if err:=writeHTML(&html,r);err!=nil || strings.Contains(html.String(),"<script>alert(1)</script>") || !strings.Contains(html.String(),"SSH banner") {t.Fatalf("html export: %v",err)}
}

func TestProfileAndGreeting(t *testing.T) {
	f:=settingsForm{profile:"standard"}
	f.cycleProfile()
	if f.profile!="detailed" || !f.identify {t.Fatal("detailed profile not applied")}
	if greetingService("SSH-2.0-example\r\n")!="SSH banner" || greetingService("220 server")!="220 greeting (ambiguous)" {t.Fatal("wrong greeting detection")}
}
